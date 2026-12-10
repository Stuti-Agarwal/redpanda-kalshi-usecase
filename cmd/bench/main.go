// Model benchmark: runs eval/cases.json through the real pipeline (route, extract, rules, verify) for each model named on the command line.
// Prints valid-JSON rate, validation pass rate and seconds per call per model, then scores the findings against the cases' expected labels.
// Evidence for choosing LLM_MODEL; it does not choose.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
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
	context.AfterFunc(ctx, stop) // once shutdown has begun, a second signal kills the process the default way
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

// benchMaxTokens is the worker's default LLM_MAX_TOKENS, so a reply cut short in production is cut short here too.
const benchMaxTokens = 1500

// benchOptions are the worker's defaults, so the numbers describe the shipped behaviour.
var benchOptions = explain.Options{
	Thresholds: explain.Thresholds{Publish: 0.8, Verify: 0.5},
	Weights:    explain.Weights{Coverage: 0.4, Model: 0.2, Complete: 0.2, Margin: 0.2},
	NearClose:  10 * time.Minute, NearCloseReview: 2000,
}

type caseFile struct {
	Status string      `json:"status"` // starts with "draft" until the owner has reviewed the labels
	Test   []int       `json:"test"`   // 1-based row numbers held out as the test split; every other row is dev
	Cases  []benchCase `json:"cases"`
}

type benchCase struct {
	Name       string        `json:"name"`
	Move       market.Move   `json:"move"`
	Market     market.Market `json:"market"`
	Items      []market.Item `json:"items"`
	FetchError bool          `json:"fetch_error"` // the evidence source failed; items, if any, came from the fallback
	Expect     expect        `json:"expect"`
}

// fixed serves one case's market and evidence, so only the model varies between runs.
type fixed struct{ c benchCase }

func (f fixed) Market(context.Context, string) (market.Market, error) { return f.c.Market, nil }
func (f fixed) HasWeather(market.Market) bool                         { return true }
func (f fixed) Fetch(context.Context, market.Kind, market.Market, string, time.Time, time.Time) ([]market.Item, error) {
	if f.c.FetchError {
		return f.c.Items, errors.New("bench: this case says the evidence source failed")
	}
	return f.c.Items, nil
}
func (f fixed) Seen(context.Context, string, string, string) (bool, error) { return false, nil }

// timed counts calls, time and how many replies held a JSON object at all.
type timed struct {
	inner     explain.LLM
	calls     int
	validJSON int
	seconds   float64
	each      []float64 // seconds of every call
}

func (t *timed) Complete(ctx context.Context, system, user string, schema []byte) (string, error) {
	start := time.Now()
	out, err := t.inner.Complete(ctx, system, user, schema)
	t.seconds += time.Since(start).Seconds()
	t.each = append(t.each, time.Since(start).Seconds())
	t.calls++
	if _, perr := explain.ParseJSON[map[string]any](out); err == nil && perr == nil {
		t.validJSON++
	}
	return out, err
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	casesPath := fs.String("cases", "eval/cases.json", "benchmark cases")
	repeats := fs.Int("n", 1, "runs per case")
	timeout := fs.Duration("timeout", 3*time.Minute, "per model call")
	verify := fs.String("verify", "", "run only the verify question over this file (eval/verify_cases.json) instead of the pipeline")
	route := fs.Bool("route", false, "run only the route step over -cases instead of the pipeline")
	sysOne := fs.Bool("systemone", false, "the models are decision models: ask through Ollama's /v1/systemone instead of chat (with -verify or -route)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	models := fs.Args()
	if len(models) == 0 {
		return fmt.Errorf("usage: bench [-n runs] [-cases file | -verify file | -route] [-systemone] MODEL [MODEL...]   (LLM_BASE_URL and LLM_API_KEY from env)")
	}
	base := getenv("LLM_BASE_URL")
	if base == "" {
		base = "http://localhost:11434/v1"
	}
	client := func(name string) explain.LLM {
		if *sysOne {
			return systemOne{url: strings.TrimRight(base, "/") + "/systemone", model: name, hc: &http.Client{Timeout: *timeout}}
		}
		cfg := config.LLM{BaseURL: base, Model: name, APIKey: getenv("LLM_API_KEY"), ReasoningEffort: getenv("LLM_REASONING_EFFORT"), MaxTokens: benchMaxTokens}
		cfg.ReasoningEffort = config.Effort(cfg) // the same default the worker applies
		return llm.New(cfg, &http.Client{Timeout: *timeout}, nil)
	}
	if *verify != "" {
		return runVerify(ctx, *verify, *repeats, models, client, out)
	}
	if *sysOne && !*route {
		return fmt.Errorf("-systemone needs -verify or -route: a decision model cannot run the extraction")
	}
	raw, err := os.ReadFile(*casesPath)
	if err != nil {
		return err
	}
	var file caseFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("%s: %w", *casesPath, err)
	}
	cases := file.Cases
	if *route {
		return runRoute(ctx, cases, *repeats, models, client, out)
	}
	opts := benchOptions

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "model\tcalls\tvalid JSON\tcases passed\tfirst-try passes\tsec/call\tlabels")
	for _, name := range models {
		t := &timed{inner: client(name)}
		passed, firstTry, total := 0, 0, 0
		var labels []string
		var outs []outcome
		for i, c := range cases {
			row, held := i+1, slices.Contains(file.Test, i+1)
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
					outs = append(outs, outcome{Name: c.Name, Want: c.Expect, Label: "ERROR", Row: row, Test: held})
					continue
				}
				labels = append(labels, string(fd.Label))
				o2 := outcome{Name: c.Name, Want: c.Expect, Route: string(fd.Kind), Label: string(fd.Label), Status: string(fd.Status), Row: row, Test: held}
				for _, e := range fd.Evidence {
					o2.Cites = append(o2.Cites, e.ID)
				}
				outs = append(outs, o2)
				if fd.Status != market.ExtractionFailed {
					passed++
				}
				// The minimum for a full run with no repairs: one route, one extract, and the verify call every "explained" gets.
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
		if err := tw.Flush(); err != nil {
			return err
		}
		writeScore(out, name, file.Status, outs)
	}
	return nil
}
