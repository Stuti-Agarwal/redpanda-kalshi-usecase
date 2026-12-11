// Route-step benchmark: asks each model only where to look (weather, news or none) for every case in eval/cases.json that reaches the route step.
// Prints agreement with the expected route per run, cases whose route changed between repeats, model calls and seconds per call.
// Evidence only; it does not choose.

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
)

func runRoute(ctx context.Context, cases []benchCase, repeats int, models []string, client func(model string) explain.LLM, out io.Writer) error {
	set := len(cases)
	cases = slices.DeleteFunc(slices.Clone(cases), func(c benchCase) bool { return c.Expect.Route == "" })
	fmt.Fprintf(out, "Rows: %d of the set's %d reach the route step.\n", len(cases), set)
	refused := tooFew(set)
	if refused != "" {
		fmt.Fprintln(out, refused)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "model\tcases\truns\troute agrees\tcases that flipped\tmodel calls\tsec/call mean\tp95")
	var misses []string
	for _, name := range models {
		t := &timed{inner: client(name)}
		agree, flips := 0, 0
		for _, c := range cases {
			var got []string
			for range repeats {
				kind, _, _, err := explain.Route(ctx, t, c.Market)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					fmt.Fprintf(os.Stderr, "bench: %s on %q: %v\n", name, c.Name, err)
					kind = "ERROR"
				}
				got = append(got, string(kind))
				if string(kind) == c.Expect.Route {
					agree++
				}
			}
			if d := slices.Compact(slices.Sorted(slices.Values(got))); len(d) > 1 || d[0] != c.Expect.Route {
				if len(d) > 1 {
					flips++
				}
				misses = append(misses, fmt.Sprintf("  %s | %s | want %s, got %s", name, c.Name, c.Expect.Route, strings.Join(got, ",")))
			}
		}
		sort.Float64s(t.each)
		p95 := 0.0
		if n := len(t.each); n > 0 {
			p95 = t.each[min(n*95/100, n-1)]
		}
		score := fmt.Sprintf("%d/%d", agree, len(cases)*repeats)
		if refused != "" {
			score = "(not scored)"
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%d\t%d\t%.2f\t%.2f\n", name, len(cases), repeats, score, flips, t.calls, t.seconds/float64(max(t.calls, 1)), p95)
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "\nMisses:\n"+strings.Join(misses, "\n"))
	return nil
}
