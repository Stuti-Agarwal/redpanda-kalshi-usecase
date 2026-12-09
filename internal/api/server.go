// HTTP handlers: JSON list and detail under /api/findings, the queue page and the finding page.
// Validates label, status, id and limit; sets CSP and other security headers; recovers from panics.
// Depends on a two-method Reader interface.

package api

import (
	"context"
	"embed"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/store"
)

const (
	defaultLimit = 50
	maxLimit     = 200
	maxIDLen     = 140 // ticker (<=100) + ':' + RFC 3339 time
)

// Reader is what the API needs from the store.
type Reader interface {
	List(ctx context.Context, f store.Filter) ([]market.Finding, error)
	Get(ctx context.Context, id string) (market.Finding, bool, error)
}

//go:embed web/*.html
var webFS embed.FS

var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"pct":   func(f float64) string { return strconv.Itoa(int(f*100+0.5)) + "%" },
	"cents": func(f float64) string { return strconv.Itoa(int(f*100+0.5)) + "¢" },
	"ts":    func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
	"mins":  func(s int64) string { return strconv.FormatInt(s/60, 10) + " min" },
	"words": func(s string) string { return strings.ReplaceAll(s, "_", " ") },
	// Only https links are rendered as links; anything else is shown as text.
	"https": func(s string) bool { u, err := url.Parse(s); return err == nil && u.Scheme == "https" && u.Host != "" },
}).ParseFS(webFS, "web/*.html"))

type server struct {
	r   Reader
	log *slog.Logger
}

// New returns the API routes wrapped in the middleware. The caller mounts ops routes beside it.
func New(r Reader, log *slog.Logger) http.Handler {
	s := &server{r: r, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/findings", s.list)
	mux.HandleFunc("GET /api/findings/{id}", s.get)
	mux.HandleFunc("GET /finding/{id}", s.detail)
	mux.HandleFunc("GET /{$}", s.index)
	return recoverPanic(log, securityHeaders(mux))
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.r.List(r.Context(), f)
	if err != nil {
		s.fail(w, "list", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": out})
}

func (s *server) get(w http.ResponseWriter, r *http.Request) {
	fd, ok := s.lookup(w, r)
	if ok {
		writeJSON(w, http.StatusOK, fd)
	}
}

func (s *server) index(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := s.r.List(r.Context(), f)
	if err != nil {
		s.fail(w, "index", err)
		return
	}
	s.render(w, "index.html", map[string]any{
		"Findings": out, "Label": f.Label,
		"Labels": []market.Label{market.Unexplained, market.NeedsReview, market.Explained, market.Expected},
	})
}

func (s *server) detail(w http.ResponseWriter, r *http.Request) {
	fd, ok := s.lookup(w, r)
	if ok {
		s.render(w, "detail.html", fd)
	}
}

// lookup validates the id, loads the finding and writes the error response itself.
func (s *server) lookup(w http.ResponseWriter, r *http.Request) (market.Finding, bool) {
	id := r.PathValue("id")
	ticker, _, found := strings.Cut(id, ":")
	if len(id) > maxIDLen || !found || !market.TickerRe.MatchString(ticker) {
		writeError(w, http.StatusBadRequest, "bad finding id")
		return market.Finding{}, false
	}
	fd, ok, err := s.r.Get(r.Context(), id)
	if err != nil {
		s.fail(w, "get", err)
		return fd, false
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
	}
	return fd, ok
}

func (s *server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		s.log.Error("render", "page", name, "err", err)
	}
}

// fail logs the cause and tells the client nothing about it.
func (s *server) fail(w http.ResponseWriter, op string, err error) {
	s.log.Error("request failed", "op", op, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func parseFilter(q url.Values) (store.Filter, error) {
	f := store.Filter{Limit: defaultLimit}
	var err error
	if v := q.Get("label"); v != "" {
		if f.Label, err = market.ParseLabel(v); err != nil {
			return f, err
		}
	}
	if v := q.Get("status"); v != "" {
		if f.Status, err = market.ParseStatus(v); err != nil {
			return f, err
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return f, &badParam{"limit must be a positive integer"}
		}
		f.Limit = min(n, maxLimit)
	}
	return f, nil
}

type badParam struct{ msg string }

func (b *badParam) Error() string { return b.msg }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func recoverPanic(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Error("panic", "path", r.URL.Path, "panic", v)
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
