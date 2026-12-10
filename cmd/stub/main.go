// Local stand-in for the Kalshi REST API, used for offline demos and for every check on networks where Kalshi is unreachable.
// Serves /trade-api/v2/markets/trades (steady trades on three tickers plus one scripted jump, timestamps relative to now) and /markets/{ticker}.
// Shapes copy the real samples in the design notes; it holds no state beyond the clock.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/ops"
)

const (
	maxBack  = 15 * time.Minute // never generate further back than this
	jumpLow  = 0.20
	jumpHigh = 0.65
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // once shutdown has begun, a second signal kills the process the default way
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "stub:", err)
		os.Exit(1)
	}
}

type script struct {
	window time.Duration // must equal the detector's window
	every  int64         // a jump every N windows
}

func run(ctx context.Context, getenv func(string) string) error {
	sc := script{window: 5 * time.Minute, every: 6}
	if v := getenv("STUB_WINDOW"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 10*time.Second {
			return fmt.Errorf("STUB_WINDOW=%q: want a duration of at least 10s", v)
		}
		sc.window = d
	}
	if v := getenv("STUB_JUMP_EVERY"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 2 {
			return fmt.Errorf("STUB_JUMP_EVERY=%q: want an integer of at least 2", v)
		}
		sc.every = n
	}
	addr := getenv("STUB_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	ops.HealthcheckArg(addr)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /trade-api/v2/markets/trades", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		now := time.Now().UTC()
		from := now.Add(-maxBack)
		if ts, err := strconv.ParseInt(q.Get("min_ts"), 10, 64); err == nil && time.Unix(ts, 0).After(from) {
			from = time.Unix(ts, 0).UTC()
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit < 1 || limit > 1000 {
			limit = 100
		}
		offset, _ := strconv.Atoi(q.Get("cursor"))
		all := sc.trades(from, now) // newest first, like the real API
		page, next := all[min(max(offset, 0), len(all)):], ""
		if len(page) > limit {
			page, next = page[:limit], strconv.Itoa(offset+limit)
		}
		writeJSON(w, map[string]any{"trades": page, "cursor": next})
	})
	mux.HandleFunc("GET /trade-api/v2/markets/{ticker}", func(w http.ResponseWriter, r *http.Request) {
		m, ok := marketFor(r.PathValue("ticker"), time.Now().UTC())
		if !ok {
			http.Error(w, `{"error":{"code":"not_found"}}`, http.StatusNotFound)
			return
		}
		writeJSON(w, map[string]any{"market": m})
	})
	return ops.Serve(ctx, addr, mux)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func tickers(now time.Time) (weather, fed, combo string) {
	day := strings.ToUpper(now.Format("06Jan02"))
	return "KXHIGHNY-" + day + "-T52", "KXFEDDECISION-27JAN-H0", "KXMVESPORTS-" + day + "-A1B2"
}

// trades is a pure function of the clock, so every poll sees the same history.
// The weather ticker flips between two price levels at the start of every Nth
// window, with a burst of volume; everything else is steady background.
func (s script) trades(from, to time.Time) []map[string]any {
	weather, fed, combo := tickers(to)
	w := int64(s.window / time.Second)
	var out []map[string]any
	add := func(sec int64, ticker string, price float64, count string, block bool) {
		out = append(out, map[string]any{
			"trade_id":           fmt.Sprintf("%s-%d-%s", ticker, sec, count),
			"ticker":             ticker,
			"count_fp":           count,
			"yes_price_dollars":  strconv.FormatFloat(price, 'f', 4, 64),
			"no_price_dollars":   strconv.FormatFloat(1-price, 'f', 4, 64),
			"taker_outcome_side": "yes",
			"taker_book_side":    "bid",
			"is_block_trade":     block,
			"created_time":       time.Unix(sec, 250_000_000).UTC().Format(time.RFC3339Nano),
		})
	}
	for sec := to.Unix(); sec >= from.Unix(); sec-- { // newest first
		idx := sec / w
		level := jumpLow
		if (idx/s.every)%2 == 1 {
			level = jumpHigh
		}
		if idx%s.every == 0 && sec%w < w/5 {
			add(sec, weather, level, "100.00", false) // the burst that carries the jump
		}
		if sec%2 == 0 {
			add(sec, weather, level, "1.00", false)
		}
		if sec%3 == 0 {
			add(sec, fed, 0.41, "5.00", false)
		}
		if sec%20 == 0 {
			add(sec, combo, 0.07, "10.00", false)
		}
		if sec%60 == 0 {
			add(sec, fed, 0.41, "5000.00", true)                                                     // a block trade: routed to skipped
			out = append(out, map[string]any{"trade_id": fmt.Sprintf("bad-%d", sec), "ticker": fed}) // malformed: dropped
		}
	}
	return out
}

func marketFor(ticker string, now time.Time) (map[string]any, bool) {
	weather, fed, _ := tickers(now)
	day := now.Format("Jan 2, 2006")
	switch ticker {
	case weather:
		return map[string]any{
			"ticker": ticker, "event_ticker": strings.TrimSuffix(ticker, "-T52"), "status": "active",
			"title":           "Will the high temp in NYC be >52° on " + day + "?",
			"rules_primary":   "If the maximum temperature recorded at New York City (CLINYC) for " + day + ", is greater than 52° fahrenheit according to The Weather Company, then the market resolves to Yes.",
			"rules_secondary": "The Weather Company's value is official. Preliminary readings may differ. Expiration may be held for material data errors.",
			"close_time":      now.Truncate(24 * time.Hour).Add(29 * time.Hour).Format(time.RFC3339),
		}, true
	case fed:
		return map[string]any{
			"ticker": ticker, "event_ticker": "KXFEDDECISION-27JAN", "status": "active",
			"title":           "Will the Federal Reserve hold rates in January 2027?",
			"rules_primary":   "If the Federal Reserve leaves the federal funds target range unchanged at its January 2027 meeting, then the market resolves to Yes.",
			"rules_secondary": "",
			"close_time":      "2027-01-27T19:00:00Z",
		}, true
	}
	return nil, false
}
