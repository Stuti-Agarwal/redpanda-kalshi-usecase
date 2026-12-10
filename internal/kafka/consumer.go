// At-least-once group consumer: one goroutine per partition, handler under the retry policy, outputs produced and acked before the offset is committed.
// A record that still fails goes to the DLQ topic; while paused nothing is polled.
// On shutdown the in-flight record is abandoned uncommitted and delivered again after restart.

package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

// Handler turns one record into the records to produce. An error marked
// retry.Permanent skips the retries and goes straight to the DLQ.
type Handler func(ctx context.Context, rec *kgo.Record) ([]*kgo.Record, error)

// client is the part of *kgo.Client the loops use; tests supply a fake.
type client interface {
	PollFetches(ctx context.Context) kgo.Fetches
	ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults
	CommitRecords(ctx context.Context, rs ...*kgo.Record) error
}

type Consumer struct {
	cl       client
	handle   Handler
	dlqTopic string
	policy   retry.Policy
	paused   func() bool // true while something every record needs (the model, the database) is down
	log      *slog.Logger
	OnResult func(result string) // optional metric hook: ok | dlq
	pauseGap time.Duration
}

func NewConsumer(cl client, h Handler, dlqTopic string, p retry.Policy, paused func() bool, log *slog.Logger) *Consumer {
	return &Consumer{cl: cl, handle: h, dlqTopic: dlqTopic, policy: p, paused: paused, log: log,
		OnResult: func(string) {}, pauseGap: time.Second}
}

// Run polls until ctx ends. It returns nil on a clean stop and an error when a
// produce fails for good: the process should exit and be restarted, and the
// uncommitted records are delivered again.
func (c *Consumer) Run(ctx context.Context) error {
	for {
		if !c.waitUnpaused(ctx) {
			return nil
		}
		fetches := c.cl.PollFetches(ctx)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return nil
		}
		if !afterFetchErrors(ctx, fetches, c.log) {
			return nil
		}
		var (
			wg   sync.WaitGroup
			mu   sync.Mutex
			errs []error
		)
		// Partitions run in parallel; records of one partition stay in order.
		fetches.EachPartition(func(p kgo.FetchTopicPartition) {
			wg.Go(func() {
				for _, rec := range p.Records {
					if err := c.process(ctx, rec); err != nil {
						mu.Lock()
						errs = append(errs, err)
						mu.Unlock()
						return
					}
				}
			})
		})
		wg.Wait()
		if ctx.Err() != nil {
			return nil
		}
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
}

// fetchErrGap is the wait after a poll that returned errors. Without it a broker that keeps
// answering with an error is polled, and logged, in a tight loop.
var fetchErrGap = time.Second

// afterFetchErrors logs the poll's errors and, if there were any, waits. False means ctx ended.
func afterFetchErrors(ctx context.Context, fetches kgo.Fetches, log *slog.Logger) bool {
	failed := false
	fetches.EachError(func(t string, p int32, err error) {
		failed = true
		log.Error("fetch failed", "topic", t, "partition", p, "err", err)
	})
	if !failed {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(fetchErrGap):
		return true
	}
}

// waitUnpaused blocks while a dependency is down. False means ctx ended.
func (c *Consumer) waitUnpaused(ctx context.Context) bool {
	waited := false
	for c.paused() {
		if !waited { // once per outage, not once per look
			waited = true
			c.log.Warn("a dependency is unavailable, not taking records until it answers")
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(c.pauseGap):
		}
	}
	if waited {
		c.log.Info("dependency is back, taking records again")
	}
	return ctx.Err() == nil
}

// process handles one record: handler with retries, then produce, wait for the ack, then commit.
func (c *Consumer) process(ctx context.Context, rec *kgo.Record) error {
	for {
		if !c.waitUnpaused(ctx) {
			return nil // shutting down: leave the record uncommitted
		}
		var out []*kgo.Record
		attempts, err := retry.Do(ctx, c.policy, func(ctx context.Context) (herr error) {
			out, herr = c.handle(ctx, rec)
			return herr
		})
		result := "ok"
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil && c.paused() && !retry.IsPermanent(err):
			// A dependency went down mid-record: wait and try this record again, do not dead-letter it.
			c.log.Warn("dependency unavailable, holding the record until it answers", "topic", rec.Topic,
				"partition", rec.Partition, "offset", rec.Offset, "err", err)
			continue
		case err != nil:
			c.log.Error("record failed, dead-lettering", "topic", rec.Topic, "partition", rec.Partition,
				"offset", rec.Offset, "attempts", attempts, "err", err)
			out, result = []*kgo.Record{dlqRecord(c.dlqTopic, rec, err, attempts)}, "dlq"
		}
		if len(out) > 0 {
			if err := c.cl.ProduceSync(ctx, out...).FirstErr(); err != nil {
				return fmt.Errorf("produce for %s/%d@%d: %w", rec.Topic, rec.Partition, rec.Offset, err)
			}
		}
		// Only now is the work durable, so only now may the offset move.
		// shortcut: one commit per record, batch commits per poll if moves ever arrive faster than the model answers.
		if err := c.cl.CommitRecords(ctx, rec); err != nil {
			// Not fatal: the finding is already durable. A failed commit (for example during a
			// rebalance) only means this record is delivered again, and the result is idempotent.
			c.log.Warn("commit failed, record will be redelivered", "topic", rec.Topic,
				"partition", rec.Partition, "offset", rec.Offset, "err", err)
		}
		c.OnResult(result)
		return nil
	}
}
