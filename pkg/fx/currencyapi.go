package fx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// The fallback rate source: the open-source currency-api
// (https://github.com/fawazahmed0/exchange-api), daily rates for well over
// 150 currencies, published as static JSON files on a CDN with no API key.
// It is asked only for the pairs Frankfurter has no rate for (the
// currencies the ECB does not publish, such as VND or AED), and quotes
// every pair directly, so no cross rate has to be derived here.
//
// A file per base currency and date:
//
//	<FallbackURL>@<YYYY-MM-DD | latest>/v1/currencies/<from>.json
//	{"date": "2026-03-02", "<from>": {"<to>": 0.0000391, ...}}
//
// Codes are lower case in the URL and the body. A date before the source's
// history (it starts in March 2024) or an unknown currency is a 404.

// DefaultFallbackURL is the currency-api on the jsDelivr CDN.
const DefaultFallbackURL = "https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api"

// FallbackSource is the rate_source value for rates from the currency-api.
const FallbackSource = "currency_api"

// fetchFallback asks the currency-api for one rate; requested is "latest" or
// YYYY-MM-DD.
func (c *Client) fetchFallback(ctx context.Context, from, to, requested string) (Quote, error) {
	base := strings.TrimRight(c.FallbackURL, "/")
	lf, lt := strings.ToLower(from), strings.ToLower(to)
	u := fmt.Sprintf("%s@%s/v1/currencies/%s.json", base, requested, lf)
	var out map[string]json.RawMessage
	// A file holds every quote currency of the base (cryptocurrencies too),
	// a few tens of KiB.
	if err := c.getJSON(ctx, u, 1<<20, &out); err != nil {
		return Quote{}, err
	}
	var date string
	if err := json.Unmarshal(out["date"], &date); err != nil {
		return Quote{}, fmt.Errorf("%w: date: %v", ErrBadUpstream, err)
	}
	raw, ok := out[lf]
	if !ok {
		return Quote{}, fmt.Errorf("%w: no %q object", ErrBadUpstream, lf)
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var rates map[string]json.Number
	if err := dec.Decode(&rates); err != nil {
		return Quote{}, fmt.Errorf("%w: %v", ErrBadUpstream, err)
	}
	r, ok := rates[lt]
	if !ok {
		return Quote{}, ErrUnsupported
	}
	return quote(from, to, r.String(), date, FallbackSource)
}
