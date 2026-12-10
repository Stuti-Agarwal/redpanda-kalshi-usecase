// Fake-client tests: DLQ after the retry cap with metadata, commit only after the produce ack, nothing handled while paused.
// Fails if delivery order regresses.
// No broker.

package kafka

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

// fakeClient hands out its records once, then blocks until the test is done.
// It logs every produce and commit in order.
type fakeClient struct {
	mu         sync.Mutex
	recs       []*kgo.Record
	log        []string
	produced   []*kgo.Record
	produceErr error
	commitErr  error
	fetchErr   error // when set, every poll returns this error and no records
	polls      int
	done       func()
	want       int // stop after this many log entries
}

func (f *fakeClient) note(s string) {
	f.log = append(f.log, s)
	if len(f.log) >= f.want {
		f.done()
	}
}

func (f *fakeClient) PollFetches(ctx context.Context) kgo.Fetches {
	f.mu.Lock()
	f.polls++
	if f.fetchErr != nil {
		f.mu.Unlock()
		return kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "kalshi.moves", Partitions: []kgo.FetchPartition{{Partition: 0, Err: f.fetchErr}}}}}}
	}
	recs := f.recs
	f.recs = nil
	f.mu.Unlock()
	if recs == nil {
		<-ctx.Done()
		return nil
	}
	return kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "kalshi.moves", Partitions: []kgo.FetchPartition{{Partition: 0, Records: recs}}}}}}
}

func (f *fakeClient) ProduceSync(_ context.Context, rs ...*kgo.Record) kgo.ProduceResults {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.produced = append(f.produced, rs...)
	for _, r := range rs {
		f.note("produce " + r.Topic)
	}
	return kgo.ProduceResults{{Err: f.produceErr}}
}

func (f *fakeClient) CommitRecords(_ context.Context, rs ...*kgo.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("commit " + string(rs[0].Key))
	return f.commitErr
}

func rec(key string, offset int64) *kgo.Record {
	return &kgo.Record{Topic: "kalshi.moves", Partition: 0, Offset: offset, Key: []byte(key), Value: []byte("v-" + key)}
}

func runConsumer(t *testing.T, f *fakeClient, h Handler, paused func() bool) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f.done = cancel
	if paused == nil {
		paused = func() bool { return false }
	}
	c := NewConsumer(f, h, "kalshi.dlq", retry.Policy{Attempts: 3, Base: time.Microsecond, Max: time.Microsecond}, paused, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.pauseGap = time.Millisecond
	return c.Run(ctx)
}

func header(r *kgo.Record, key string) string {
	for _, h := range r.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func TestProduceIsAckedBeforeCommitAndOrderIsKept(t *testing.T) {
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1), rec("b", 2)}, want: 4}
	err := runConsumer(t, f, func(_ context.Context, r *kgo.Record) ([]*kgo.Record, error) {
		return []*kgo.Record{{Topic: "kalshi.findings", Key: r.Key}}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"produce kalshi.findings", "commit a", "produce kalshi.findings", "commit b"}
	if len(f.log) != 4 || f.log[0] != want[0] || f.log[1] != want[1] || f.log[2] != want[2] || f.log[3] != want[3] {
		t.Fatalf("order: %v", f.log)
	}
}

func TestFailedProduceNeverCommits(t *testing.T) {
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1), rec("b", 2)}, produceErr: errors.New("broker gone"), want: 99}
	err := runConsumer(t, f, func(_ context.Context, r *kgo.Record) ([]*kgo.Record, error) {
		return []*kgo.Record{{Topic: "kalshi.findings", Key: r.Key}}, nil
	}, nil)
	if err == nil {
		t.Fatal("a failed produce must stop the consumer so the record is delivered again")
	}
	for _, l := range f.log {
		if l == "commit a" || l == "commit b" {
			t.Fatalf("committed without an ack: %v", f.log)
		}
	}
}

func TestHandlerErrorGoesToDLQAfterRetries(t *testing.T) {
	calls := 0
	f := &fakeClient{recs: []*kgo.Record{rec("a", 7)}, want: 2}
	err := runConsumer(t, f, func(context.Context, *kgo.Record) ([]*kgo.Record, error) {
		calls++
		return nil, errors.New("kalshi 503")
	}, nil)
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if len(f.produced) != 1 || len(f.log) != 2 || f.log[0] != "produce kalshi.dlq" || f.log[1] != "commit a" {
		t.Fatalf("%v", f.log)
	}
	d := f.produced[0]
	if string(d.Value) != "v-a" || string(d.Key) != "a" || header(d, "error") != "kalshi 503" || header(d, "attempts") != "3" ||
		header(d, "source_topic") != "kalshi.moves" || header(d, "source_partition") != "0" || header(d, "source_offset") != "7" {
		t.Fatalf("dlq record: %+v", d)
	}
}

func TestPermanentErrorSkipsRetries(t *testing.T) {
	calls := 0
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1)}, want: 2}
	runConsumer(t, f, func(context.Context, *kgo.Record) ([]*kgo.Record, error) {
		calls++
		return nil, retry.Permanent(errors.New("bad move"))
	}, nil)
	if calls != 1 || len(f.produced) != 1 || header(f.produced[0], "attempts") != "1" {
		t.Fatalf("calls=%d produced=%d", calls, len(f.produced))
	}
}

func TestSkipCommitsWithoutProducing(t *testing.T) {
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1)}, want: 1}
	runConsumer(t, f, func(context.Context, *kgo.Record) ([]*kgo.Record, error) { return nil, nil }, nil)
	if len(f.log) != 1 || f.log[0] != "commit a" {
		t.Fatalf("%v", f.log)
	}
}

func TestOpenBreakerHoldsTheRecordInsteadOfDeadLettering(t *testing.T) {
	// The model is down for the first three handler calls. The breaker is open while it is down.
	var mu sync.Mutex
	calls, open := 0, false
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1)}, want: 2}
	err := runConsumer(t, f, func(_ context.Context, r *kgo.Record) ([]*kgo.Record, error) {
		mu.Lock()
		defer mu.Unlock()
		if calls++; calls <= 3 {
			open = true
			return nil, errors.New("model down")
		}
		return []*kgo.Record{{Topic: "kalshi.findings", Key: r.Key}}, nil
	}, func() bool {
		mu.Lock()
		defer mu.Unlock()
		was := open
		open = false // "cooldown" passes after one look
		return was
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.produced) != 1 || f.produced[0].Topic != "kalshi.findings" || f.log[1] != "commit a" {
		t.Fatalf("the record was dead-lettered or lost during a model outage: %v", f.log)
	}
}

func TestNothingIsPolledWhilePaused(t *testing.T) {
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1)}, want: 99}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	c := NewConsumer(f, func(context.Context, *kgo.Record) ([]*kgo.Record, error) {
		t.Error("handled a record while paused")
		return nil, nil
	}, "kalshi.dlq", retry.Policy{Attempts: 1}, func() bool { return true }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.pauseGap = time.Millisecond
	if err := c.Run(ctx); err != nil || len(f.log) != 0 || f.recs == nil {
		t.Fatalf("err=%v log=%v polled=%v", err, f.log, f.recs == nil)
	}
}

func TestFailedCommitIsNotFatal(t *testing.T) {
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1), rec("b", 2)}, commitErr: errors.New("rebalance in progress"), want: 4}
	err := runConsumer(t, f, func(_ context.Context, r *kgo.Record) ([]*kgo.Record, error) {
		return []*kgo.Record{{Topic: "kalshi.findings", Key: r.Key}}, nil
	}, nil)
	if err != nil || len(f.log) != 4 {
		t.Fatalf("err=%v log=%v", err, f.log)
	}
}

func TestTailProducesWhatTheHandlerReturns(t *testing.T) {
	f := &fakeClient{recs: []*kgo.Record{rec("a", 1), rec("b", 2)}, want: 1}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f.done = cancel
	got := 0
	err := Tail(ctx, f, slog.New(slog.NewTextHandler(io.Discard, nil)), func(rs []*kgo.Record) []*kgo.Record {
		got += len(rs)
		if len(rs) == 0 {
			return nil
		}
		return []*kgo.Record{{Topic: "kalshi.moves"}}
	})
	if err != nil || got != 2 || len(f.produced) != 1 {
		t.Fatalf("err=%v got=%d produced=%d", err, got, len(f.produced))
	}
	f = &fakeClient{recs: []*kgo.Record{rec("a", 1)}, produceErr: errors.New("gone"), want: 99, done: func() {}}
	if err := Tail(context.Background(), f, slog.New(slog.NewTextHandler(io.Discard, nil)), func(rs []*kgo.Record) []*kgo.Record {
		return []*kgo.Record{{Topic: "kalshi.moves"}}
	}); err == nil {
		t.Fatal("a failed produce must stop the detector")
	}
}

func TestPersistentFetchErrorDoesNotSpin(t *testing.T) {
	old := fetchErrGap
	fetchErrGap = 20 * time.Millisecond
	defer func() { fetchErrGap = old }()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	never := func(context.Context, *kgo.Record) ([]*kgo.Record, error) { return nil, nil }
	for name, run := range map[string]func(context.Context, *fakeClient) error{
		"consumer": func(ctx context.Context, f *fakeClient) error {
			return NewConsumer(f, never, "kalshi.dlq", retry.Policy{Attempts: 1}, func() bool { return false }, quiet).Run(ctx)
		},
		"tail": func(ctx context.Context, f *fakeClient) error {
			return Tail(ctx, f, quiet, func([]*kgo.Record) []*kgo.Record { return nil })
		},
	} {
		f := &fakeClient{fetchErr: errors.New("broker not available")}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		err := run(ctx, f)
		cancel()
		// 100 ms with a 20 ms wait is at most six polls; without the wait it is tens of thousands.
		if err != nil || f.polls < 2 || f.polls > 6 {
			t.Errorf("%s: err=%v, %d polls in 100 ms", name, err, f.polls)
		}
	}
}
