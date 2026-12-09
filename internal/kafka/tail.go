// Groupless read loop for the detector: handle a batch, produce the results, wait for the acks, repeat.
// No commits: a restart replays from the configured start time and downstream ids are deterministic.
// Returns on context cancel or a produce failure.

package kafka

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/twmb/franz-go/pkg/kgo"
)

// Tail feeds every polled batch to h and produces what it returns.
// shortcut: reads all partitions in one process, give each instance a static partition set when one core is not enough.
func Tail(ctx context.Context, cl client, log *slog.Logger, h func([]*kgo.Record) []*kgo.Record) error {
	for {
		fetches := cl.PollFetches(ctx)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return nil
		}
		fetches.EachError(func(t string, p int32, err error) {
			log.Error("fetch failed", "topic", t, "partition", p, "err", err)
		})
		if out := h(fetches.Records()); len(out) > 0 {
			if err := cl.ProduceSync(ctx, out...).FirstErr(); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("produce moves: %w", err)
			}
		}
	}
}
