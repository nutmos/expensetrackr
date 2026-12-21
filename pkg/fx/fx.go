// Package fx fetches currency exchange rates and does the exact decimal
// arithmetic for cross-currency transfers and converted reports. Rates come
// from Frankfurter (https://frankfurter.dev, European Central Bank reference
// rates) and, for the currencies the ECB does not publish, from the
// open-source currency-api (currencyapi.go). See docs/exchange-rates.md.
package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nutmos/expensetrackr/pkg/clock"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/money"
)

const (
	// DefaultBaseURL is the canonical Frankfurter API base (api.frankfurter.app
	// redirects here).
	DefaultBaseURL = "https://api.frankfurter.dev/v1"

	// Source is the rate_source value for rates fetched from Frankfurter.
	Source = "frankfurter"

	// unsupportedTTL is how long a pair Frankfurter answered "no rate" for is
	// sent straight to the fallback source without asking Frankfurter again.
	unsupportedTTL = time.Hour

	// LatestTTL is how long a 'latest' (or recent-date) lookup is cached.
	LatestTTL = 3 * time.Hour

	// settledAfter: a requested date this many days in the past maps to a final
	// ECB working day, so its lookup is cached forever.
	settledAfter = 7 * 24 * time.Hour
)

var (
	// ErrUnsupported: no rate source has a rate for this currency pair.
	ErrUnsupported = errors.New("exchange rate not available for this currency pair")
	// ErrUnavailable: a rate source could not be reached or timed out.
	ErrUnavailable = errors.New("exchange-rate service unavailable")
	// ErrBadUpstream: a rate source answered with an error or unexpected body.
	ErrBadUpstream = errors.New("exchange-rate service returned an unexpected response")
)

// Cache stores rates; *store.Store implements it. source is the Quote.Source
// the rate came from.
type Cache interface {
	FXLookup(ctx context.Context, base, quote, requested string) (rate, rateDate, source string, fetchedAt time.Time, ok bool, err error)
	FXStore(ctx context.Context, base, quote, requested, rateDate, rate, source string, fetchedAt time.Time) error
}

// Client looks up rates, using Cache first, then Frankfurter, then (for a
// pair Frankfurter has no rate for) the fallback source at FallbackURL.
type Client struct {
	BaseURL string // Frankfurter; default DefaultBaseURL
	// FallbackURL is the base URL of the currency-api (see
	// DefaultFallbackURL), asked for the pairs Frankfurter does not quote.
	// "" turns the fallback off: only ECB currencies then convert.
	FallbackURL string
	HTTP        *http.Client // default: 5s timeout, follows redirects
	Cache       Cache        // optional
	Clock       clock.Func   // default: time.Now

	mu sync.Mutex
	// unsupported: pairs ("FROM/TO") Frankfurter answered "no rate" for,
	// and when; asked of the fallback directly until unsupportedTTL passes.
	unsupported map[string]time.Time
}

// Quote is one exchange rate: Rate units of To per 1 From, valid on Date.
type Quote struct {
	From string `json:"from"`
	To   string `json:"to"`
	Rate string `json:"rate"`
	Date string `json:"date"`
	// Source is "frankfurter" (ECB) or "currency_api" (the fallback).
	Source string `json:"source"`
}

// Rate returns the rate from -> to for date (YYYY-MM-DD; "" or a date that
// is today or later in loc means the latest rate). Frankfurter answers a
// weekend or holiday with the previous working day; Quote.Date tells which.
func (c *Client) Rate(ctx context.Context, from, to, date string, loc *time.Location) (Quote, error) {
	from, to = money.NormalizeCode(from), money.NormalizeCode(to)
	now := c.Clock.Now()
	requested := requestedDate(date, loc, now)
	if q, ok := c.cached(ctx, from, to, requested, now); ok {
		return q, nil
	}
	q, err := c.fetchAny(ctx, from, to, requested)
	if err != nil {
		return Quote{}, err
	}
	c.store(ctx, requested, q, now)
	return q, nil
}

// store caches q as the answer to the lookup of requested (best effort).
func (c *Client) store(ctx context.Context, requested string, q Quote, now time.Time) {
	if c.Cache != nil {
		_ = c.Cache.FXStore(ctx, q.From, q.To, requested, q.Date, q.Rate, q.Source, now)
	}
}

// fetchAny asks Frankfurter, then the fallback source when Frankfurter has
// no rate for the pair. An outage of Frankfurter is returned as is: the
// fallback is for currencies, not for downtime, so a rate never silently
// changes source while the ECB one is merely unreachable.
func (c *Client) fetchAny(ctx context.Context, from, to, requested string) (Quote, error) {
	if !c.knownUnsupported(from, to) {
		q, err := c.fetch(ctx, from, to, requested)
		if !errors.Is(err, ErrUnsupported) {
			return q, err
		}
		c.markUnsupported(from, to)
	}
	if c.FallbackURL == "" {
		return Quote{}, ErrUnsupported
	}
	return c.fetchFallback(ctx, from, to, requested)
}

func (c *Client) knownUnsupported(from, to string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.unsupported[from+"/"+to]
	return ok && c.Clock.Now().Sub(at) < unsupportedTTL
}

func (c *Client) markUnsupported(from, to string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unsupported == nil {
		c.unsupported = map[string]time.Time{}
	}
	c.unsupported[from+"/"+to] = c.Clock.Now()
}

// Cached is Rate without the network: it returns the cached rate for the
// same lookup if one is still fresh, and ok=false otherwise (no cache, a
// miss, a stale entry or a cache error). Callers use it to keep serving known
// rates once the rate service is known to be down.
func (c *Client) Cached(ctx context.Context, from, to, date string, loc *time.Location) (Quote, bool) {
	from, to = money.NormalizeCode(from), money.NormalizeCode(to)
	now := c.Clock.Now()
	return c.cached(ctx, from, to, requestedDate(date, loc, now), now)
}

// requestedDate is the Frankfurter date path for date: the date itself if
// it is before today in loc (UTC if nil), else "latest".
func requestedDate(date string, loc *time.Location, now time.Time) string {
	if loc == nil {
		loc = time.UTC
	}
	if date != "" && date < now.In(loc).Format(time.DateOnly) {
		return date
	}
	return "latest"
}

func (c *Client) cached(ctx context.Context, from, to, requested string, now time.Time) (Quote, bool) {
	if c.Cache == nil {
		return Quote{}, false
	}
	rate, rd, src, at, ok, err := c.Cache.FXLookup(ctx, from, to, requested)
	if err != nil || !ok || !c.fresh(requested, rd, at, now) {
		return Quote{}, false
	}
	return Quote{From: from, To: to, Rate: rate, Date: rd, Source: src}, true
}

// fresh reports whether a cached lookup can be reused: an old requested date
// that resolved to itself or is long settled is final; 'latest' and recent
// dates expire after LatestTTL.
func (c *Client) fresh(requested, rateDate string, at, now time.Time) bool {
	if requested != "latest" {
		if requested == rateDate {
			return true
		}
		if d, err := time.Parse(time.DateOnly, requested); err == nil && now.Sub(d) > settledAfter {
			return true
		}
	}
	return now.Sub(at) < LatestTTL
}

func (c *Client) frankfurterBase() string {
	if base := strings.TrimRight(c.BaseURL, "/"); base != "" {
		return base
	}
	return DefaultBaseURL
}

// fetch asks Frankfurter for one rate.
func (c *Client) fetch(ctx context.Context, from, to, requested string) (Quote, error) {
	u := c.frankfurterBase() + "/" + requested + "?" + url.Values{"from": {from}, "to": {to}}.Encode()
	var out struct {
		Date  string                 `json:"date"`
		Rates map[string]json.Number `json:"rates"`
	}
	if err := c.getJSON(ctx, u, 1<<16, &out); err != nil {
		return Quote{}, err
	}
	r, ok := out.Rates[to]
	if !ok {
		return Quote{}, ErrUnsupported
	}
	return quote(from, to, r.String(), out.Date, Source)
}

// quote validates a rate and date from a rate source and builds the Quote.
func quote(from, to, rate, date, source string) (Quote, error) {
	rat, ok := new(big.Rat).SetString(rate)
	if !ok || rat.Sign() <= 0 {
		return Quote{}, fmt.Errorf("%w: rate %q", ErrBadUpstream, rate)
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return Quote{}, fmt.Errorf("%w: date %q", ErrBadUpstream, date)
	}
	return Quote{From: from, To: to, Rate: FormatRate(rat), Date: date, Source: source}, nil
}

// getJSON GETs u and decodes the JSON body (numbers as json.Number) into
// out. 404 and 422 are ErrUnsupported, 5xx and network errors
// ErrUnavailable, anything else unexpected ErrBadUpstream.
func (c *Client) getJSON(ctx context.Context, u string, limit int64, out any) error {
	hc := helper.HTTPClient(c.HTTP, 5*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity {
		return ErrUnsupported
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: HTTP %d", ErrBadUpstream, resp.StatusCode)
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%w: %v", ErrBadUpstream, err)
	}
	return nil
}

// RateSigDigits is the precision exchange_rate is stored with.
const RateSigDigits = 10

// FormatRate formats r as a plain decimal with up to RateSigDigits
// significant digits (half-up), trailing zeros trimmed.
func FormatRate(r *big.Rat) string {
	if r.Sign() <= 0 {
		return "0"
	}
	// Find the decimal exponent so that we keep RateSigDigits digits.
	intDigits := len(new(big.Int).Quo(r.Num(), r.Denom()).String())
	var decimals int
	if new(big.Int).Quo(r.Num(), r.Denom()).Sign() == 0 {
		// r < 1: count leading zeros after the point.
		x := new(big.Rat).Set(r)
		ten := big.NewRat(10, 1)
		lead := 0
		for x.Cmp(big.NewRat(1, 10)) < 0 {
			x.Mul(x, ten)
			lead++
		}
		decimals = lead + RateSigDigits
	} else {
		decimals = max(RateSigDigits-intDigits, 0)
	}
	s := roundHalfUp(r, decimals)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// roundHalfUp formats a non-negative r with exactly decimals digits after the point.
func roundHalfUp(r *big.Rat, decimals int) string {
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	x := new(big.Rat).Mul(r, new(big.Rat).SetInt(scale))
	x.Add(x, big.NewRat(1, 2))
	n := new(big.Int).Quo(x.Num(), x.Denom()) // floor for x >= 0
	s := n.String()
	if decimals == 0 {
		return s
	}
	if len(s) <= decimals {
		s = strings.Repeat("0", decimals-len(s)+1) + s
	}
	return s[:len(s)-decimals] + "." + s[len(s)-decimals:]
}

// Convert returns amountMinor (at scale fromScale) times rate, rounded half
// up to toScale, in minor units. Errors if the result is zero or out of range.
func Convert(amountMinor int64, fromScale int, rate string, toScale int) (int64, error) {
	r, ok := new(big.Rat).SetString(rate)
	if !ok || r.Sign() <= 0 {
		return 0, fmt.Errorf("invalid rate %q", rate)
	}
	x := new(big.Rat).SetFrac(big.NewInt(amountMinor), new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(fromScale)), nil))
	x.Mul(x, r)
	minor, err := money.ParseAmount(roundHalfUp(x, toScale), toScale)
	if err != nil {
		return 0, fmt.Errorf("converted amount %s", err)
	}
	return minor, nil
}

// ManualRate is toMinor/amountMinor as a rate (destination per 1 source unit).
func ManualRate(amountMinor int64, fromScale int, toMinor int64, toScale int) string {
	r := new(big.Rat).SetFrac(
		new(big.Int).Mul(big.NewInt(toMinor), new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(fromScale)), nil)),
		new(big.Int).Mul(big.NewInt(amountMinor), new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(toScale)), nil)))
	return FormatRate(r)
}
