// Tests the move-to-finding mapping: key, version, skip yields no output, bad input is permanent, what is counted.
// Fails if the glue changes the contract with the sink.
// Uses a fake pipeline dependency set.

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

type fakeRunner struct {
	version int64
	skip    bool
	err     error
	called  bool
}

func (f *fakeRunner) Run(_ context.Context, mv market.Move, version int64) (market.Finding, bool, error) {
	f.called, f.version = true, version
	return market.Finding{ID: mv.ID, Ticker: mv.Ticker, Move: mv, Label: market.Explained, Status: market.Published, Version: version, ModelCalls: 2}, f.skip, f.err
}

// counts is the metrics fake.
type counts struct{ skipped, findings, calls, handled int }

func (c *counts) Skipped()                       { c.skipped++ }
func (c *counts) Finding(_, _ string, calls int) { c.findings++; c.calls += calls }
func (c *counts) Handled(time.Duration)          { c.handled++ }

func handler(r Runner) (*Handler, *counts) {
	c := &counts{}
	return New(r, c, slog.New(slog.NewTextHandler(io.Discard, nil))), c
}

func moveBytes(t *testing.T) []byte {
	t.Helper()
	ws := time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	mv := market.Move{Ticker: "KXHIGHNY-26DEC08-T52", WindowStart: ws, WindowEnd: ws.Add(5 * time.Minute), PriceFrom: 0.12, PriceTo: 0.61, Contracts: 4210}
	mv.ID = market.MoveID(mv.Ticker, ws)
	b, _ := json.Marshal(mv)
	return b
}

func TestFindingIsKeyedByIDAndVersioned(t *testing.T) {
	r := &fakeRunner{}
	h, c := handler(r)
	key, out, err := h.Handle(context.Background(), moveBytes(t), 77)
	if err != nil {
		t.Fatal(err)
	}
	var f market.Finding
	if err := json.Unmarshal(out, &f); err != nil {
		t.Fatal(err)
	}
	if string(key) != "KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z" || r.version != 77 || f.Version != 77 {
		t.Fatalf("key=%s version=%d", key, f.Version)
	}
	if *c != (counts{findings: 1, calls: 2, handled: 1}) {
		t.Fatalf("metrics: %+v", *c)
	}
}

func TestSkipAndErrors(t *testing.T) {
	h, c := handler(&fakeRunner{skip: true})
	if key, out, err := h.Handle(context.Background(), moveBytes(t), 1); err != nil || key != nil || out != nil || c.skipped != 1 {
		t.Fatalf("skip: %s %s %v %+v", key, out, err, *c)
	}
	down := errors.New("model down")
	h, _ = handler(&fakeRunner{err: down})
	if _, _, err := h.Handle(context.Background(), moveBytes(t), 1); !errors.Is(err, down) || retry.IsPermanent(err) {
		t.Fatalf("pipeline error must pass through as retryable: %v", err)
	}
	for _, bad := range []string{`not json`, `{"ticker":"../x"}`, `{"move_id":"wrong","ticker":"A","window_start":"2026-12-08T19:00:00Z","window_end":"2026-12-08T19:05:00Z"}`} {
		r := &fakeRunner{}
		h, _ := handler(r)
		if _, _, err := h.Handle(context.Background(), []byte(bad), 1); !retry.IsPermanent(err) || r.called {
			t.Errorf("%s: err=%v called=%v", bad, err, r.called)
		}
	}
}
