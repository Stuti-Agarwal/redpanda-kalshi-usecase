// Tests the verify benchmark's counting with a scripted model, and that eval/verify_cases.json and eval/verify_cases.fable.json load with a known answer on every case.
// Fails if agreement, trap or unusable counts drift, or a case is added without a valid expected answer.
// No model, no network.

package main

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
)

// script answers yes to everything on the first pass and what the case expects afterwards.
type script struct{ calls, cases int }

func (s *script) Complete(_ context.Context, _, user string, _ []byte) (string, error) {
	s.calls++
	if s.calls <= s.cases || !strings.Contains(user, "51.1°F") {
		return `{"answer":"yes","reason":"r"}`, nil
	}
	return `not json`, nil
}

func TestVerifyBenchCountsAgainstTheCaseFile(t *testing.T) {
	for _, path := range []string{"../../eval/verify_cases.json", "../../eval/verify_cases.fable.json"} {
		t.Run(path, func(t *testing.T) { verifyBenchCounts(t, path) })
	}
}

func verifyBenchCounts(t *testing.T, path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Test  []int
		Cases []verifyCase
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	held := map[string]int{}
	for i, row := range file.Test {
		if row < 1 || row > len(file.Cases) || slices.Index(file.Test, row) != i {
			t.Fatalf("test split: bad or repeated row %d", row)
		}
		held[file.Cases[row-1].Expect]++
	}
	if len(file.Cases) < minRows || len(file.Test) < 15 || len(held) != 3 {
		t.Fatalf("%d cases, test split %d over %v: want at least %d cases, 15 in the split and all three answers", len(file.Cases), len(file.Test), held, minRows)
	}
	var yes, traps, high, highYes int
	for _, c := range file.Cases {
		if c.Expect != "yes" && c.Expect != "no" && c.Expect != "unclear" || c.Item.Text == "" || c.Market.Title == "" || c.Move.Ticker == "" ||
			(c.Confidence != "high" && c.Confidence != "medium") || slices.Contains(c.Acceptable, c.Expect) {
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
		if c.Confidence == "high" {
			high++
			if c.Expect == "yes" {
				highYes++
			}
		}
	}
	// Two passes. A model that says yes to everything is right on the yes cases only; on the second pass one
	// case (the 51.1°F trap) gets an unusable reply instead, so that case flips and is one wrong yes, not two.
	n := len(file.Cases)
	var out strings.Builder
	llm := &script{cases: n}
	if err := runVerify(context.Background(), path, 2, []string{"m"}, func(string) explain.LLM { return llm }, &out); err != nil {
		t.Fatal(err)
	}
	it := strconv.Itoa
	wrongYes := 2*(n-yes) - 1
	want := []string{"LABELS ARE DRAFT", "Rows: " + it(n) + " (dev " + it(n-len(file.Test)) + ", test " + it(len(file.Test)) + "), 2 runs each", "test " + it(len(file.Test)),
		"all " + it(n), it(2*n-1) + "/" + it(2*n), // usable
		it(yes) + ".0/" + it(n) + " (" + it(yes) + "-" + it(yes) + ")", // agreement per run
		it(wrongYes) + " on " + it(n-yes) + " cases",
		"0/" + it(2*traps), "1/" + it(n),
		"high " + it(high), it(highYes) + ".0/" + it(high),
		"want no, got (unusable) x1, yes x1 of 2"}
	for _, w := range want {
		if !strings.Contains(out.String(), w) {
			t.Errorf("missing %q in:\n%s", w, out.String())
		}
	}
}

func TestVerifyScoreHonoursAcceptableAnswers(t *testing.T) {
	c := verifyCase{Expect: "yes", Acceptable: []string{"unclear"}}
	if !c.ok("unclear") || !c.decisionOK("unclear") || !c.decisionOK("yes") || c.ok("no") {
		t.Error("an acceptable answer must count as agreement and as the right decision")
	}
	strict := verifyCase{Expect: "yes"}
	if strict.decisionOK("no") || !(verifyCase{Expect: "no"}).decisionOK("unclear") || (verifyCase{Expect: "unclear"}).decisionOK("yes") {
		t.Error("no and unclear are one decision; yes is the other")
	}
}

func TestVerifyBenchRefusesAScoreOnASmallSet(t *testing.T) {
	path := t.TempDir() + "/v.json"
	os.WriteFile(path, []byte(`{"status":"reviewed","cases":[{"name":"a","expect":"yes","label_confidence":"high","item":{"text":"x"}}]}`), 0o600)
	var out strings.Builder
	if err := runVerify(context.Background(), path, 1, []string{"m"}, func(string) explain.LLM { return &script{cases: 1} }, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "Only 1 rows: fewer than 50") || !strings.Contains(got, "(not scored)") || strings.Contains(got, "1/1") {
		t.Errorf("a one-row set was scored:\n%s", got)
	}
}
