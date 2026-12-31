package fx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// keyCache is a Cache keyed by lookup, like the store.
type keyCache struct {
	mu sync.Mutex
	m  map[string][3]string // base/quote/requested -> rate, date, source
	at time.Time
}

func (k *keyCache) FXLookup(_ context.Context, b, q, r string) (string, string, string, time.Time, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[b+"/"+q+"/"+r]
	return v[0], v[1], v[2], k.at, ok, nil
}

func (k *keyCache) FXStore(_ context.Context, b, q, r, d, rate, src string, at time.Time) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string][3]string{}
	}
	k.m[b+"/"+q+"/"+r] = [3]string{rate, d, src}
	k.at = at
	return nil
}

// frankfurterStub knows only USD, EUR and THB; it answers single dates and
// time series (working days 2026-03-02..06 and 09..13).
func frankfurterStub(t *testing.T, hits *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		known := map[string]bool{"USD": true, "EUR": true, "THB": true}
		if !known[r.URL.Query().Get("from")] || !known[r.URL.Query().Get("to")] {
			http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
			return
		}
		if strings.Contains(r.URL.Path, "..") {
			if r.URL.Path != "/2026-02-22..2026-03-09" {
				t.Errorf("series path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"base":"USD","start_date":"2026-02-27","end_date":"2026-03-09","rates":{
				"2026-02-27":{"THB":30.9},"2026-03-02":{"THB":31.0},"2026-03-03":{"THB":31.1},
				"2026-03-06":{"THB":31.4},"2026-03-09":{"THB":31.5}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"amount":1.0,"base":"USD","date":"2026-03-06","rates":{"THB":31.4}}`))
	}))
}

// currencyAPIStub serves <base>@<date>/v1/currencies/vnd.json.
func currencyAPIStub(t *testing.T, hits *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// Path: /pkg@<date>/v1/currencies/<from>.json
		at := strings.Index(r.URL.Path, "@")
		rest := r.URL.Path[at+1:]
		date, file, _ := strings.Cut(rest, "/v1/currencies/")
		if file != "vnd.json" {
			http.NotFound(w, r)
			return
		}
		if date == "latest" {
			date = "2026-03-13"
		}
		_, _ = w.Write([]byte(`{"date":"` + date + `","vnd":{"thb":0.0013,"usd":3.91e-05,"btc":4.1e-10}}`))
	}))
}

func TestFallbackSource(t *testing.T) {
	var fHits, cHits atomic.Int32
	ff, ca := frankfurterStub(t, &fHits), currencyAPIStub(t, &cHits)
	defer ff.Close()
	defer ca.Close()
	now := time.Date(2026, 3, 13, 12, 0, 0, 0, time.UTC)
	cache := &keyCache{}
	c := &Client{BaseURL: ff.URL, FallbackURL: ca.URL + "/pkg", Cache: cache, Clock: func() time.Time { return now }}
	ctx := context.Background()

	// ECB pair: Frankfurter only.
	q, err := c.Rate(ctx, "USD", "THB", "", nil)
	if err != nil || q.Source != Source || q.Rate != "31.4" || cHits.Load() != 0 {
		t.Fatalf("ecb: %+v %v (fallback hits %d)", q, err, cHits.Load())
	}
	// Non-ECB pair: Frankfurter says no, the fallback answers.
	q, err = c.Rate(ctx, "vnd", "thb", "2026-03-04", nil)
	if err != nil || q.Source != FallbackSource || q.Rate != "0.0013" || q.Date != "2026-03-04" || q.From != "VND" || q.To != "THB" {
		t.Fatalf("fallback: %+v %v", q, err)
	}
	// An exponent in the rate is parsed exactly.
	if q, err = c.Rate(ctx, "VND", "USD", "2026-03-04", nil); err != nil || q.Rate != "0.0000391" {
		t.Fatalf("exponent: %+v %v", q, err)
	}
	// The source is cached with the rate.
	if q, ok := c.Cached(ctx, "VND", "THB", "2026-03-04", nil); !ok || q.Source != FallbackSource {
		t.Errorf("cached: %+v %v", q, ok)
	}
	// Frankfurter is not asked again for a pair it does not quote.
	before := fHits.Load()
	if _, err := c.Rate(ctx, "VND", "THB", "2026-03-05", nil); err != nil || fHits.Load() != before {
		t.Errorf("known unsupported: hits %d -> %d, %v", before, fHits.Load(), err)
	}
	// Neither source has it.
	if _, err := c.Rate(ctx, "XAU", "THB", "", nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unknown: %v", err)
	}
	// Without a fallback, a non-ECB pair is unsupported.
	c2 := &Client{BaseURL: ff.URL, Clock: c.Clock}
	if _, err := c2.Rate(ctx, "VND", "THB", "", nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("no fallback: %v", err)
	}
}

func TestFallbackNotUsedWhenFrankfurterDown(t *testing.T) {
	var cHits atomic.Int32
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer down.Close()
	ca := currencyAPIStub(t, &cHits)
	defer ca.Close()
	c := &Client{BaseURL: down.URL, FallbackURL: ca.URL + "/pkg"}
	if _, err := c.Rate(context.Background(), "USD", "THB", "", nil); !errors.Is(err, ErrUnavailable) || cHits.Load() != 0 {
		t.Errorf("err %v, fallback hits %d", err, cHits.Load())
	}
}

func TestRatesOnSeries(t *testing.T) {
	var fHits, cHits atomic.Int32
	ff, ca := frankfurterStub(t, &fHits), currencyAPIStub(t, &cHits)
	defer ff.Close()
	defer ca.Close()
	now := time.Date(2026, 3, 13, 12, 0, 0, 0, time.UTC)
	cache := &keyCache{}
	c := &Client{BaseURL: ff.URL, FallbackURL: ca.URL + "/pkg", Cache: cache, Clock: func() time.Time { return now }}
	ctx := context.Background()

	// 03-07/08 are a weekend (rate of Friday 03-06); 03-01 a Sunday (rate of
	// Friday 02-27, before the first date); 03-13 is today (latest).
	days := []string{"2026-03-03", "2026-03-07", "2026-03-08", "2026-03-01", "2026-03-09", "2026-03-13", "2026-03-03"}
	got, err := c.RatesOn(ctx, "usd", "thb", days, time.UTC, true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"2026-03-01": {"30.9", "2026-02-27"}, "2026-03-03": {"31.1", "2026-03-03"},
		"2026-03-07": {"31.4", "2026-03-06"}, "2026-03-08": {"31.4", "2026-03-06"},
		"2026-03-09": {"31.5", "2026-03-09"}, "2026-03-13": {"31.4", "2026-03-06"},
	}
	if len(got) != len(want) {
		t.Errorf("got %d dates: %v", len(got), got)
	}
	for d, w := range want {
		if q := got[d]; q.Rate != w[0] || q.Date != w[1] || q.Source != Source {
			t.Errorf("%s: %+v, want %v", d, q, w)
		}
	}
	if fHits.Load() != 2 { // one series + one latest
		t.Errorf("frankfurter hits %d, want 2", fHits.Load())
	}
	// Everything is cached now: no network, and offline works too.
	if _, err := c.RatesOn(ctx, "USD", "THB", days, time.UTC, true); err != nil || fHits.Load() != 2 {
		t.Errorf("cached: hits %d err %v", fHits.Load(), err)
	}
	if _, err := c.RatesOn(ctx, "USD", "THB", days, time.UTC, false); err != nil {
		t.Errorf("offline cached: %v", err)
	}
	if _, err := c.RatesOn(ctx, "USD", "THB", []string{"2026-02-02"}, time.UTC, false); !errors.Is(err, ErrUnavailable) {
		t.Errorf("offline miss: %v", err)
	}

	// A pair Frankfurter does not quote: the fallback, one date at a time.
	got, err = c.RatesOn(ctx, "VND", "THB", []string{"2026-03-02", "2026-03-07", "2026-03-13"}, time.UTC, true)
	if err != nil {
		t.Fatal(err)
	}
	for d, q := range got {
		wantDate := d
		if q.Source != FallbackSource || q.Rate != "0.0013" || q.Date != wantDate {
			t.Errorf("fallback %s: %+v", d, q)
		}
	}
	if cHits.Load() != 3 {
		t.Errorf("fallback hits %d, want 3", cHits.Load())
	}
}

// One failed fallback date fails the whole call with that date's error, not
// with the cancellation it causes for the other dates, and at most
// fallbackParallel requests are in flight.
func TestRatesOnFallbackError(t *testing.T) {
	var fHits, inFlight, peak atomic.Int32
	ff := frankfurterStub(t, &fHits)
	defer ff.Close()
	ca := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		if strings.Contains(r.URL.Path, "@2026-03-01/") {
			http.NotFound(w, r) // ErrUnsupported
			return
		}
		select { // the others hang until the failure cancels them
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("request not cancelled after the first error")
		}
	}))
	defer ca.Close()
	now := time.Date(2026, 3, 13, 12, 0, 0, 0, time.UTC)
	c := &Client{BaseURL: ff.URL, FallbackURL: ca.URL + "/pkg", Clock: func() time.Time { return now }}
	days := []string{"2026-03-01", "2026-03-02", "2026-03-03", "2026-03-04", "2026-03-05", "2026-03-06", "2026-03-07"}
	if _, err := c.RatesOn(context.Background(), "VND", "THB", days, time.UTC, true); !errors.Is(err, ErrUnsupported) {
		t.Errorf("err %v, want ErrUnsupported", err)
	}
	if p := peak.Load(); p > fallbackParallel {
		t.Errorf("%d requests in flight, want at most %d", p, fallbackParallel)
	}
}
