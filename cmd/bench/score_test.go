// Scorer tests: per-field counts, acceptable alternatives, the citation rule, the confusion table and the draft warning.
// Fails if a wrong label, a wrong citation or the draft notice goes unreported.
// Also checks that every case in eval/cases.json is well formed.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

func TestWriteScore(t *testing.T) {
	explained := expect{Route: "weather", Label: "explained", Status: "published", Cites: []string{"E3"}, Confidence: "high"}
	outs := []outcome{
		{Name: "all right", Want: explained, Route: "weather", Label: "explained", Status: "published", Cites: []string{"E3"}},
		{Name: "wrong citation", Want: explained, Route: "weather", Label: "explained", Status: "review", Cites: []string{"E2", "E3"}},
		{Name: "no citation", Want: explained, Route: "news", Label: "needs_review", Status: "review"},
		{Name: "alternative", Want: expect{Route: "news", Label: "explained", Acceptable: []string{"needs_review"}, Status: "published", Cites: []string{"E1"}, Confidence: "low"},
			Route: "news", Label: "needs_review", Status: "review", Cites: []string{"E1"}},
		{Name: "stops early", Want: expect{Label: "expected", Status: "published"}, Label: "expected", Status: "published"},
		{Name: "model call failed", Want: explained, Label: "ERROR"},
	}
	for i := range outs {
		outs[i].Row, outs[i].Test = i+1, i < 2 // the first two rows are the test split
	}
	// Six rows are too few for an accuracy figure: the counts are withheld, the mismatches are still listed.
	var b bytes.Buffer
	writeScore(&b, "m", "draft - awaiting owner review", outs)
	if got := b.String(); !strings.Contains(got, "Rows: 6 (dev 4, test 2), 6 case runs in all") || !strings.Contains(got, "Only 6 rows: fewer than 50, so no accuracy is reported") ||
		strings.Contains(got, "route   ") || strings.Contains(got, "test split only") || !strings.Contains(got, "Mismatches (3):") {
		t.Errorf("a small set must not get a score:\n%s", got)
	}
	// With 50 more rows that are all right, run twice each, the same six are scored.
	for i := range 50 {
		ok := outcome{Name: "pad", Want: explained, Route: "weather", Label: "explained", Status: "published", Cites: []string{"E3"}, Row: 7 + i}
		outs = append(outs, ok, ok)
	}
	b.Reset()
	writeScore(&b, "m", "draft - awaiting owner review", outs)
	got := b.String()
	for _, want := range []string{
		"LABELS ARE DRAFT",
		"Rows: 56 (dev 54, test 2), 106 case runs in all",
		"route   104/106",
		"label   104/106 (1 of them by an acceptable alternative)",
		"status  102/103", // scored only for the runs whose label is the expected one
		"cites   103/106", // wrong citation, no citation and the failed call are wrong; the alternative's E1 is allowed
		"test split only (2 rows): route 2/2, label 2/2, status 1/2, cites 1/2",
		"Mismatches (3):",
		"wrong citation [labeller confidence: high]: status review, want published; cites [E2 E3], allowed [E3]",
		"no citation [labeller confidence: high]: route \"news\", want \"weather\"; label needs_review, want explained; cites [], allowed [E3]",
		"model call failed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "  all right") || strings.Contains(got, "  stops early") || strings.Contains(got, "  alternative") {
		t.Errorf("a run with nothing wrong is listed as a mismatch:\n%s", got)
	}
	// Confusion row for "explained": ERROR 1, explained 2, needs_review 2 (columns sorted: ERROR, expected, explained, needs_review).
	if !strings.Contains(strings.Join(strings.Fields(got), " "), "explained 1 0 102 2") {
		t.Errorf("confusion row:\n%s", got)
	}

	b.Reset()
	writeScore(&b, "m", "reviewed by owner 2026-12-11", outs[:1])
	if strings.Contains(b.String(), "DRAFT") || !strings.Contains(b.String(), "Mismatches: none") {
		t.Errorf("reviewed labels:\n%s", b.String())
	}
}

func TestCaseFileIsWellFormed(t *testing.T) {
	raw, err := os.ReadFile("../../eval/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f caseFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Status == "" || len(f.Cases) < minRows {
		t.Fatalf("status %q, %d cases: the set needs at least %d", f.Status, len(f.Cases), minRows)
	}
	// The test split: at least 15 rows, each a real row listed once, and every label in it.
	held := map[string]int{}
	for i, row := range f.Test {
		if row < 1 || row > len(f.Cases) || slices.Index(f.Test, row) != i {
			t.Fatalf("test split: bad or repeated row %d", row)
		}
		held[f.Cases[row-1].Expect.Label]++
	}
	if len(f.Test) < 15 || len(held) != 4 {
		t.Errorf("test split: %d rows over labels %v; want at least 15 and all four labels", len(f.Test), held)
	}
	seen := map[string]bool{}
	for _, c := range f.Cases {
		e := c.Expect
		if seen[c.Name] || c.Name == "" {
			t.Errorf("%q: missing or repeated name", c.Name)
		}
		seen[c.Name] = true
		if err := c.Move.Validate(); err != nil {
			t.Errorf("%s: move: %v", c.Name, err)
		}
		if _, err := market.ParseLabel(e.Label); err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
		for _, a := range e.Acceptable {
			if _, err := market.ParseLabel(a); err != nil {
				t.Errorf("%s: acceptable: %v", c.Name, err)
			}
		}
		if _, err := market.ParseStatus(e.Status); err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
		if _, err := market.ParseKind(e.Route); e.Route != "" && err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
		if e.Why == "" || (e.Confidence != "high" && e.Confidence != "medium" && e.Confidence != "low") {
			t.Errorf("%s: needs a why and a label_confidence of high, medium or low", c.Name)
		}
		for _, id := range e.Cites {
			var n int
			if _, err := fmt.Sscanf(id, "E%d", &n); err != nil || n < 1 || n > len(c.Items) {
				t.Errorf("%s: cites %s, but the case has %d items", c.Name, id, len(c.Items))
			}
		}
	}
}
