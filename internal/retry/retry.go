// Exponential backoff with jitter that stops on context cancel or on an error marked Permanent.
// Used by the consumer around the handler and by nothing that already retries itself.
// Standard library only.

package retry

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

type Policy struct {
	Attempts int           // total tries, at least 1
	Base     time.Duration // first wait
	Max      time.Duration // cap on a single wait
}

type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

// Permanent marks err as not worth retrying.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

func IsPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

// Do calls fn until it succeeds, returns a Permanent error, runs out of attempts or ctx ends.
// It returns the last error and how many attempts were made.
func Do(ctx context.Context, p Policy, fn func(context.Context) error) (int, error) {
	var err error
	wait := p.Base
	for i := 1; ; i++ {
		if err = fn(ctx); err == nil || IsPermanent(err) || i >= p.Attempts {
			return i, err
		}
		d := wait/2 + rand.N(wait/2+1) // jitter: half to full
		select {
		case <-ctx.Done():
			return i, ctx.Err()
		case <-time.After(d):
		}
		if wait *= 2; wait > p.Max {
			wait = p.Max
		}
	}
}
