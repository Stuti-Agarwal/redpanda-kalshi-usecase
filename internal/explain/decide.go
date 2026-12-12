// The before/after rule, with no model involved: supporting evidence at or before the window start means explained, only after means unexplained, none means needs_review.
// Incomplete evidence can never produce unexplained.
// Timestamps are the ones recorded at fetch time.

package explain

import (
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type Decision struct {
	Label  market.Label
	Before bool            // public information existed before the move
	Lead   time.Duration   // window start minus the latest earlier evidence; 0 unless Before
	Margin time.Duration   // distance between the deciding evidence and the window start
	By     market.Citation // the deciding evidence: the latest before the move, or the earliest after it
}

// tolerance is how far after the window start evidence still counts as "before".
// GDELT stamps articles in 15-minute steps; a weather observation carries its own time.
// shortcut: an observation's time is when it was measured; NWS says it can appear up to 20 minutes later, so a
// reading measured just before a move may not have been public yet and "explained" is generous for weather.
// Kept by decision (README, "What is not verified"); record the time each observation was first seen once a poller exists.
func tolerance(kind market.Kind) time.Duration {
	if kind == market.News {
		return 15 * time.Minute
	}
	return 0
}

// Decide applies the rule to verified, supporting citations only.
func Decide(mv market.Move, cites []market.Citation, complete bool, tol time.Duration) Decision {
	cut := mv.WindowStart.Add(tol)
	var latestBefore, earliestAfter time.Time
	var before, after market.Citation
	for _, c := range cites {
		if !c.Time.After(cut) {
			if c.Time.After(latestBefore) {
				latestBefore, before = c.Time, c
			}
		} else if c.TimeKind != market.TimeSeen && (earliestAfter.IsZero() || c.Time.Before(earliestAfter)) {
			// A crawler's first-seen time can be hours after publication, so "seen after the move"
			// does not show the information came after it. Such an item cannot make a move unexplained.
			earliestAfter, after = c.Time, c
		}
	}
	switch {
	case !latestBefore.IsZero():
		lead := max(mv.WindowStart.Sub(latestBefore), 0)
		return Decision{Label: market.Explained, Before: true, Lead: lead, Margin: cut.Sub(latestBefore), By: before}
	case !earliestAfter.IsZero() && complete:
		// The interesting case: the price moved first and the public information came later.
		return Decision{Label: market.Unexplained, Margin: earliestAfter.Sub(cut), By: after}
	default:
		// No evidence, or a source failed: absence of evidence is not evidence of anything.
		return Decision{Label: market.NeedsReview}
	}
}
