// The workflow for one move: seen-skip, market fetch, near-close stop, route, evidence fetch, extract with repair, decide, confidence, publish / verify / review.
// Infrastructure errors are returned (retry, then DLQ); invalid model output becomes a finding with status extraction_failed.
// Pure orchestration over the ports.

package explain

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

const (
	maxItems        = 30
	weatherLookback = 6 * time.Hour
	newsLookback    = 24 * time.Hour
	// lookahead bounds the search after the move. Without it a move explained late (a backlog, a recheck)
	// asks for everything up to now, and the newest items crowd out the ones from before the move.
	lookahead = 6 * time.Hour
)

type Deps struct {
	LLM      LLM
	Verifier LLM // second opinion for the middle band; may be the same model
	Markets  Markets
	Evidence Evidence
	Seen     Seen
}

type Options struct {
	Thresholds Thresholds
	Weights    Weights
	NearClose  time.Duration
	// NearCloseReview: a near-close move of at least this many contracts is still "expected", with no
	// model call, but goes to review instead of being published. 0 turns that off.
	NearCloseReview float64
	Model           string           // recorded on the finding
	Now             func() time.Time // injected so tests control time
}

type Pipeline struct {
	d Deps
	o Options
}

func New(d Deps, o Options) *Pipeline { return &Pipeline{d: d, o: o} }

// Run explains one move. skip is true when this exact input was already explained.
// A returned error is an infrastructure failure and nothing should be published.
func (p *Pipeline) Run(ctx context.Context, mv market.Move, version int64) (f market.Finding, skip bool, err error) {
	hash := mv.InputHash()
	hashes := []string{hash}
	if mv.Reason == "" {
		// A detector replay must not undo a finding that has already had its second look:
		// the stored row then carries the recheck variant of this move's hash.
		re := mv
		re.Reason = "recheck"
		hashes = append(hashes, re.InputHash())
	}
	for _, h := range hashes {
		seen, err := p.d.Seen.Seen(ctx, mv.ID, h, PromptVersion)
		if err != nil {
			return f, false, fmt.Errorf("seen-check: %w", err)
		}
		if seen {
			return f, true, nil // a detector replay or a redelivery: no model calls
		}
	}

	// Enrichment 1: the market's rules. The trade feed has only ticker, price and size.
	m, err := p.d.Markets.Market(ctx, mv.Ticker)
	if err != nil {
		return f, false, err
	}
	f = market.Finding{
		ID: mv.ID, Ticker: mv.Ticker, Title: Sanitize(m.Title, maxTitle), Move: mv,
		Label: market.NeedsReview, Status: market.Review, DecidedBy: "rules", Evidence: []market.Citation{},
		Model: p.o.Model, PromptVersion: PromptVersion, InputHash: hash, Version: version, CreatedAt: p.o.Now().UTC(),
	}

	// Prices converge on the outcome as a market closes; that needs no explanation and no model.
	if !m.CloseTime.IsZero() && !mv.WindowEnd.Before(m.CloseTime.Add(-p.o.NearClose)) {
		f.Label, f.Status, f.Confidence, f.EvidenceComplete = market.Expected, market.Published, 1, true
		f.Explanation = fmt.Sprintf("The move ended within %s of the market's close, when prices converge on the outcome.", p.o.NearClose)
		if p.o.NearCloseReview > 0 && mv.Contracts >= p.o.NearCloseReview {
			// The last minutes are also when trading on the outcome itself would happen. Nothing here can
			// tell the two apart, so a large one is put in front of a person rather than closed.
			f.Status = market.Review
			f.Explanation += fmt.Sprintf(" It was not checked against any evidence. It is in the review queue because %.0f contracts traded, at or above the %.0f set for near-close moves.", mv.Contracts, p.o.NearCloseReview)
		}
		return f, false, nil
	}

	to := mv.WindowEnd.Add(lookahead)
	if now := p.o.Now(); now.Before(to) {
		to = now
	}
	from := mv.WindowStart.Add(-newsLookback)

	// A Fed decision market is settled by the FOMC statement, so that page is read first, by rule, with no routing.
	// When no statement for its meeting is in reach, the market takes the news path like any other;
	// a failed read of the statement page still marks that evidence incomplete.
	var (
		kind  market.Kind
		query string
		items []market.Item
		ferr  error
	)
	fm, isFed := parseFedMarket(m.Ticker)
	if fFrom, fTo, inMonth := fm.span(from, to); isFed && inMonth {
		var got []market.Item
		got, ferr = p.d.Evidence.Fetch(ctx, market.Fed, m, "", fFrom, fTo)
		if ctx.Err() != nil {
			return f, false, ctx.Err()
		}
		for _, it := range got {
			if _, ok := fm.supports(mv, it); ok {
				items = append(items, it) // a statement for this market's meeting
			}
		}
		if len(items) > 0 {
			kind = market.Fed
		}
	}

	if kind == "" {
		// Step 1: route.
		var calls int
		kind, query, calls, err = Route(ctx, p.d.LLM, m)
		f.ModelCalls = calls
		if err != nil {
			return f, false, err
		}
		if kind == market.Weather && !p.d.Evidence.HasWeather(m) {
			kind = market.News // we only know stations for some series
		}
		if kind == market.None {
			f.Kind, f.EvidenceComplete = kind, true
			f.Explanation = "No public evidence source applies to this market, so the move was not checked against one."
			return f, false, nil
		}
		// Enrichment 2: timestamped public information around the move.
		if kind == market.Weather {
			from = mv.WindowStart.Add(-weatherLookback)
		}
		var nerr error
		items, nerr = p.d.Evidence.Fetch(ctx, kind, m, query, from, to)
		if ctx.Err() != nil {
			return f, false, ctx.Err()
		}
		ferr = errors.Join(ferr, nerr)
	}
	f.Kind = kind

	// Evidence is best-effort: a failed source lowers confidence and blocks "unexplained", it does not fail the move.
	// So does a list we had to cut on the side before the move: "nothing before" cannot be said of items we never read.
	tol := tolerance(kind)
	items, cut := prepare(items, mv.WindowStart.Add(tol))
	f.EvidenceComplete = ferr == nil && !cut
	if len(items) == 0 {
		f.Explanation = "No public evidence was found for this market around the move."
		switch {
		case errors.Is(ferr, market.ErrFallbackOnly):
			f.Explanation = "The main news source could not be read. The fallback feed was read and had nothing on this market around the move, so the move could not be fully checked."
		case ferr != nil:
			f.Explanation = "The evidence source could not be read, so the move could not be checked."
		}
		return f, false, nil
	}

	var ext Extraction
	if kind == market.Fed {
		// The rule picks the citations; the model only writes the summary, and only when there is something to summarise.
		ext = Extraction{Claimed: len(items), Confidence: 1} // Confidence 1: the rule's answer, not a model's guess
		for _, it := range items {
			if yes, _ := fm.supports(mv, it); yes {
				ext.Supporting = append(ext.Supporting, market.Citation{Item: it, Quote: it.Text})
			} else {
				ext.Against++
			}
		}
		if len(ext.Supporting) == 0 {
			f.Explanation = "The FOMC statement for this meeting points the other way from the move: " + items[0].Text + ". This needs review."
			return f, false, nil
		}
		summary, n, err := summarise(ctx, p.d.LLM, mv, m, ext.Supporting)
		f.ModelCalls += n
		if err != nil {
			return f, false, err
		}
		ext.Summary = summary
	} else {
		// Step 2: extract, with the repair loop.
		var n int
		ext, n, err = p.extract(ctx, p.d.LLM, mv, m, items)
		f.ModelCalls += n
		if errors.Is(err, ErrInvalidOutput) {
			f.Status = market.ExtractionFailed
			f.Explanation = "The model did not return usable output for this move."
			return f, false, nil
		}
		if err != nil {
			return f, false, err
		}
	}

	// Step 3: decide by rule, on our timestamps.
	dec := Decide(mv, ext.Supporting, f.EvidenceComplete, tol)
	f.Label, f.Evidence = dec.Label, ext.Supporting
	if f.Evidence == nil {
		f.Evidence = []market.Citation{}
	}
	f.PublicInfoBefore, f.LeadTimeSeconds = dec.Before, int64(dec.Lead/time.Second)
	f.DecidedBy = "model+rules"
	if kind == market.Fed {
		f.DecidedBy = "rules"
	}
	f.Explanation = ext.Summary
	if f.Explanation == "" {
		f.Explanation = ruleSummary(dec)
	}
	if dec.Label == market.Unexplained && kind == market.Weather {
		// A reading after the move matches it, but a forecast raised before the move would explain it too.
		// shortcut: no forecasts are read, so weather never publishes "unexplained"; read NWS forecasts (PFM) and drop this branch.
		f.Label, f.PublicInfoBefore, f.LeadTimeSeconds = market.NeedsReview, false, 0
		f.Explanation = "Readings consistent with the move were found only after it. Forecasts are not read yet, and a changed forecast before the move would explain it, so this needs review."
		return f, false, nil
	}
	if dec.Label == market.NeedsReview {
		return f, false, nil // nothing to be confident about
	}

	// Step 4: confidence, then branch.
	f.Confidence = Score(Inputs{Coverage: ext.Coverage(), Model: ext.Confidence, Complete: f.EvidenceComplete, Margin: dec.Margin}, p.o.Weights)
	act := Branch(f.Confidence, p.o.Thresholds)
	switch {
	case kind == market.Fed && act == ActVerify:
		// On the Fed path a rule, not the model, judged support, and the one model call wrote the summary.
		// A score short of publishing (a statement page that failed on another day) goes to a person instead.
		act = ActReview
	case act == ActPublish && dec.Label == market.Explained && kind != market.Fed:
		// "Explained" closes a case, and whether the evidence really bears on the move is the model's
		// judgement, which the quote check cannot test. So it never publishes on one pass, however confident.
		act = ActVerify
	}
	switch act {
	case ActPublish:
		f.Status = market.Published
	case ActVerify:
		// A narrower question than the extraction: shown only the item the label rests on, does it
		// point the way the move went? A different question, and a different model when VERIFY_MODEL is set,
		// so it does not simply repeat the first pass's mistake. Only a clean "yes" publishes.
		v, err := Verify(ctx, p.d.Verifier, mv, m, dec.By.Item)
		f.ModelCalls++
		if err != nil {
			return f, false, err
		}
		if v.Answer == "yes" {
			f.Status = market.Published
		} else {
			f.Explanation += reviewNote(v, dec.By.ID)
		}
	}
	return f, false, nil
}

// prepare sanitises evidence text once, so the prompt and the quote check see the same characters,
// keeps the items nearest the move (the newest before the cut-off, the oldest after it, half the room each),
// and gives each the id the model must cite. cutBefore reports that items before the move were left out.
func prepare(items []market.Item, cutoff time.Time) (out []market.Item, cutBefore bool) {
	var before, after []market.Item
	for _, it := range items {
		if it.Text = Sanitize(it.Text, maxItemText); it.Text == "" {
			continue
		}
		// Source and URL come from the feed too. They stay out of the prompt, but they are stored and shown.
		it.Source = Sanitize(it.Source, maxSource)
		if len(it.URL) > maxURL {
			it.URL = ""
		}
		if it.Time.After(cutoff) {
			after = append(after, it)
		} else {
			before = append(before, it)
		}
	}
	byTime := func(a, b market.Item) int { return a.Time.Compare(b.Time) }
	slices.SortStableFunc(before, byTime)
	slices.SortStableFunc(after, byTime)
	// Half the room each, and whatever one side does not need goes to the other.
	keepAfter := min(len(after), maxItems/2)
	if room := maxItems - keepAfter; len(before) > room {
		before, cutBefore = before[len(before)-room:], true
	}
	after = after[:min(len(after), maxItems-len(before))]
	out = append(before, after...)
	for i := range out {
		out[i].ID = fmt.Sprintf("E%d", i+1)
	}
	return out, cutBefore
}

// ruleSummary is the neutral sentence used when the model's summary was unusable.
func ruleSummary(d Decision) string {
	switch d.Label {
	case market.Explained:
		return "Public information consistent with the move was published before it."
	case market.Unexplained:
		return "Public information consistent with the move was found only after it. This needs review."
	}
	return "No public information consistent with the move was found. This needs review."
}
