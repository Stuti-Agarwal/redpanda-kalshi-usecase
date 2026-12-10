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

func writeScore(w io.Writer, model, status string, outs []outcome) {
	draft := strings.HasPrefix(strings.ToLower(strings.TrimSpace(status)), "draft")
	fmt.Fprintf(w, "\nScore for %s against expected labels (status: %q)\n", model, status)
	if draft {
		fmt.Fprintln(w, "LABELS ARE DRAFT: nobody has reviewed them yet, so these numbers measure agreement with a draft, not accuracy.")
	}
	var route, label, viaAcceptable, status2, statusN, cites int
	confusion := map[[2]string]int{}
	var mismatches []string
	for _, o := range outs {
		var wrong []string
		if o.routeOK() {
			route++
		} else {
			wrong = append(wrong, fmt.Sprintf("route %q, want %q", o.Route, o.Want.Route))
		}
		if o.labelOK() {
			label++
			if o.Label != o.Want.Label {
				viaAcceptable++
			}
		} else {
			wrong = append(wrong, fmt.Sprintf("label %s, want %s", o.Label, o.Want.Label))
		}
		// Status only means something when the label is the expected one.
		if o.Label == o.Want.Label {
			statusN++
			if o.Status == o.Want.Status {
				status2++
			} else {
				wrong = append(wrong, fmt.Sprintf("status %s, want %s", o.Status, o.Want.Status))
			}
		}
		if o.citesOK() {
			cites++
		} else {
			wrong = append(wrong, fmt.Sprintf("cites %v, allowed %v", o.Cites, o.Want.Cites))
		}
		confusion[[2]string{o.Want.Label, o.Label}]++
		if len(wrong) > 0 {
			mismatches = append(mismatches, fmt.Sprintf("  %s [labeller confidence: %s]: %s", o.Name, o.Want.Confidence, strings.Join(wrong, "; ")))
		}
	}
	n := len(outs)
	fmt.Fprintf(w, "  route   %d/%d\n  label   %d/%d (%d of them by an acceptable alternative)\n  status  %d/%d (only where the label is the expected one)\n  cites   %d/%d\n",
		route, n, label, n, viaAcceptable, status2, statusN, cites, n)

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
