// httptest-backed tests: identifier validation, redirect refusal, size cap, status classing, NWS and GDELT fixture parsing.
// Fails if the fetch guard or the parsers break.
// No real network.

package evidence

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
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
	c, err := New(config.Sources{KalshiURL: srv.URL + "/trade-api/v2/", NWSURL: srv.URL, GDELTURL: srv.URL, FedURL: srv.URL, RSSURL: srv.URL + "/feed.xml", UserAgent: "test-agent"},
		&http.Client{Timeout: 2 * time.Second}, strings.NewReader(`{"KXHIGHNY":"KNYC"}`))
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

// The fixture is a real reply recorded on 2026-12-10 from https://www.federalreserve.gov/feeds/press_all.xml
func TestParseRSSRecordedFeed(t *testing.T) {
	parse := func(q string, from, to time.Time) []market.Item {
		t.Helper()
		f, err := os.Open("testdata/fed_press_rss.xml")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		items, err := parseRSS(f, "www.federalreserve.gov", q, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	dec9 := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	// Two releases went out at 19:00 GMT on 9 December; the feed's date has a one-digit day and sits in CDATA.
	items := parse("Federal Reserve interest rates", dec9, dec9.Add(24*time.Hour))
	if len(items) != 2 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	first := items[0]
	if !first.Time.Equal(dec9.Add(19*time.Hour)) || first.Source != "www.federalreserve.gov" || first.Text != "Federal Reserve issues FOMC statement" ||
		first.URL != "https://www.federalreserve.gov/newsevents/pressreleases/monetary20261209a.htm" {
		t.Fatalf("%+v", first)
	}
	// The window is ours to enforce: one minute short of the release time finds nothing.
	if got := parse("Federal Reserve interest rates", dec9, dec9.Add(19*time.Hour-time.Minute)); len(got) != 0 {
		t.Fatalf("items after the window end were kept: %+v", got)
	}
	// The category counts as text to match: "monetary" is in no title that day.
	if got := parse("monetary", dec9, dec9.Add(24*time.Hour)); len(got) != 2 {
		t.Fatalf("category match: %+v", got)
	}
	// A query with no word in common gets nothing, and short words do not match by accident.
	if got := parse("bitcoin halving the of fed", dec9.Add(-30*24*time.Hour), dec9.Add(24*time.Hour)); len(got) != 0 {
		t.Fatalf("unrelated query matched: %+v", got)
	}
	if _, err := parseRSS(strings.NewReader("<html><body>Too many requests"), "x", "q", dec9, dec9.Add(time.Hour)); err == nil {
		t.Fatal("a non-feed body must be an error")
	}
}

func TestNewsFallsBackToRSS(t *testing.T) {
	now := time.Now().UTC()
	feed := `<rss><channel>
	 <item><title>Fed statement in window</title><link>https://evil.example/x</link><pubDate>` + now.Add(-30*time.Minute).Format(time.RFC1123) + `</pubDate></item>
	 <item><title>Fed statement that claims the future</title><pubDate>` + now.Add(48*time.Hour).Format(time.RFC1123) + `</pubDate></item>
	 <item><title>Fed statement, zone by name</title><pubDate>` + now.Add(-30*time.Minute).Format("Mon, 2 Jan 2006 15:04:05") + ` ZZT</pubDate></item>
	 <item><title>Fed statement, numeric zone</title><pubDate>` + now.Add(-20*time.Minute).In(time.FixedZone("", -5*3600)).Format(time.RFC1123Z) + `</pubDate></item>
	 <item><title>Unrelated in window</title><pubDate>` + now.Add(-10*time.Minute).Format(time.RFC1123) + `</pubDate></item>
	 <item><title>Fed statement with no date</title></item></channel></rss>`
	rssFails := false
	var paths []string
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch {
		case r.URL.Path != "/feed.xml":
			w.WriteHeader(http.StatusTooManyRequests) // what GDELT did on every attempt
		case rssFails:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			fmt.Fprint(w, feed)
		}
	}))
	items, err := c.Fetch(ctx, market.News, market.Market{}, `"statement" rates`, now.Add(-time.Hour), now)
	// The future-dated item, the one whose zone we cannot read, the unrelated one and the undated one are dropped.
	if len(items) != 2 || items[0].Text != "Fed statement in window" || items[1].Text != "Fed statement, numeric zone" {
		t.Fatalf("%v %+v", err, items)
	}
	// One publisher's feed is not a news search: the GDELT failure still marks the evidence incomplete.
	if err == nil || !strings.Contains(err.Error(), "429") || !errors.Is(err, market.ErrFallbackOnly) {
		t.Fatalf("fallback items must come with the GDELT error and the fallback-only mark, got %v", err)
	}
	if got := items[0].Fetched; got.Before(now) || time.Since(got) > time.Minute {
		t.Fatalf("our own fetch time must be recorded next to the published time: %v", got)
	}
	// Only our two fixed endpoints were called: the link inside the feed is never dialled.
	if len(paths) != 2 || paths[0] != "/api/v2/doc/doc" || paths[1] != "/feed.xml" {
		t.Fatalf("requests: %v", paths)
	}
	c.lastNews, rssFails = time.Time{}, true
	if items, err := c.Fetch(ctx, market.News, market.Market{}, "statement rates", now.Add(-time.Hour), now); err == nil || len(items) != 0 || !strings.Contains(err.Error(), "503") || errors.Is(err, market.ErrFallbackOnly) {
		t.Fatalf("both sources down: %v %+v", err, items)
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
	for _, bad := range []string{`{"KXHIGHNY":"../../etc"}`, `not json`} {
		if _, err := New(config.Sources{}, &http.Client{}, strings.NewReader(bad)); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}

func TestFullGDELTPageIsReportedAsTruncated(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	n := gdeltMax
	var paths []string
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if got := r.URL.Query().Get("maxrecords"); got != "250" {
			t.Errorf("maxrecords=%s", got)
		}
		arts := make([]string, n)
		for i := range arts {
			arts[i] = fmt.Sprintf(`{"url":"https://example.com/%d","title":"Fed headline %d","seendate":"20261209T14%02d00Z","domain":"example.com"}`, i, i, i%60)
		}
		fmt.Fprintf(w, `{"articles":[%s]}`, strings.Join(arts, ","))
	}))
	// A full page: GDELT had more than it returned, so the caller must be told the window is not covered.
	items, err := c.Fetch(ctx, market.News, market.Market{}, "Fed rates", now.Add(-24*time.Hour), now)
	if !errors.Is(err, ErrTruncated) || len(items) != gdeltMax {
		t.Fatalf("err=%v items=%d", err, len(items))
	}
	if items[0].TimeKind != market.TimeSeen || items[0].Time.After(items[len(items)-1].Time) {
		t.Fatalf("items must be oldest first and marked as crawler-seen: %+v", items[0])
	}
	if len(paths) != 1 {
		t.Fatalf("a truncated answer is still an answer; the fallback feed must not be asked: %v", paths)
	}
	// One short of the cap is a complete answer.
	n, c.lastNews = gdeltMax-1, time.Time{}
	if items, err := c.Fetch(ctx, market.News, market.Market{}, "Fed rates", now.Add(-24*time.Hour), now); err != nil || len(items) != gdeltMax-1 {
		t.Fatalf("err=%v items=%d", err, len(items))
	}
}

func TestMarketDownOnlyForTransientFailures(t *testing.T) {
	status := http.StatusServiceUnavailable
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		fmt.Fprint(w, `{"market":{"ticker":"KXHIGHNY-26DEC08-T52","title":"t","rules_primary":"r","close_time":"2026-12-09T05:00:00Z"}}`)
	}))
	if c.MarketDown() {
		t.Fatal("down before any call")
	}
	if _, err := c.Market(ctx, "KXHIGHNY-26DEC08-T52"); err == nil || !c.MarketDown() {
		t.Fatalf("a 503 from the market lookup must mark it down: %v", err)
	}
	// A 404 is about this ticker, not about Kalshi: the record goes to the DLQ and the worker carries on.
	status = http.StatusNotFound
	if _, err := c.Market(ctx, "KXHIGHNY-26DEC08-T52"); !retry.IsPermanent(err) || c.MarketDown() {
		t.Fatalf("a 404 must not pause the worker: %v down=%v", err, c.MarketDown())
	}
	status = http.StatusServiceUnavailable
	c.Market(ctx, "KXHIGHNY-26DEC08-T52")
	status = http.StatusOK
	if _, err := c.Market(ctx, "KXHIGHNY-26DEC08-T52"); err != nil || c.MarketDown() {
		t.Fatalf("a good answer must clear the mark: %v", err)
	}
}

// A five-minute station fills a twelve-hour window with 144 readings. Cutting them here would drop the
// oldest ones, the readings before the move, without explain ever learning that the list was cut.
func TestWeatherKeepsEveryObservation(t *testing.T) {
	from := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var obs []string
		for i := range 40 {
			obs = append(obs, fmt.Sprintf(`{"properties":{"timestamp":%q,"temperature":{"value":10}}}`, from.Add(time.Duration(i)*5*time.Minute).Format(time.RFC3339)))
		}
		fmt.Fprintf(w, `{"features":[%s]}`, strings.Join(obs, ","))
	}))
	items, err := c.Fetch(ctx, market.Weather, market.Market{Series: "KXHIGHNY"}, "", from, from.Add(12*time.Hour))
	if err != nil || len(items) != 40 || !items[0].Time.Equal(from) {
		t.Fatalf("%v: got %d items", err, len(items))
	}
}
