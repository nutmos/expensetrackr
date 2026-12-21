package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Rates for many dates at once, for reports that convert each transaction
// at the rate of its own date.
//
// Cached dates are served from the cache. For the others, Frankfurter's time
// series endpoint answers a whole range in one request:
//
//	GET <BaseURL>/<start>..<end>?from=USD&to=THB
//	{"base": "USD", "start_date": "...", "end_date": "...",
//	 "rates": {"2026-03-02": {"THB": 31.5}, ...}}
//
// It lists working days only, so a weekend or holiday takes the rate of the
// working day before it, as a single-date lookup would. A pair Frankfurter
// does not quote is looked up date by date from the fallback source.

// seriesLead is how far before the first date the series starts, so that a
// first date on a weekend or holiday still has an earlier working day.
const seriesLead = 7 * 24 * time.Hour

// fallbackParallel bounds the fallback requests in flight for one call.
const fallbackParallel = 4

// RatesOn returns the rate from -> to for each of dates (YYYY-MM-DD; a date
// that is today or later in loc gets the latest rate, like Rate), keyed by
// the date asked for. With network false only fresh cached rates are used
// (for when the rate service is known to be down) and a date without one is
// ErrUnavailable. Every date gets a rate, or the call returns an error.
func (c *Client) RatesOn(ctx context.Context, from, to string, dates []string, loc *time.Location, network bool) (map[string]Quote, error) {
	from, to = strings.ToUpper(from), strings.ToUpper(to)
	now := c.Clock.Now()
	byReq := map[string][]string{} // requested date -> dates asked for
	for _, d := range dates {
		r := requestedDate(d, loc, now)
		byReq[r] = append(byReq[r], d)
	}
	got := map[string]Quote{} // requested date -> quote
	var misses []string       // past requested dates not in the cache
	for r := range byReq {
		if q, ok := c.cached(ctx, from, to, r, now); ok {
			got[r] = q
			continue
		}
		if !network {
			return nil, errOffline
		}
		if r == "latest" {
			q, err := c.Rate(ctx, from, to, "", loc)
			if err != nil {
				return nil, err
			}
			got[r] = q
			continue
		}
		misses = append(misses, r)
	}
	if len(misses) > 0 {
		sort.Strings(misses)
		fetched, err := c.fetchDays(ctx, from, to, misses)
		if err != nil {
			return nil, err
		}
		for _, r := range misses {
			got[r] = fetched[r]
			c.store(ctx, r, fetched[r], now)
		}
	}
	out := make(map[string]Quote, len(dates))
	for r, ds := range byReq {
		for _, d := range ds {
			out[d] = got[r]
		}
	}
	return out, nil
}

var errOffline = fmt.Errorf("%w: rate not cached", ErrUnavailable)

// fetchDays looks up the past dates days (sorted, YYYY-MM-DD) from the
// network: one Frankfurter time series, or the fallback date by date.
func (c *Client) fetchDays(ctx context.Context, from, to string, days []string) (map[string]Quote, error) {
	if !c.knownUnsupported(from, to) {
		out, err := c.fetchSeries(ctx, from, to, days)
		if !errors.Is(err, ErrUnsupported) {
			return out, err
		}
		c.markUnsupported(from, to)
	}
	if c.FallbackURL == "" {
		return nil, ErrUnsupported
	}
	return c.fetchFallbackDays(ctx, from, to, days)
}

// fetchSeries answers every date of days from one Frankfurter time series.
func (c *Client) fetchSeries(ctx context.Context, from, to string, days []string) (map[string]Quote, error) {
	first, err := time.Parse(time.DateOnly, days[0])
	if err != nil {
		return nil, err
	}
	start := first.Add(-seriesLead).Format(time.DateOnly)
	u := c.frankfurterBase() + "/" + start + ".." + days[len(days)-1] + "?" + url.Values{"from": {from}, "to": {to}}.Encode()
	var body struct {
		Rates map[string]map[string]json.Number `json:"rates"`
	}
	// About 30 bytes a working day: 8 MiB is centuries.
	if err := c.getJSON(ctx, u, 8<<20, &body); err != nil {
		return nil, err
	}
	type point struct {
		date string
		q    Quote
	}
	points := make([]point, 0, len(body.Rates))
	for d, rates := range body.Rates {
		r, ok := rates[to]
		if !ok {
			continue
		}
		q, err := quote(from, to, r.String(), d, Source)
		if err != nil {
			return nil, err
		}
		points = append(points, point{d, q})
	}
	if len(points) == 0 {
		return nil, ErrUnsupported
	}
	slices.SortFunc(points, func(a, b point) int { return strings.Compare(a.date, b.date) })
	out := make(map[string]Quote, len(days))
	for _, d := range days {
		// The last working day on or before d.
		i := sort.Search(len(points), func(i int) bool { return points[i].date > d }) - 1
		if i < 0 {
			return nil, ErrUnsupported // d is before Frankfurter's history
		}
		out[d] = points[i].q
	}
	return out, nil
}

// fetchFallbackDays looks each date up from the fallback source, a few at a
// time. The first error stops the rest.
func (c *Client) fetchFallbackDays(ctx context.Context, from, to string, days []string) (map[string]Quote, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex
		out      = make(map[string]Quote, len(days))
		firstErr error
		wg       sync.WaitGroup
		sem      = make(chan struct{}, fallbackParallel)
	)
	for _, d := range days {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			q, err := c.fetchFallback(ctx, from, to, d)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				return
			}
			out[d] = q
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if len(out) != len(days) {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, ctx.Err())
	}
	return out, nil
}
