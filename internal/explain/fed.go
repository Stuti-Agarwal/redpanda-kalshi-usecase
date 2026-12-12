// The Fed decision rule: a KXFEDDECISION ticker names a meeting month and an outcome, the FOMC statement names
// the decision, and arithmetic, not the model, says whether the statement supports the move.
// The model only writes the summary sentence, from the statement the rule picked.

package explain

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

var (
	// shortcut: the suffix is read as H0 = hold, Hn = raise n basis points, Cn = cut n. Not checked against live
	// Kalshi (blocked here); a suffix that is not a multiple of 25 ("H26", likely "more than 25") gets no rule
	// and takes the news path. Confirm on the first live run.
	fedTickerRe = regexp.MustCompile(`^KXFEDDECISION-(\d{2})([A-Z]{3})-([CH])(\d+)$`)
	fedStmtRe   = regexp.MustCompile(`decided to (lower|maintain|raise) the target range for the federal funds rate(?: by (\d+(?:-\d+/\d+)?|\d+/\d+) percentage point)?`)
)

// fedMarket is what a Fed decision ticker says: the meeting month and the change in basis points that resolves Yes.
type fedMarket struct {
	month time.Time // first instant of the meeting month, UTC
	bps   int       // +25 raise, -25 cut, 0 hold
}

func parseFedMarket(ticker string) (fedMarket, bool) {
	m := fedTickerRe.FindStringSubmatch(ticker)
	if m == nil {
		return fedMarket{}, false
	}
	month, err := time.Parse("06Jan", m[1]+m[2][:1]+strings.ToLower(m[2][1:]))
	n, _ := strconv.Atoi(m[4])
	if err != nil || n%25 != 0 || (m[3] == "C" && n == 0) {
		return fedMarket{}, false
	}
	if m[3] == "C" {
		n = -n
	}
	return fedMarket{month: month, bps: n}, true
}

// span clamps [from, to] to the meeting month; ok is false when they do not meet.
func (f fedMarket) span(from, to time.Time) (time.Time, time.Time, bool) {
	if end := f.month.AddDate(0, 1, 0).Add(-time.Nanosecond); to.After(end) {
		to = end
	}
	if from.Before(f.month) {
		from = f.month
	}
	return from, to, !from.After(to)
}

// supports says whether a statement for this meeting points the way the move went.
// ok is false when the item is not a statement for this market's meeting, or states no size of change.
func (f fedMarket) supports(mv market.Move, it market.Item) (supports, ok bool) {
	if y, m, _ := it.Time.Date(); y != f.month.Year() || m != f.month.Month() {
		return false, false
	}
	s := fedStmtRe.FindStringSubmatch(it.Text)
	if s == nil {
		return false, false
	}
	bps := 0
	if s[1] != "maintain" {
		var ok bool
		if bps, ok = basisPoints(s[2]); !ok {
			return false, false
		}
		if s[1] == "lower" {
			bps = -bps
		}
	}
	yes := bps == f.bps
	return yes == mv.Up(), true
}

// basisPoints reads "1/4", "1/2", "1" or "1-1/4" percentage point as basis points.
func basisPoints(s string) (int, bool) {
	whole, frac, hasWhole := strings.Cut(s, "-")
	if !hasWhole && strings.Contains(s, "/") {
		whole, frac = "0", s
	}
	w, err := strconv.Atoi(whole)
	if err != nil {
		return 0, false
	}
	bps := w * 100
	if frac != "" {
		num, den, _ := strings.Cut(frac, "/")
		a, err1 := strconv.Atoi(num)
		b, err2 := strconv.Atoi(den)
		if err1 != nil || err2 != nil || b == 0 || a*100%b != 0 {
			return 0, false
		}
		bps += a * 100 / b
	}
	return bps, bps > 0
}

type rawSummary struct {
	Summary string `json:"summary"`
}

// summarise asks the model for the summary of citations a rule already chose. It never picks items or the label.
// Unusable replies are repaired like the extraction; after the cap the summary is "" and the caller writes its own.
func summarise(ctx context.Context, llm LLM, mv market.Move, m market.Market, cites []market.Citation) (string, int, error) {
	system, user, schema := summaryPrompt(mv, m, cites)
	prompt := user
	calls := 0
	for calls < 1+maxRepairs {
		raw, err := llm.Complete(ctx, system, prompt, schema)
		calls++
		if err != nil {
			return "", calls, err
		}
		r, perr := ParseJSON[rawSummary](raw)
		var errs []string
		switch s := Sanitize(r.Summary, maxSummary); {
		case perr != nil:
			errs = []string{perr.Error()}
		case s == "":
			errs = []string{`"summary" is empty`}
		case forbidden(s):
			errs = []string{`"summary" uses a forbidden word; describe only what the evidence says`}
		default:
			return s, calls, nil
		}
		prompt = user + repair(raw, errs)
	}
	return "", calls, nil
}
