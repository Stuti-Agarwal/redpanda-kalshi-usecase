// FOMC statement pages from a hand-written fixture: the decision sentence and the release time, per day.
// Fails if a statement is missed, mistimed, or a page we cannot parse passes as "no statement".
// No real network.

package evidence

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

func TestFedReadsTheStatementForEachDay(t *testing.T) {
	page, err := os.ReadFile("testdata/fomc_statement.html")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/newsevents/pressreleases/monetary20261209a.htm" {
			w.Write(page)
			return
		}
		http.NotFound(w, r)
	}))
	// From the evening of the 8th to the evening of the 9th, Eastern: two days to read.
	from, to := time.Date(2026, 12, 8, 23, 0, 0, 0, time.UTC), time.Date(2026, 12, 9, 23, 0, 0, 0, time.UTC)
	items, err := c.Fetch(ctx, market.Fed, market.Market{}, "", from, to)
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %+v", err, items)
	}
	it := items[0]
	want := "The Committee decided to raise the target range for the federal funds rate by 1/4 percentage point to 4 to 4-1/4 percent"
	if it.Text != want || !it.Time.Equal(time.Date(2026, 12, 9, 19, 0, 0, 0, time.UTC)) || it.TimeKind != market.TimePublished ||
		!strings.HasSuffix(it.URL, "/monetary20261209a.htm") || it.Source == "" {
		t.Fatalf("%+v", it)
	}
	if len(paths) != 2 || paths[0] != "/newsevents/pressreleases/monetary20261208a.htm" {
		t.Fatalf("requests: %v", paths)
	}

	// A statement released after `to` is not returned.
	if items, err := c.Fetch(ctx, market.Fed, market.Market{}, "", from, to.Add(-5*time.Hour)); err != nil || len(items) != 0 {
		t.Fatalf("statement after the window: %v %+v", err, items)
	}
}

func TestFedStatementWithoutReleaseTimeIsAnError(t *testing.T) {
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<p>the Committee decided to maintain the target range for the federal funds rate at 4 to 4-1/4 percent.</p>"))
	}))
	day := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if _, err := c.Fetch(ctx, market.Fed, market.Market{}, "", day, day.Add(time.Hour)); err == nil {
		t.Fatal("a statement with no release time must make the evidence incomplete")
	}
}

func TestParseStatementTimes(t *testing.T) {
	day := time.Date(2026, 7, 29, 0, 0, 0, 0, time.UTC)
	for page, want := range map[string]time.Time{
		"For release at 2:00 p.m. EDT ... decided to maintain the target range for the federal funds rate at 4 percent.":   time.Date(2026, 7, 29, 18, 0, 0, 0, time.UTC),
		"For release at 12:30 p.m. EST ... decided to lower the target range for the federal funds rate by 1/2 percentage": time.Date(2026, 7, 29, 17, 30, 0, 0, time.UTC),
		"For release at 8:00 a.m. EST ... decided to lower the target range for the federal funds rate by 1/2 percentage":  time.Date(2026, 7, 29, 13, 0, 0, 0, time.UTC),
	} {
		it, ok, err := parseStatement(page, day)
		if err != nil || !ok || !it.Time.Equal(want) {
			t.Errorf("%q: %v %v %v", page, it.Time, ok, err)
		}
	}
	if _, ok, err := parseStatement("For release at 2:00 p.m. EST. Minutes of the Board's discount rate meetings.", day); ok || err != nil {
		t.Fatal("a release with no rate decision is not a statement")
	}
}
