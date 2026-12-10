// Verify-step benchmark: asks each model the one narrow question (does this item point the way the move went?) for every case in eval/verify_cases.json.
// Prints usable answers, agreement with the expected answers, the trap cases on their own, seconds per call, then each miss.
// Evidence for choosing VERIFY_MODEL; it does not choose.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type verifyCase struct {
	Name   string        `json:"name"`
	Trap   bool          `json:"trap"` // a number on the wrong side of the market's line
	Move   market.Move   `json:"move"`
	Market market.Market `json:"market"`
	Item   market.Item   `json:"item"`
	Expect string        `json:"expect"` // yes | no | unclear
}

func runVerify(ctx context.Context, path string, models []string, client func(model string) explain.LLM, out io.Writer) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var file struct {
		Status string       `json:"status"`
		Cases  []verifyCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if strings.HasPrefix(file.Status, "draft") {
		fmt.Fprintln(out, "LABELS ARE DRAFT: these numbers measure agreement with a draft, not accuracy.")
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "model\tcalls\tusable answer\tagree\ttraps caught\tsec/call")
	var misses []string
	for _, name := range models {
		t := &timed{inner: client(name)}
		var usable, agree, traps, trapsOK int
		for _, c := range file.Cases {
			v, err := explain.Verify(ctx, t, c.Move, c.Market, c.Item)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			got := v.Answer
			switch {
			case err != nil:
				got = "ERROR: " + err.Error()
			case got == "":
				got = "(unusable)"
			default:
				usable++
			}
			if c.Trap {
				traps++
			}
			if got == c.Expect {
				agree++
				if c.Trap {
					trapsOK++
				}
				continue
			}
			misses = append(misses, fmt.Sprintf("  %s | %s | want %s, got %s | %s", name, c.Name, c.Expect, got, v.Reason))
		}
		n := len(file.Cases)
		fmt.Fprintf(tw, "%s\t%d\t%d/%d\t%d/%d\t%d/%d\t%.1f\n", name, t.calls, usable, n, agree, n, trapsOK, traps, t.seconds/float64(max(t.calls, 1)))
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "\nMisses:\n"+strings.Join(misses, "\n"))
	return nil
}
