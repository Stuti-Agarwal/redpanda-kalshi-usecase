// Tests the record-to-record mapping: key, version from offset, skip yields no output, bad input is permanent.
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

	"github.com/prometheus/client_golang/prometheus"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/ops"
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

func handler(r Runner) *Handler {
	return New(r, "kalshi.findings", ops.NewMetrics(prometheus.NewRegistry()), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func moveRecord(t *testing.T) *kgo.Record {
	t.Helper()
	ws := time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	mv := market.Move{Ticker: "KXHIGHNY-26DEC08-T52", WindowStart: ws, WindowEnd: ws.Add(5 * time.Minute), PriceFrom: 0.12, PriceTo: 0.61, Contracts: 4210}
	mv.ID = market.MoveID(mv.Ticker, ws)
	b, _ := json.Marshal(mv)
	return &kgo.Record{Topic: "kalshi.moves", Offset: 77, Key: []byte(mv.Ticker), Value: b}
}

func TestFindingIsKeyedByIDAndVersionedByOffset(t *testing.T) {
	r := &fakeRunner{}
	out, err := handler(r).Handle(context.Background(), moveRecord(t))
	if err != nil || len(out) != 1 {
		t.Fatalf("%v %v", out, err)
	}
	var f market.Finding
	if err := json.Unmarshal(out[0].Value, &f); err != nil {
		t.Fatal(err)
	}
	if out[0].Topic != "kalshi.findings" || string(out[0].Key) != "KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z" || r.version != 77 || f.Version != 77 {
		t.Fatalf("topic=%s key=%s version=%d", out[0].Topic, out[0].Key, f.Version)
	}
}

func TestSkipAndErrors(t *testing.T) {
	if out, err := handler(&fakeRunner{skip: true}).Handle(context.Background(), moveRecord(t)); err != nil || out != nil {
		t.Fatalf("skip: %v %v", out, err)
	}
	down := errors.New("model down")
	if _, err := handler(&fakeRunner{err: down}).Handle(context.Background(), moveRecord(t)); !errors.Is(err, down) || retry.IsPermanent(err) {
		t.Fatalf("pipeline error must pass through as retryable: %v", err)
	}
	for _, bad := range []string{`not json`, `{"ticker":"../x"}`, `{"move_id":"wrong","ticker":"A","window_start":"2026-12-08T19:00:00Z","window_end":"2026-12-08T19:05:00Z"}`} {
		r := &fakeRunner{}
		if _, err := handler(r).Handle(context.Background(), &kgo.Record{Value: []byte(bad)}); !retry.IsPermanent(err) || r.called {
			t.Errorf("%s: err=%v called=%v", bad, err, r.called)
		}
	}
}
