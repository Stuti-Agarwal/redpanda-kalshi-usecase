// Handler tests with a fake Reader: bad label is 400, limit is capped, a script in an explanation is rendered escaped, CSP header present.
// Fails if validation or escaping regresses.
// No database.

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/store"
)

const evil = `<script>alert(1)</script>`

type fakeReader struct {
	got store.Filter
	err error
	fd  *market.Finding // served by Get instead of finding() when set
}

func finding() market.Finding {
	ws := time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	return market.Finding{
		ID: "KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z", Ticker: "KXHIGHNY-26DEC08-T52", Title: "Title " + evil,
		Label: market.Unexplained, Status: market.Review, Explanation: "Explanation " + evil, Confidence: 0.62,
		Move: market.Move{WindowStart: ws, WindowEnd: ws.Add(5 * time.Minute), PriceFrom: 0.12, PriceTo: 0.61, Contracts: 4210},
		Evidence: []market.Citation{
			{Item: market.Item{Source: "evil.example " + evil, URL: "http://plain.example/x", Time: ws}, Quote: "quote " + evil},
			{Item: market.Item{Source: "good.example", URL: "https://good.example/a", Time: ws}, Quote: "fine"},
		},
	}
}

func (f *fakeReader) List(_ context.Context, fl store.Filter) ([]market.Finding, error) {
	f.got = fl
	return []market.Finding{finding()}, f.err
}

func (f *fakeReader) Get(_ context.Context, id string) (market.Finding, bool, error) {
	fd := finding()
	if f.fd != nil {
		fd = *f.fd
	}
	return fd, id == fd.ID, f.err
}

func get(t *testing.T, r *fakeReader, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	New(r, slog.New(slog.NewTextHandler(io.Discard, nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	body, _ := io.ReadAll(rec.Result().Body)
	return rec.Result(), string(body)
}

func TestListValidatesAndCaps(t *testing.T) {
	r := &fakeReader{}
	for _, bad := range []string{"/api/findings?label=manipulation", "/api/findings?status=x", "/api/findings?limit=0", "/api/findings?limit=abc", "/?label=%3Cscript%3E"} {
		if resp, _ := get(t, r, bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, resp.StatusCode)
		}
	}
	resp, body := get(t, r, "/api/findings?label=Unexplained&status=review&limit=100000")
	if resp.StatusCode != 200 || r.got.Limit != maxLimit || r.got.Label != market.Unexplained || r.got.Status != market.Review {
		t.Fatalf("status %d filter %+v", resp.StatusCode, r.got)
	}
	if !strings.Contains(body, `"finding_id":"KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z"`) || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("body %s", body)
	}
	get(t, r, "/api/findings")
	if r.got.Limit != defaultLimit {
		t.Fatalf("default limit %d", r.got.Limit)
	}
}

func TestGetValidatesTheID(t *testing.T) {
	r := &fakeReader{}
	for path, want := range map[string]int{
		"/api/findings/KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z": 200,
		"/api/findings/KXOTHER-1:2026-12-08T19:00:00Z":            404,
		"/api/findings/no-colon":                                  400,
		"/api/findings/lower:case":                                400,
		"/api/findings/" + strings.Repeat("A", 200) + ":x":        400,
		"/finding/%3Cscript%3E:x":                                 400,
	} {
		if resp, _ := get(t, r, path); resp.StatusCode != want {
			t.Errorf("%s: status %d, want %d", path, resp.StatusCode, want)
		}
	}
}

func TestPagesEscapeEverythingFromOutside(t *testing.T) {
	r := &fakeReader{}
	for _, path := range []string{"/", "/finding/KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z"} {
		resp, body := get(t, r, path)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: status %d", path, resp.StatusCode)
		}
		if strings.Contains(body, evil) {
			t.Errorf("%s: a script tag from model output or evidence reached the page unescaped", path)
		}
		if !strings.Contains(body, "&lt;script&gt;") {
			t.Errorf("%s: expected the escaped text to be shown", path)
		}
		// html/template already defuses javascript: URLs; the https rule is ours, so test it with plain http.
		if strings.Contains(body, `href="http://`) {
			t.Errorf("%s: a non-https URL became a link", path)
		}
		csp := resp.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: security headers missing: %q", path, csp)
		}
	}
	_, body := get(t, r, "/finding/KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z")
	if !strings.Contains(body, `href="https://good.example/a" rel="noopener noreferrer"`) {
		t.Error("the https evidence link is missing or lacks rel")
	}
}

func TestDetailSaysHowANearCloseFindingWasProduced(t *testing.T) {
	const path = "/finding/KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z"
	fd := finding()
	fd.Label, fd.Status = market.Expected, market.Review
	_, body := get(t, &fakeReader{fd: &fd}, path)
	if !strings.Contains(body, "No model was used") || !strings.Contains(body, "review queue because of its size (4210 contracts)") || strings.Contains(body, "The model selects evidence") {
		t.Errorf("near close, large:\n%s", body)
	}
	fd.Status = market.Published
	if _, body = get(t, &fakeReader{fd: &fd}, path); !strings.Contains(body, "No model was used") || strings.Contains(body, "because of its size") {
		t.Error("near close, small: the size note must not show")
	}
	if _, body = get(t, &fakeReader{}, path); strings.Contains(body, "No model was used") || !strings.Contains(body, "The model selects evidence") {
		t.Error("an ordinary finding must describe the model steps")
	}
}

func TestStoreErrorsAreNotLeaked(t *testing.T) {
	r := &fakeReader{err: errors.New("pq: password authentication failed for user api_ro at 10.0.0.5")}
	resp, body := get(t, r, "/api/findings")
	if resp.StatusCode != 500 || strings.Contains(body, "password") || strings.Contains(body, "10.0.0.5") {
		t.Fatalf("status %d body %s", resp.StatusCode, body)
	}
}

func TestPublicHandlerHasNoOpsRoutes(t *testing.T) {
	// Readiness prints dependency errors and metrics describe the process; both live on the ops port only.
	for _, path := range []string{"/metrics", "/readyz", "/healthz"} {
		if resp, _ := get(t, &fakeReader{}, path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s on the public handler: status %d, want 404", path, resp.StatusCode)
		}
	}
}
