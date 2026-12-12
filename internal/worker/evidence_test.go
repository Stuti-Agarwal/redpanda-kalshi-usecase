// Tests that a failed evidence fetch is logged with its error and passed on unchanged.

package worker

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type failingEvidence struct{}

func (failingEvidence) HasWeather(market.Market) bool { return false }
func (failingEvidence) Fetch(context.Context, market.Kind, market.Market, string, time.Time, time.Time) ([]market.Item, error) {
	return []market.Item{{Text: "fallback item"}}, errors.New("gdelt: timeout")
}

func TestFailedFetchIsLoggedAndPassedOn(t *testing.T) {
	var buf bytes.Buffer
	ev := LogEvidence(failingEvidence{}, slog.New(slog.NewTextHandler(&buf, nil)))
	items, err := ev.Fetch(context.Background(), market.News, market.Market{Ticker: "KXFED-X"}, "fed", time.Time{}, time.Time{})
	if err == nil || len(items) != 1 {
		t.Fatalf("got %d items, err %v; want the source's item and error unchanged", len(items), err)
	}
	if log := buf.String(); !strings.Contains(log, "level=WARN") || !strings.Contains(log, "gdelt: timeout") || !strings.Contains(log, "KXFED-X") {
		t.Fatalf("log = %q; want a warning with the ticker and the error", log)
	}
}

func TestCancelledFetchIsNotLogged(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // shutdown, not a source failure
	LogEvidence(failingEvidence{}, slog.New(slog.NewTextHandler(&buf, nil))).Fetch(ctx, market.News, market.Market{}, "fed", time.Time{}, time.Time{})
	if buf.Len() != 0 {
		t.Fatalf("log = %q; want nothing for a cancelled fetch", buf.String())
	}
}
