// Tests attempt counting, that Permanent errors are not retried, and that a cancelled context stops the loop.
// Fails if a permanent error is retried or the cap is ignored.
// No real sleeping.

package retry

import (
	"context"
	"errors"
	"testing"
	"time"
)

var fast = Policy{Attempts: 3, Base: time.Microsecond, Max: time.Microsecond}

func TestDo(t *testing.T) {
	boom := errors.New("boom")
	calls := 0
	n, err := Do(context.Background(), fast, func(context.Context) error { calls++; return boom })
	if calls != 3 || n != 3 || !errors.Is(err, boom) {
		t.Fatalf("cap: calls=%d n=%d err=%v", calls, n, err)
	}
	calls = 0
	_, err = Do(context.Background(), fast, func(context.Context) error {
		if calls++; calls < 2 {
			return boom
		}
		return nil
	})
	if calls != 2 || err != nil {
		t.Fatalf("recover: calls=%d err=%v", calls, err)
	}
	calls = 0
	_, err = Do(context.Background(), fast, func(context.Context) error { calls++; return Permanent(boom) })
	if calls != 1 || !IsPermanent(err) || !errors.Is(err, boom) {
		t.Fatalf("permanent: calls=%d err=%v", calls, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	_, err = Do(ctx, Policy{Attempts: 5, Base: time.Hour, Max: time.Hour}, func(context.Context) error { calls++; return boom })
	if calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: calls=%d err=%v", calls, err)
	}
}
