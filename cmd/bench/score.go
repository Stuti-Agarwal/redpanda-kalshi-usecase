// Scores pipeline findings against the expected labels in eval/cases.json: per-field accuracy, a label confusion table and the mismatches.
// Says "labels are draft" for as long as the file's status starts with "draft".
// Pure: no model, no I/O beyond the writer.

package main

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
)

// expect is what a reviewer says the pipeline should produce for one case.
type expect struct {
	Route      string   `json:"route"`      // "" when the pipeline stops before routing
	Label      string   `json:"label"`      // the expected label
	Acceptable []string `json:"acceptable"` // other labels a reviewer would also accept
	Status     string   `json:"status"`     // expected when the label is the expected one
	Cites      []string `json:"cites"`      // evidence ids that may be cited as supporting; anything else is a wrong citation
	Why        string   `json:"why"`
	Confidence string   `json:"label_confidence"` // the labeller's own: high, medium or low
}

// outcome is one run of one case.
type outcome struct {
	Name                 string
	Want                 expect
	Route, Label, Status string
	Cites                []string
	Row                  int  // 1-based row in the case file; repeats of a row share it
	Test                 bool // the row is in the file's test split
}

func (o outcome) routeOK() bool { return o.Label != "ERROR" && o.Route == o.Want.Route }
func (o outcome) labelOK() bool {
	return o.Label == o.Want.Label || slices.Contains(o.Want.Acceptable, o.Label)
}

// citesOK: nothing outside the allowed ids, and at least one citation when the expected label rests on evidence.
func (o outcome) citesOK() bool {
	if o.Label == "ERROR" {
		return false
	}
	for _, id := range o.Cites {
		if !slices.Contains(o.Want.Cites, id) {
			return false
		}
	}
	needs := o.Want.Label == "explained" || o.Want.Label == "unexplained"
	return !needs || len(o.Cites) > 0
}

// minRows is the smallest set an accuracy figure is printed for: below it one row moves the number by more than two points.
const minRows = 50

// tooFew says why no accuracy is printed, or "" when the set is big enough.
func tooFew(rows int) string {
	if rows >= minRows {
		return ""
	}
	return fmt.Sprintf("Only %d rows: fewer than %d, so no accuracy is reported for this set. What follows is for reading, not for a score.", rows, minRows)
}

// tally is the per-field agreement over a set of runs.
type tally struct{ n, route, label, viaAcceptable, status, statusN, cites int }

func count(outs []outcome) (t tally) {
	for _, o := range outs {
		t.n++
		if o.routeOK() {
			t.route++
		}
		if o.labelOK() {
			t.label++
			if o.Label != o.Want.Label {
				t.viaAcceptable++
			}
		}
		// Status only means something when the label is the expected one.
		if o.Label == o.Want.Label {
			t.statusN++
			if o.Status == o.Want.Status {
				t.status++
			}
		}
		if o.citesOK() {
			t.cites++
		}
	}
	return t
}

func writeScore(w io.Writer, model, status string, outs []outcome) {
	draft := strings.HasPrefix(strings.ToLower(strings.TrimSpace(status)), "draft")
	fmt.Fprintf(w, "\nScore for %s against expected labels (status: %q)\n", model, status)
	if draft {
		fmt.Fprintln(w, "LABELS ARE DRAFT: nobody has reviewed them yet, so these numbers measure agreement with a draft, not accuracy.")
	}
	rows, testRows := map[int]bool{}, map[int]bool{}
	var test []outcome
	for _, o := range outs {
		rows[o.Row] = true
		if o.Test {
			testRows[o.Row] = true
			test = append(test, o)
		}
	}
	fmt.Fprintf(w, "Rows: %d (dev %d, test %d), %d case runs in all\n", len(rows), len(rows)-len(testRows), len(testRows), len(outs))
	refused := tooFew(len(rows))
	if refused != "" {
		fmt.Fprintln(w, refused)
	} else {
		t := count(outs)
		fmt.Fprintf(w, "  route   %d/%d\n  label   %d/%d (%d of them by an acceptable alternative)\n  status  %d/%d (only where the label is the expected one)\n  cites   %d/%d\n",
			t.route, t.n, t.label, t.n, t.viaAcceptable, t.status, t.statusN, t.cites, t.n)
		if h := count(test); h.n > 0 {
			fmt.Fprintf(w, "  test split only (%d rows): route %d/%d, label %d/%d, status %d/%d, cites %d/%d\n",
				len(testRows), h.route, h.n, h.label, h.n, h.status, h.statusN, h.cites, h.n)
		}
	}
	confusion := map[[2]string]int{}
	var mismatches []string
	for _, o := range outs {
		var wrong []string
		if !o.routeOK() {
			wrong = append(wrong, fmt.Sprintf("route %q, want %q", o.Route, o.Want.Route))
		}
		if !o.labelOK() {
			wrong = append(wrong, fmt.Sprintf("label %s, want %s", o.Label, o.Want.Label))
		}
		if o.Label == o.Want.Label && o.Status != o.Want.Status {
			wrong = append(wrong, fmt.Sprintf("status %s, want %s", o.Status, o.Want.Status))
		}
		if !o.citesOK() {
			wrong = append(wrong, fmt.Sprintf("cites %v, allowed %v", o.Cites, o.Want.Cites))
		}
		confusion[[2]string{o.Want.Label, o.Label}]++
		if len(wrong) > 0 {
			mismatches = append(mismatches, fmt.Sprintf("  %s [labeller confidence: %s]: %s", o.Name, o.Want.Confidence, strings.Join(wrong, "; ")))
		}
	}

	fmt.Fprintln(w, "Confusion (rows: expected label, columns: what the pipeline produced):")
	var wants, gots []string
	for k := range confusion {
		if !slices.Contains(wants, k[0]) {
			wants = append(wants, k[0])
		}
		if !slices.Contains(gots, k[1]) {
			gots = append(gots, k[1])
		}
	}
	sort.Strings(wants)
	sort.Strings(gots)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  \t%s\n", strings.Join(gots, "\t"))
	for _, want := range wants {
		fmt.Fprintf(tw, "  %s", want)
		for _, got := range gots {
			fmt.Fprintf(tw, "\t%d", confusion[[2]string{want, got}])
		}
		fmt.Fprintln(tw)
	}
	tw.Flush()

	if len(mismatches) == 0 {
		fmt.Fprintln(w, "Mismatches: none")
		return
	}
	fmt.Fprintf(w, "Mismatches (%d):\n%s\n", len(mismatches), strings.Join(mismatches, "\n"))
}
