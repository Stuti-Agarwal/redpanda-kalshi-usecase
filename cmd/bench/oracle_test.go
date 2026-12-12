// Checks the labels in eval/cases.json and eval/cases.fable.json against the pipeline's own rules, with a scripted "ideal" model standing in for a real one.
// The ideal model routes as the case expects, cites exactly the evidence the case allows, and answers yes to the verify question.
// Fails if a row's expected label or status is not what the rules give for those citations. No model, no network.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
)

var promptItem = regexp.MustCompile(`\[(E\d+)\][^\n]*\n<<<ITEM\n(.*)\n>>>`)

type ideal struct{ want expect }

func (m ideal) Complete(_ context.Context, _, user string, schema []byte) (string, error) {
	switch {
	case strings.Contains(string(schema), `"kind"`):
		return fmt.Sprintf(`{"kind":%q,"query":"q","confidence":0.9}`, m.want.Route), nil
	case strings.Contains(string(schema), `"answer"`):
		return `{"answer":"yes","reason":"It points the same way."}`, nil
	}
	var cites []map[string]string
	for _, it := range promptItem.FindAllStringSubmatch(user, -1) {
		if slices.Contains(m.want.Cites, it[1]) {
			cites = append(cites, map[string]string{"id": it[1], "quote": it[2], "supports": "yes"})
		}
	}
	b, err := json.Marshal(map[string]any{"relevant": cites, "summary": "The cited items bear on the outcome.", "confidence": 0.9})
	return string(b), err
}

// Both label sets are held to the rules: the draft, and the model-made second set (eval/*.fable.json).
func TestDraftLabelsFollowTheRulesGivenAnIdealModel(t *testing.T) {
	// Rows 2, 4 and 7 are frozen drafts that no longer match the rules; row 14 expects a real verifier to answer unclear.
	t.Run("draft", func(t *testing.T) {
		labelsFollowTheRules(t, "../../eval/cases.json", map[int]string{
			2:  "weather reading only after the move: now review until forecasts are read, drafted unexplained before that rule existed",
			4:  "weather reading only after the move: now review until forecasts are read, drafted unexplained before that rule existed",
			7:  "near close with 4,210 contracts: now review, drafted published before that rule existed",
			14: "the deciding item is a bare title, so the row expects review; an always-yes verifier publishes it",
		})
	})
	// Not stale: the scripted model answers yes to every verify question, and this row expects a real one to answer unclear.
	t.Run("fable", func(t *testing.T) {
		labelsFollowTheRules(t, "../../eval/cases.fable.json", map[int]string{14: "the deciding item is a bare title, so the row expects review; an always-yes verifier publishes it"})
	})
}

// stale lists the rows where the rules, given the ideal model, are known not to give the file's label and status.
func labelsFollowTheRules(t *testing.T, path string, stale map[int]string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f caseFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for i, c := range f.Cases {
		o := benchOptions
		o.Now = func() time.Time { return c.Move.WindowEnd.Add(2 * time.Hour) }
		llm := ideal{c.Expect}
		fd, _, err := explain.New(explain.Deps{LLM: llm, Verifier: llm, Markets: fixed{c}, Evidence: fixed{c}, Seen: fixed{c}}, o).Run(context.Background(), c.Move, 0)
		if err != nil {
			t.Fatalf("row %d %s: %v", i+1, c.Name, err)
		}
		got := outcome{Want: c.Expect, Route: string(fd.Kind), Label: string(fd.Label), Status: string(fd.Status)}
		ok := got.routeOK() && got.labelOK() && (got.Label != c.Expect.Label || got.Status == c.Expect.Status)
		if _, known := stale[i+1]; ok == known {
			t.Errorf("row %d %s: rules give route %q, %s/%s; draft says route %q, %s/%s (listed as stale: %v)",
				i+1, c.Name, got.Route, got.Label, got.Status, c.Expect.Route, c.Expect.Label, c.Expect.Status, known)
		}
	}
}
