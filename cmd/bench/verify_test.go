// Tests the verify benchmark's counting with a scripted model, and that eval/verify_cases.json loads with a known answer on every case.
// Fails if agreement, trap or unusable counts drift, or a case is added without a valid expected answer.
// No model, no network.

package main

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
)

// alwaysYes answers yes to everything: right on the yes cases, wrong on every trap.
type alwaysYes struct{}

func (alwaysYes) Complete(context.Context, string, string, []byte) (string, error) {
	return `{"answer":"yes","reason":"r"}`, nil
}

func TestVerifyBenchCountsAgainstTheCaseFile(t *testing.T) {
	const path = "../../eval/verify_cases.json"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Cases []verifyCase }
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	var yes, traps int
	for _, c := range file.Cases {
		if c.Expect != "yes" && c.Expect != "no" && c.Expect != "unclear" || c.Item.Text == "" || c.Market.Title == "" || c.Move.Ticker == "" {
			t.Errorf("%s: incomplete case", c.Name)
		}
		if c.Trap && c.Expect != "no" {
			t.Errorf("%s: a trap's answer is no", c.Name)
		}
		if c.Expect == "yes" {
			yes++
		}
		if c.Trap {
			traps++
		}
	}
	var out strings.Builder
	if err := runVerify(context.Background(), path, []string{"m"}, func(string) explain.LLM { return alwaysYes{} }, &out); err != nil {
		t.Fatal(err)
	}
	n := len(file.Cases)
	want := []string{"LABELS ARE DRAFT", strconv.Itoa(n) + "/" + strconv.Itoa(n), strconv.Itoa(yes) + "/" + strconv.Itoa(n), "0/" + strconv.Itoa(traps), "want no, got yes"}
	for _, w := range want {
		if !strings.Contains(out.String(), w) {
			t.Errorf("missing %q in:\n%s", w, out.String())
		}
	}
}
