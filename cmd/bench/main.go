// Model benchmark: runs seed/bench_cases.json through the real route and extract prompts for each model named on the command line.
// Prints valid-JSON rate, validation pass rate and seconds per call per model.
// Evidence for choosing LLM_MODEL; it does not choose.

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/llm"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

type benchCase struct {
	Name   string        `json:"name"`
	Move   market.Move   `json:"move"`
	Market market.Market `json:"market"`
	Items  []market.Item `json:"items"`
}

// fixed serves one case's market and evidence, so only the model varies between runs.
type fixed struct{ c benchCase }

func (f fixed) Market(context.Context, string) (market.Market, error) { return f.c.Market, nil }
func (f fixed) HasWeather(market.Market) bool                         { return true }
func (f fixed) Fetch(context.Context, market.Kind, market.Market, string, time.Time, time.Time) ([]market.Item, error) {
	return f.c.Items, nil
}
func (f fixed) Seen(context.Context, string, string, string) (bool, error) { return false, nil }

// timed counts calls, time and how many replies held a JSON object at all.
type timed struct {
	inner     explain.LLM
	calls     int
	validJSON int
	seconds   float64
}

func (t *timed) Complete(ctx context.Context, system, user string, schema []byte) (string, error) {
	start := time.Now()
	out, err := t.inner.Complete(ctx, system, user, schema)
	t.seconds += time.Since(start).Seconds()
	t.calls++
	if _, perr := explain.ParseJSON[map[string]any](out); err == nil && perr == nil {
		t.validJSON++
	}
	return out, err
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	casesPath := fs.String("cases", "seed/bench_cases.json", "benchmark cases")
	repeats := fs.Int("n", 1, "runs per case")
	timeout := fs.Duration("timeout", 3*time.Minute, "per model call")
	if err := fs.Parse(args); err != nil {
		return err
	}
	models := fs.Args()
	if len(models) == 0 {
		return fmt.Errorf("usage: bench [-n runs] [-cases file] MODEL [MODEL...]   (LLM_BASE_URL and LLM_API_KEY from env)")
	}
	raw, err := os.ReadFile(*casesPath)
	if err != nil {
		return err
	}
	var cases []benchCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		return fmt.Errorf("%s: %w", *casesPath, err)
	}
	base := getenv("LLM_BASE_URL")
	if base == "" {
		base = "http://localhost:11434/v1"
	}
	// The same defaults the worker uses, so the numbers describe the shipped behaviour.
	opts := explain.Options{
		Thresholds: config.Thresholds{Publish: 0.8, Verify: 0.5},
		Weights:    config.Weights{Coverage: 0.4, Model: 0.2, Complete: 0.2, Margin: 0.2},
		NearClose:  10 * time.Minute,
	}

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "model\tcalls\tvalid JSON\tcases passed\tfirst-try passes\tsec/call\tlabels")
	for _, name := range models {
		cfg := config.LLM{BaseURL: base, Model: name, APIKey: getenv("LLM_API_KEY"), ReasoningEffort: getenv("LLM_REASONING_EFFORT")}
		cfg.ReasoningEffort = config.Effort(cfg) // the same default the worker applies
		client := llm.New(cfg, &http.Client{Timeout: *timeout}, nil)
		t := &timed{inner: client}
		passed, firstTry, total := 0, 0, 0
		var labels []string
		for _, c := range cases {
			for range *repeats {
				total++
				f := fixed{c}
				o := opts
				o.Model = name
				o.Now = func() time.Time { return c.Move.WindowEnd.Add(2 * time.Hour) }
				before := t.calls
				fd, _, err := explain.New(explain.Deps{LLM: t, Verifier: t, Markets: f, Evidence: f, Seen: f}, o).Run(ctx, c.Move, 0)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					// A timeout or a refused call is a result too: record it and go on to the next case.
					fmt.Fprintf(os.Stderr, "bench: %s on %q: %v\n", name, c.Name, err)
					labels = append(labels, "ERROR")
					continue
				}
				labels = append(labels, string(fd.Label))
				if fd.Status != market.ExtractionFailed {
					passed++
				}
				// The minimum for a full run with no repairs: one route, one extract, and the second pass every "explained" gets.
				least := 2
				if fd.Label == market.Explained {
					least = 3
				}
				if fd.Status != market.ExtractionFailed && t.calls-before == least {
					firstTry++
				}
			}
		}
		fmt.Fprintf(tw, "%s\t%d\t%.0f%%\t%d/%d\t%d/%d\t%.1f\t%s\n", name, t.calls,
			100*float64(t.validJSON)/float64(max(t.calls, 1)), passed, total, firstTry, total,
			t.seconds/float64(max(t.calls, 1)), strings.Join(labels, ","))
	}
	return tw.Flush()
}
