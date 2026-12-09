// Pure move detection: tumbling event-time windows per ticker, closed by a watermark, compared against a trailing-hour volume baseline.
// Emits a Move when price change, contract count and volume multiple all pass; ignores repeated trade ids; evicts idle tickers.
// No I/O and no clock: time comes from the trades.

package detect

import (
	"math"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type Config struct {
	Window       time.Duration // window length, e.g. 5m
	Grace        time.Duration // how far the watermark trails the newest trade
	MinDelta     float64       // minimum |price change| in dollars
	MinContracts float64       // minimum contracts in the window
	VolumeMult   float64       // minimum multiple of the baseline
	Baseline     time.Duration // trailing span for the baseline, e.g. 1h
	IdleEvict    time.Duration // drop a ticker's state after this long without trades
}

type bucket struct {
	start     time.Time
	from, to  float64 // price before the window, last price in it
	contracts float64
	trades    int
	ids       map[string]struct{}
}

type state struct {
	cur      *bucket
	hist     []bucket // closed windows within the baseline span, oldest first
	last     float64  // last trade price seen
	lastSeen time.Time
}

// Detector is not safe for concurrent use; one goroutine owns it.
type Detector struct {
	cfg       Config
	tickers   map[string]*state
	watermark time.Time
	late      int
}

func New(cfg Config) *Detector { return &Detector{cfg: cfg, tickers: map[string]*state{}} }

// Late returns how many trades arrived for an already closed window and were dropped.
func (d *Detector) Late() int { return d.late }

// Tickers returns how many tickers hold state.
func (d *Detector) Tickers() int { return len(d.tickers) }

// Add counts one trade and returns the move, if any, of the window this trade closed.
// shortcut: tumbling windows miss a jump split across a boundary, switch to sliding windows if back-testing shows misses.
func (d *Detector) Add(t market.Trade) []market.Move {
	if wm := t.Time.Add(-d.cfg.Grace); wm.After(d.watermark) {
		d.watermark = wm
	}
	ws := t.Time.Truncate(d.cfg.Window)
	s := d.tickers[t.Ticker]
	if s == nil {
		s = &state{last: t.Price}
		d.tickers[t.Ticker] = s
	}
	var out []market.Move
	switch {
	case s.cur != nil && ws.Before(s.cur.start):
		d.late++
		return nil
	case s.cur != nil && ws.After(s.cur.start):
		if m, ok := d.close(t.Ticker, s); ok {
			out = append(out, m)
		}
	}
	if s.cur == nil {
		if len(s.hist) > 0 && !ws.After(s.hist[len(s.hist)-1].start) {
			d.late++ // its window was already closed by the watermark
			return out
		}
		s.cur = &bucket{start: ws, from: s.last, ids: map[string]struct{}{}}
	}
	if _, dup := s.cur.ids[t.ID]; dup {
		return out // polled pages overlap at the cursor boundary
	}
	s.cur.ids[t.ID] = struct{}{}
	s.cur.contracts += t.Contracts
	s.cur.trades++
	s.cur.to = t.Price
	s.last = t.Price
	if t.Time.After(s.lastSeen) {
		s.lastSeen = t.Time
	}
	return out
}

// Flush closes every window the watermark has passed and evicts idle tickers.
// Call it after each batch so quiet tickers still get evaluated.
func (d *Detector) Flush() []market.Move {
	var out []market.Move
	for ticker, s := range d.tickers {
		if s.cur != nil && !s.cur.start.Add(d.cfg.Window).After(d.watermark) {
			if m, ok := d.close(ticker, s); ok {
				out = append(out, m)
			}
		}
		if s.cur == nil && d.watermark.Sub(s.lastSeen) > d.cfg.IdleEvict {
			delete(d.tickers, ticker)
		}
	}
	return out
}

// close ends the open window and applies the three thresholds.
func (d *Detector) close(ticker string, s *state) (market.Move, bool) {
	b := *s.cur
	s.cur = nil
	b.ids = nil
	cutoff := b.start.Add(-d.cfg.Baseline)
	for len(s.hist) > 0 && s.hist[0].start.Before(cutoff) {
		s.hist = s.hist[1:]
	}
	var sum float64
	for _, h := range s.hist {
		sum += h.contracts
	}
	// Windows with no trades count as zero: the mean is over the whole span.
	base := sum / float64(d.cfg.Baseline/d.cfg.Window)
	s.hist = append(s.hist, b)

	if math.Abs(b.to-b.from) < d.cfg.MinDelta-1e-9 || b.contracts < d.cfg.MinContracts {
		return market.Move{}, false
	}
	// With no history every burst passes: a new market's first jump is worth a look.
	if base > 0 && b.contracts < d.cfg.VolumeMult*base {
		return market.Move{}, false
	}
	return market.Move{
		ID: market.MoveID(ticker, b.start), Ticker: ticker,
		WindowStart: b.start.UTC(), WindowEnd: b.start.Add(d.cfg.Window).UTC(),
		PriceFrom: b.from, PriceTo: b.to, Contracts: b.contracts, Baseline: base, Trades: b.trades,
	}, true
}
