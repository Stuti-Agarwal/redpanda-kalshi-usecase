// The consumer wired with the worker's pause rule: a database outage holds the move instead of dead-lettering it.
// Fails if the pause rule looks only at the model breaker.
// No broker, no database.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/kafka"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

// oneMove hands out one record, then blocks; it records what was produced.
type oneMove struct {
	mu       sync.Mutex
	given    bool
	produced []string
	done     func()
}

func (f *oneMove) PollFetches(ctx context.Context) kgo.Fetches {
	f.mu.Lock()
	given := f.given
	f.given = true
	f.mu.Unlock()
	if given {
		<-ctx.Done()
		return nil
	}
	rec := &kgo.Record{Topic: "kalshi.moves", Key: []byte("a"), Value: []byte("{}")}
	return kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "kalshi.moves", Partitions: []kgo.FetchPartition{{Records: []*kgo.Record{rec}}}}}}}
}

func (f *oneMove) ProduceSync(_ context.Context, rs ...*kgo.Record) kgo.ProduceResults {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range rs {
		f.produced = append(f.produced, r.Topic)
	}
	return kgo.ProduceResults{{}}
}

func (f *oneMove) CommitRecords(context.Context, ...*kgo.Record) error { f.done(); return nil }

func TestDatabaseOutageHoldsTheMove(t *testing.T) {
	// The database is up when the move is polled, goes down as the handler starts,
	// and comes back after the consumer has looked once and seen it down.
	var mu sync.Mutex
	down, handled := false, 0
	ping := func(context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		if down {
			down = false
			return errors.New("connection refused")
		}
		return nil
	}
	handle := func(_ context.Context, r *kgo.Record) ([]*kgo.Record, error) {
		mu.Lock()
		defer mu.Unlock()
		if handled++; handled <= 3 { // every attempt the retry policy allows
			down = true
			return nil, errors.New("seen-check: store: seen: connection refused")
		}
		return []*kgo.Record{{Topic: "kalshi.findings", Key: r.Key}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f := &oneMove{done: cancel}
	breakerClosed := func() bool { return false } // the model is fine throughout
	cons := kafka.NewConsumer(f, handle, "kalshi.dlq", retry.Policy{Attempts: 3, Base: time.Microsecond, Max: time.Microsecond},
		paused(breakerClosed, breakerClosed, ping, func(float64) {}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := cons.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.produced) != 1 || f.produced[0] != "kalshi.findings" {
		t.Fatalf("a healthy move was dead-lettered or lost during a database outage: produced %v after %d handler calls", f.produced, handled)
	}
}

func TestOpenBreakerPausesWithoutTouchingTheDatabase(t *testing.T) {
	pinged, gauge := false, -1.0
	p := paused(func() bool { return true }, func() bool { return false }, func(context.Context) error { pinged = true; return nil }, func(v float64) { gauge = v })
	if !p() || pinged || gauge != 1 {
		t.Fatalf("paused=%v pinged=%v gauge=%v", p(), pinged, gauge)
	}
}

func TestMarketLookupOutageHoldsTheMove(t *testing.T) {
	// Kalshi answers 503 for the three attempts, then recovers; the model and the database are fine.
	var mu sync.Mutex
	down, handled := false, 0
	marketDown := func() bool {
		mu.Lock()
		defer mu.Unlock()
		was := down
		down = false // the cooldown passes after one look
		return was
	}
	handle := func(_ context.Context, r *kgo.Record) ([]*kgo.Record, error) {
		mu.Lock()
		defer mu.Unlock()
		if handled++; handled <= 3 {
			down = true
			return nil, errors.New("evidence: market X: status 503")
		}
		return []*kgo.Record{{Topic: "kalshi.findings", Key: r.Key}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f := &oneMove{done: cancel}
	no := func() bool { return false }
	cons := kafka.NewConsumer(f, handle, "kalshi.dlq", retry.Policy{Attempts: 3, Base: time.Microsecond, Max: time.Microsecond},
		paused(no, marketDown, func(context.Context) error { return nil }, func(float64) {}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := cons.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.produced) != 1 || f.produced[0] != "kalshi.findings" {
		t.Fatalf("a healthy move was dead-lettered during a Kalshi outage: produced %v", f.produced)
	}
}

// Fails if the evidence client keeps the default transport's own 10 s TLS handshake limit.
func TestFetchClientLetsTheTimeoutGovernTheHandshake(t *testing.T) {
	c := fetchClient(25 * time.Second)
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T, want *http.Transport", c.Transport)
	}
	if tr.TLSHandshakeTimeout != 0 || c.Timeout != 25*time.Second {
		t.Fatalf("handshake limit %v, client timeout %v", tr.TLSHandshakeTimeout, c.Timeout)
	}
	if tr.Proxy == nil {
		t.Fatal("clone lost the default transport's proxy setting")
	}
}
