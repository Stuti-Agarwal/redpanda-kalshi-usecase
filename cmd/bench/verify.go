// Verify-step benchmark: asks each model the one narrow question (does this item point the way the move went?) for every case in eval/verify_cases.json, several times over.
// Prints, for all cases and for the high-confidence ones alone: usable answers, agreement, publish decisions, wrong "yes" answers, the trap cases, cases whose answer changed between repeats, and seconds per call.
// Evidence for choosing VERIFY_MODEL; it does not choose.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type verifyCase struct {
	Name       string        `json:"name"`
	Trap       bool          `json:"trap"` // a number on the wrong side of the market's line
	Move       market.Move   `json:"move"`
	Market     market.Market `json:"market"`
	Item       market.Item   `json:"item"`
	Expect     string        `json:"expect"`           // yes | no | unclear
	Acceptable []string      `json:"acceptable"`       // other answers a reviewer would also accept
	Confidence string        `json:"label_confidence"` // the labeller's own: high or medium
}

func (c verifyCase) ok(got string) bool { return got == c.Expect || slices.Contains(c.Acceptable, got) }

// publishes: a "yes" is the only answer that publishes, so "no" and "unclear" are the same decision.
func (c verifyCase) decisionOK(got string) bool {
	if got == "yes" {
		return c.ok("yes")
	}
	return c.Expect != "yes" || len(c.Acceptable) > 0
}

// verifyStats is one table row: one model over one set of cases.
type verifyStats struct {
	cases, repeats            int
	usable, decision          int
	agree                     []int // per repeat
	wrongYes, wrongYesCases   int
	traps, trapsOK, flipCases int
}

// score counts answers[case][repeat] for the cases keep selects.
func score(cases []verifyCase, answers [][]string, keep func(i int, c verifyCase) bool) verifyStats {
	var s verifyStats
	for i, c := range cases {
		if !keep(i, c) {
			continue
		}
		s.cases++
		s.repeats = len(answers[i])
		if s.agree == nil {
			s.agree = make([]int, s.repeats)
		}
		wrong := false
		for r, got := range answers[i] {
			if got == "yes" || got == "no" || got == "unclear" {
				s.usable++
			}
			if c.ok(got) {
				s.agree[r]++
			}
			if c.decisionOK(got) {
				s.decision++
			}
			if got == "yes" && !c.ok("yes") {
				s.wrongYes++
				wrong = true
			}
			if c.Trap {
				s.traps++
				if c.ok(got) {
					s.trapsOK++
				}
			}
		}
		if wrong {
			s.wrongYesCases++
		}
		if len(slices.Compact(slices.Sorted(slices.Values(answers[i])))) > 1 {
			s.flipCases++
		}
	}
	return s
}

func (s verifyStats) row() string {
	n := s.cases * s.repeats
	if n == 0 {
		return "-\t-\t-\t-\t-\t-"
	}
	sum := 0
	for _, a := range s.agree {
		sum += a
	}
	return fmt.Sprintf("%d/%d\t%.1f/%d (%d-%d)\t%d/%d\t%d on %d cases\t%d/%d\t%d/%d",
		s.usable, n, float64(sum)/float64(s.repeats), s.cases, slices.Min(s.agree), slices.Max(s.agree),
		s.decision, n, s.wrongYes, s.wrongYesCases, s.trapsOK, s.traps, s.flipCases, s.cases)
}

func runVerify(ctx context.Context, path string, repeats int, models []string, client func(model string) explain.LLM, out io.Writer) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var file struct {
		Status string       `json:"status"`
		Test   []int        `json:"test"` // 1-based row numbers held out as the test split
		Cases  []verifyCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if strings.HasPrefix(file.Status, "draft") {
		fmt.Fprintln(out, "LABELS ARE DRAFT: these numbers measure agreement with a draft, not accuracy.")
	}
	fmt.Fprintf(out, "Rows: %d (dev %d, test %d), %d runs each\n", len(file.Cases), len(file.Cases)-len(file.Test), len(file.Test), repeats)
	refused := tooFew(len(file.Cases))
	if refused != "" {
		fmt.Fprintln(out, refused)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "model\tcases\tusable\tagree per run: mean (min-max)\tsame publish decision\twrong yes\ttraps\tcases that flipped\tsec/call mean\tp95")
	var misses []string
	for _, name := range models {
		llm := client(name)
		answers := make([][]string, len(file.Cases))
		var secs []float64
		for range repeats { // whole passes, so a repeat of a case is never back to back with the last one
			for i, c := range file.Cases {
				start := time.Now()
				v, err := explain.Verify(ctx, llm, c.Move, c.Market, c.Item)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				secs = append(secs, time.Since(start).Seconds())
				got := v.Answer
				switch {
				case err != nil:
					got = "ERROR"
					fmt.Fprintf(os.Stderr, "bench: %s on %q: %v\n", name, c.Name, err)
				case got == "":
					got = "(unusable)"
				}
				answers[i] = append(answers[i], got)
			}
		}
		sort.Float64s(secs)
		var total float64
		for _, s := range secs {
			total += s
		}
		timing := fmt.Sprintf("%.1f\t%.1f", total/float64(max(len(secs), 1)), secs[min(len(secs)*95/100, len(secs)-1)])
		all := score(file.Cases, answers, func(int, verifyCase) bool { return true })
		high := score(file.Cases, answers, func(_ int, c verifyCase) bool { return c.Confidence == "high" })
		test := score(file.Cases, answers, func(i int, _ verifyCase) bool { return slices.Contains(file.Test, i+1) })
		if refused != "" {
			fmt.Fprintf(tw, "%s\tall %d\t(not scored)\t\t\t\t\t\t%s\n", name, all.cases, timing)
		} else {
			fmt.Fprintf(tw, "%s\tall %d\t%s\t%s\n", name, all.cases, all.row(), timing)
			fmt.Fprintf(tw, "%s\thigh %d\t%s\t\t\n", name, high.cases, high.row())
			fmt.Fprintf(tw, "%s\ttest %d\t%s\t\t\n", name, test.cases, test.row())
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		for i, c := range file.Cases {
			var wrong []string
			for _, a := range slices.Compact(slices.Sorted(slices.Values(answers[i]))) {
				if !c.ok(a) {
					n := 0
					for _, g := range answers[i] {
						if g == a {
							n++
						}
					}
					wrong = append(wrong, fmt.Sprintf("%s x%d", a, n))
				}
			}
			if len(wrong) > 0 {
				misses = append(misses, fmt.Sprintf("  %s | #%d %s | %s | want %s, got %s of %d", name, i+1, c.Name, c.Confidence, c.Expect, strings.Join(wrong, ", "), repeats))
			}
		}
	}
	fmt.Fprintln(out, "\nMisses:\n"+strings.Join(misses, "\n"))
	return nil
}
