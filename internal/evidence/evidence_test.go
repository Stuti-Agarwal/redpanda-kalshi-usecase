// httptest-backed tests: identifier validation, redirect refusal, size cap, status classing, NWS and GDELT fixture parsing.
// Fails if the fetch guard or the parsers break.
// No real network.

package evidence

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

func client(t *testing.T, h http.Handler) (*Client, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("User-Agent") != "test-agent" {
			t.Errorf("missing User-Agent on %s", r.URL.Path)
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	stations := filepath.Join(t.TempDir(), "stations.json")
	os.WriteFile(stations, []byte(`{"KXHIGHNY":"KNYC"}`), 0o600)
	c, err := New(config.Sources{KalshiURL: srv.URL + "/trade-api/v2/", NWSURL: srv.URL, GDELTURL: srv.URL,
		UserAgent: "test-agent", Stations: stations, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return c, &hits
}

var ctx = context.Background()

func TestMarket(t *testing.T) {
	c, hits := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/trade-api/v2/markets/KXHIGHNY-26DEC08-T52":
			fmt.Fprint(w, `{"market":{"ticker":"KXHIGHNY-26DEC08-T52","title":"High temp NYC","rules_primary":"Primary.","rules_secondary":"Secondary.","close_time":"2026-12-09T05:00:00Z"}}`)
		case "/trade-api/v2/markets/GONE":
			http.NotFound(w, r)
		case "/trade-api/v2/markets/BUSY":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/trade-api/v2/markets/OTHER":
			fmt.Fprint(w, `{"market":{"ticker":"SOMETHING-ELSE"}}`)
		}
	}))
	m, err := c.Market(ctx, "KXHIGHNY-26DEC08-T52")
	if err != nil || m.Series != "KXHIGHNY" || m.Rules != "Primary.\nSecondary." || m.CloseTime.IsZero() || !c.HasWeather(m) {
		t.Fatalf("%+v %v", m, err)
	}
	c.Market(ctx, "KXHIGHNY-26DEC08-T52")
	if hits.Load() != 1 {
		t.Fatalf("second lookup was not served from the cache: %d requests", hits.Load())
	}
	if _, err := c.Market(ctx, "GONE"); !retry.IsPermanent(err) {
		t.Fatalf("404 must be permanent: %v", err)
	}
	if _, err := c.Market(ctx, "BUSY"); err == nil || retry.IsPermanent(err) {
		t.Fatalf("503 must be transient: %v", err)
	}
	if _, err := c.Market(ctx, "OTHER"); !retry.IsPermanent(err) {
		t.Fatalf("a reply for another ticker must be refused: %v", err)
	}
	// Identifiers that could change the URL never leave the process.
	before := hits.Load()
	for _, bad := range []string{"../../admin", "A/B", "a b", "", "A?x=1", "kxlower"} {
		if _, err := c.Market(ctx, bad); !retry.IsPermanent(err) {
			t.Errorf("ticker %q accepted: %v", bad, err)
		}
	}
	if hits.Load() != before {
		t.Fatal("a bad ticker reached the network")
	}
}

func TestRedirectToAnotherHostIsRefused(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherHits.Add(1)
		fmt.Fprint(w, `{"market":{"ticker":"A"}}`)
	}))
	defer other.Close()
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	if _, err := c.Market(ctx, "A"); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("want a redirect refusal, got %v", err)
	}
	if otherHits.Load() != 0 {
		t.Fatal("the other host was contacted")
	}
}

func TestOversizeBodyIsNotAccepted(t *testing.T) {
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"market":{"ticker":"A","title":"`+strings.Repeat("x", maxBody)+`"}}`)
	}))
	if _, err := c.Market(ctx, "A"); err == nil {
		t.Fatal("a body over the cap was parsed")
	}
}

func TestWeather(t *testing.T) {
	var gotPath, gotQuery string
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		// Shape copied from a live api.weather.gov reply, newest first, one null reading.
		fmt.Fprint(w, `{"features":[
		 {"properties":{"timestamp":"2026-12-09T19:51:00+00:00","textDescription":"Clear","temperature":{"unitCode":"wmoUnit:degC","value":10.6}}},
		 {"properties":{"timestamp":"2026-12-09T18:51:00+00:00","textDescription":"","temperature":{"unitCode":"wmoUnit:degC","value":null}}},
		 {"properties":{"timestamp":"2026-12-09T17:51:00+00:00","textDescription":"Clear","temperature":{"unitCode":"wmoUnit:degC","value":11.7}}}]}`)
	}))
	from := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	items, err := c.Fetch(ctx, market.Weather, market.Market{Series: "KXHIGHNY"}, "", from, from.Add(8*time.Hour))
	if err != nil || len(items) != 2 {
		t.Fatalf("%v %+v", err, items)
	}
	if gotPath != "/stations/KNYC/observations" || !strings.Contains(gotQuery, "start=2026-12-09T13%3A00%3A00Z") {
		t.Fatalf("request %s?%s", gotPath, gotQuery)
	}
	if !items[0].Time.Before(items[1].Time) || !strings.Contains(items[0].Text, "53.1°F (11.7°C)") || items[0].Source != "api.weather.gov KNYC" {
		t.Fatalf("%+v", items)
	}
	if _, err := c.Fetch(ctx, market.Weather, market.Market{Series: "KXUNKNOWN"}, "", from, from); err == nil {
		t.Fatal("unknown series must not fetch")
	}
}

func TestNews(t *testing.T) {
	var gotQuery string
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("query")
		if gotQuery == "plain text reply" {
			fmt.Fprint(w, "Your query was too short or too long.") // GDELT does this with status 200
			return
		}
		fmt.Fprint(w, `{"articles":[
		 {"url":"https://example.com/b","title":"Later headline","seendate":"20261209T143000Z","domain":"example.com"},
		 {"url":"https://example.com/a","title":"Earlier headline","seendate":"20261209T120000Z","domain":"example.com"},
		 {"url":"https://example.com/c","title":"  ","seendate":"20261209T120000Z","domain":"example.com"},
		 {"url":"https://example.com/d","title":"No date","seendate":"yesterday","domain":"example.com"}]}`)
	}))
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	items, err := c.Fetch(ctx, market.News, market.Market{}, `"Fed" OR sourcecountry:us (rates) a an`, now.Add(-time.Hour), now)
	if err != nil || len(items) != 2 || items[0].Text != "Earlier headline" || !items[0].Time.Equal(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("%v %+v", err, items)
	}
	if gotQuery != "Fed sourcecountry rates" {
		t.Fatalf("query operators survived: %q", gotQuery)
	}
	c.lastNews = time.Time{} // skip the 5 s spacing in tests
	if _, err := c.Fetch(ctx, market.News, market.Market{}, "plain text reply", now, now); err == nil {
		t.Fatal("a non-JSON 200 must be an error, so the evidence is marked incomplete")
	}
	if _, err := c.Fetch(ctx, market.News, market.Market{}, "?? !! a", now, now); err == nil {
		t.Fatal("an empty query must not be sent")
	}
}

func TestNewsRequestsAreSpaced(t *testing.T) {
	c, _ := client(t, http.NotFoundHandler())
	c.lastNews = time.Now()
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := c.waitNews(short); err == nil {
		t.Fatal("a second request inside 5 s was allowed through")
	}
}

func TestStationTableIsValidated(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	os.WriteFile(p, []byte(`{"KXHIGHNY":"../../etc"}`), 0o600)
	if _, err := New(config.Sources{Stations: p}); err == nil {
		t.Fatal("bad station id accepted")
	}
}
