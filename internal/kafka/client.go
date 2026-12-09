// Builds the franz-go client from config.
// Extra options are passed by the caller (group and topics for the worker, start timestamp for the detector).
// No business rules.

package kafka

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
)

// NewClient connects and pings, so a wrong broker address fails at startup.
// shortcut: plaintext only, add kgo.DialTLS and SASL options from env before leaving localhost.
func NewClient(ctx context.Context, cfg config.Kafka, opts ...kgo.Opt) (*kgo.Client, error) {
	base := []kgo.Opt{
		kgo.SeedBrokers(strings.Split(cfg.Brokers, ",")...),
		kgo.RequiredAcks(kgo.AllISRAcks()), // idempotent producer is on by default
		kgo.ProduceRequestTimeout(10 * time.Second),
		kgo.RecordDeliveryTimeout(30 * time.Second), // a produce that cannot be acked fails instead of hanging
	}
	cl, err := kgo.NewClient(append(base, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("kafka: %w", err)
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := cl.Ping(pctx); err != nil {
		cl.Close()
		return nil, fmt.Errorf("kafka: ping %s: %w", cfg.Brokers, err)
	}
	return cl, nil
}
