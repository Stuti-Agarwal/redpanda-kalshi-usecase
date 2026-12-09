// Synthetic trade sequences: jump with volume, jump without volume, slow drift, duplicates, replay, quiet ticker, eviction.
// Fails if thresholds, windowing or dedupe break.
// The riskiest deterministic logic in the system.

package detect

import (
	"fmt"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

var (
	cfg = Config{Window: 5 * time.Minute, Grace: 30 * time.Second, MinDelta: 0.15, MinContracts: 200,
		VolumeMult: 4, Baseline: time.Hour, IdleEvict: 2 * time.Hour}
	t0 = time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
)

// feed adds n trades spread over one window starting at start and returns all moves emitted.
func feed(d *Detector, ticker string, start time.Time, n int, price, contracts float64) []market.Move {
	var out []market.Move
	for i := range n {
		at := start.Add(time.Duration(i) * cfg.Window / time.Duration(n))
		out = append(out, d.Add(market.Trade{ID: fmt.Sprintf("%s-%d-%d", ticker, start.Unix(), i), Ticker: ticker, Price: price, Contracts: contracts, Time: at})...)
	}
	return append(out, d.Flush()...)
}

// quietHour gives a ticker twelve calm windows at one price: 50 contracts per window.
func quietHour(d *Detector, ticker string, price float64) []market.Move {
	var out []market.Move
	for w := range 12 {
		out = append(out, feed(d, ticker, t0.Add(time.Duration(w)*cfg.Window), 5, price, 10)...)
	}
	return out
}

func TestJumpWithVolumeEmitsExactlyOneMove(t *testing.T) {
	d := New(cfg)
	if got := quietHour(d, "A", 0.12); len(got) != 0 {
		t.Fatalf("calm hour emitted %v", got)
	}
	jump := t0.Add(time.Hour)
	moves := feed(d, "A", jump, 10, 0.61, 50)                                 // 500 contracts, 10x the baseline, +0.49
	moves = append(moves, feed(d, "A", jump.Add(cfg.Window), 5, 0.61, 10)...) // next window closes the jump
	if len(moves) != 1 {
		t.Fatalf("want exactly one move, got %d: %+v", len(moves), moves)
	}
	m := moves[0]
	if m.ID != "A:2026-12-08T19:00:00Z" || m.PriceFrom != 0.12 || m.PriceTo != 0.61 || m.Contracts != 500 || m.Baseline != 50 || m.Trades != 10 {
		t.Fatalf("move %+v", m)
	}
	if !m.WindowEnd.Equal(jump.Add(cfg.Window)) || m.Validate() != nil {
		t.Fatalf("window or validity: %+v %v", m, m.Validate())
	}
}

func TestNoMove(t *testing.T) {
	jump := t0.Add(time.Hour)
	cases := map[string]func(d *Detector) []market.Move{
		"jump without enough contracts":    func(d *Detector) []market.Move { return feed(d, "A", jump, 10, 0.61, 19) }, // 190 < 200
		"price change under the threshold": func(d *Detector) []market.Move { return feed(d, "A", jump, 10, 0.26, 50) }, // +0.14
		"slow drift": func(d *Detector) []market.Move {
			var out []market.Move
			for w := range 6 { // +0.05 per window with heavy volume: big total change, no single sharp window
				out = append(out, feed(d, "A", jump.Add(time.Duration(w)*cfg.Window), 10, 0.17+0.05*float64(w), 50)...)
			}
			return out
		},
	}
	for name, run := range cases {
		d := New(cfg)
		quietHour(d, "A", 0.12)
		got := run(d)
		got = append(got, feed(d, "A", jump.Add(time.Hour), 1, 0.5, 1)...) // force every earlier window closed
		if len(got) != 0 {
			t.Errorf("%s: emitted %+v", name, got)
		}
	}
}

func TestVolumeMustBeatBaseline(t *testing.T) {
	d := New(cfg)
	for w := range 12 { // a busy hour: 300 contracts per window
		feed(d, "A", t0.Add(time.Duration(w)*cfg.Window), 10, 0.12, 30)
	}
	got := feed(d, "A", t0.Add(time.Hour), 10, 0.61, 50) // 500 contracts is not 4x 300
	got = append(got, feed(d, "A", t0.Add(2*time.Hour), 1, 0.61, 1)...)
	if len(got) != 0 {
		t.Fatalf("a jump on ordinary volume emitted %+v", got)
	}
}

func TestDuplicateTradesCountOnce(t *testing.T) {
	d := New(cfg)
	quietHour(d, "A", 0.12)
	jump := t0.Add(time.Hour)
	// 190 contracts fed twice with the same ids (overlapping poll pages): still 190, still no move.
	feed(d, "A", jump, 10, 0.61, 19)
	feed(d, "A", jump, 10, 0.61, 19)
	if got := feed(d, "A", jump.Add(cfg.Window), 1, 0.61, 1); len(got) != 0 {
		t.Fatalf("duplicates were counted twice: %+v", got)
	}
}

func TestReplayGivesTheSameMoveID(t *testing.T) {
	run := func() []market.Move {
		d := New(cfg)
		quietHour(d, "A", 0.12)
		out := feed(d, "A", t0.Add(time.Hour), 10, 0.61, 50)
		return append(out, feed(d, "A", t0.Add(time.Hour+cfg.Window), 1, 0.61, 1)...)
	}
	a, b := run(), run()
	if len(a) != 1 || len(b) != 1 || a[0].ID != b[0].ID || a[0].InputHash() != b[0].InputHash() {
		t.Fatalf("replay differs: %+v vs %+v", a, b)
	}
}

func TestQuietTickerIsClosedByTheWatermark(t *testing.T) {
	d := New(cfg)
	quietHour(d, "A", 0.12)
	jump := t0.Add(time.Hour)
	if got := feed(d, "A", jump, 10, 0.61, 50); len(got) != 0 {
		t.Fatalf("emitted before the window ended: %+v", got)
	}
	// A never trades again. A trade on another ticker moves the watermark past A's window.
	got := d.Add(market.Trade{ID: "b1", Ticker: "B", Price: 0.5, Contracts: 1, Time: jump.Add(cfg.Window + cfg.Grace)})
	got = append(got, d.Flush()...)
	if len(got) != 1 || got[0].Ticker != "A" {
		t.Fatalf("want A's move from the watermark, got %+v", got)
	}
	// A trade for the closed window is late: counted, not applied.
	if late := d.Add(market.Trade{ID: "late", Ticker: "A", Price: 0.9, Contracts: 999, Time: jump.Add(time.Minute)}); len(late) != 0 || d.Late() != 1 {
		t.Fatalf("late trade: moves=%v late=%d", late, d.Late())
	}
}

func TestFirstBurstOnANewMarketPasses(t *testing.T) {
	d := New(cfg)
	d.Add(market.Trade{ID: "0", Ticker: "N", Price: 0.20, Contracts: 1, Time: t0})
	got := feed(d, "N", t0.Add(cfg.Window), 10, 0.65, 50) // no history at all
	got = append(got, feed(d, "N", t0.Add(2*cfg.Window), 1, 0.65, 1)...)
	if len(got) != 1 || got[0].PriceFrom != 0.20 {
		t.Fatalf("got %+v", got)
	}
}

func TestIdleTickersAreEvicted(t *testing.T) {
	d := New(cfg)
	feed(d, "A", t0, 3, 0.5, 1)
	feed(d, "B", t0.Add(cfg.IdleEvict+2*cfg.Window), 3, 0.5, 1)
	d.Flush()
	if d.Tickers() != 1 {
		t.Fatalf("want only B left, have %d tickers", d.Tickers())
	}
}
