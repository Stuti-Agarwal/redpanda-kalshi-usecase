// Circuit breaker: opens after N consecutive transient failures, half-opens after a cooldown.
// The worker pauses consumption while it is open so the backlog stays in Redpanda.
// Mutex and a clock function, nothing else.

package llm

import (
	"sync"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

type Breaker struct {
	mu        sync.Mutex
	threshold int
	cooldown  time.Duration
	now       func() time.Time
	failures  int
	openedAt  time.Time
}

func NewBreaker(failures int, cooldown time.Duration) *Breaker {
	return &Breaker{threshold: failures, cooldown: cooldown, now: time.Now}
}

// Record notes the outcome of one call. Permanent errors (a bad request) say
// nothing about the server's health and are ignored.
func (b *Breaker) Record(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case err == nil:
		b.failures = 0
	case retry.IsPermanent(err):
	default:
		if b.failures++; b.failures >= b.threshold {
			b.openedAt = b.now() // also re-opens at once when a half-open probe fails
		}
	}
}

// Open reports whether calls should wait. After the cooldown it returns false
// so that one record probes the server (half-open).
func (b *Breaker) Open() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failures >= b.threshold && b.now().Sub(b.openedAt) < b.cooldown
}
