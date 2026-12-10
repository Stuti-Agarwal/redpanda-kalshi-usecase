// Validation of an extraction against the evidence we fetched: known ids, quote is a substring of the cited item, enum values, summary present and free of forbidden words.
// Bad citations are dropped and every problem is listed for the repair prompt.
// Text is normalised for case, whitespace and unicode punctuation before matching.

package explain

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

// rawExtraction is the model's reply before we trust any of it.
type rawExtraction struct {
	Relevant []struct {
		ID       string `json:"id"`
		Quote    string `json:"quote"`
		Supports string `json:"supports"`
	} `json:"relevant"`
	Summary    string   `json:"summary"`
	Confidence *float64 `json:"confidence"`
}

// Extraction is what survived validation.
type Extraction struct {
	Supporting []market.Citation // verified citations consistent with the move
	Against    int               // verified citations pointing the other way
	Claimed    int               // citations the model made, valid or not
	Summary    string            // "" when the model's summary was unusable
	Confidence float64           // model self-report, 0..1
}

// Coverage is the share of the model's citations whose quote we could verify.
func (e Extraction) Coverage() float64 {
	if e.Claimed == 0 {
		return 0
	}
	return float64(len(e.Supporting)+e.Against) / float64(e.Claimed)
}

// The output must never read as an accusation: these words fail validation.
var forbiddenRe = regexp.MustCompile(`(?i)\b(manipulat\w*|insider\w*|fraud\w*|illegal\w*|cheat\w*|criminal\w*)`)

func forbidden(s string) bool { return forbiddenRe.MatchString(s) }

// Validate keeps what can be verified and lists every problem in words the model can act on.
func Validate(raw rawExtraction, items []market.Item) (Extraction, []string) {
	byID := make(map[string]market.Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	ext := Extraction{Claimed: len(raw.Relevant), Confidence: 0.5}
	var errs []string
	seen := map[string]bool{}
	for _, r := range raw.Relevant {
		id := strings.ToUpper(strings.Trim(strings.TrimSpace(r.ID), "[]"))
		it, ok := byID[id]
		supports := strings.ToLower(strings.TrimSpace(r.Supports))
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("id %q is not one of the evidence items", r.ID))
		case seen[id]:
			errs = append(errs, fmt.Sprintf("%s is cited more than once", id))
		case strings.TrimSpace(r.Quote) == "" || !quoteIn(r.Quote, it.Text):
			errs = append(errs, fmt.Sprintf("the quote for %s is not text copied from %s, or is shorter than %d characters", id, id, minQuote))
		case supports != "yes" && supports != "no":
			errs = append(errs, fmt.Sprintf(`"supports" for %s must be "yes" or "no"`, id))
		case supports == "no":
			seen[id] = true
			ext.Against++
		default:
			seen[id] = true
			ext.Supporting = append(ext.Supporting, market.Citation{Item: it, Quote: strings.TrimSpace(r.Quote)})
		}
	}
	summary := Sanitize(raw.Summary, maxSummary)
	switch {
	case summary == "":
		errs = append(errs, `"summary" is empty`)
	case forbidden(summary):
		errs = append(errs, `"summary" uses a forbidden word; describe only what the evidence says`)
	default:
		ext.Summary = summary
	}
	switch {
	case raw.Confidence == nil:
		errs = append(errs, `"confidence" is missing`)
	case *raw.Confidence < 0 || *raw.Confidence > 1:
		errs = append(errs, `"confidence" must be between 0 and 1`)
	default:
		ext.Confidence = *raw.Confidence
	}
	return ext, errs
}

// minQuote is the shortest quote that counts, in characters after normalisation. One word such as
// "the" appears in almost any item and would otherwise pass as grounding.
const minQuote = 12

// quoteIn reports whether quote appears in text after normalisation and is long enough to mean something.
// A quote of the whole item is always long enough.
func quoteIn(quote, text string) bool {
	q, t := normalize(quote), normalize(text)
	return q != "" && strings.Contains(t, q) && (len([]rune(q)) >= minQuote || q == t)
}

var punct = strings.NewReplacer("“", `"`, "”", `"`, "‘", "'", "’", "'", "–", "-", "—", "-", "…", "...")

// normalize makes matching tolerant of case, spacing and typographic punctuation, and of nothing else.
func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(punct.Replace(s)), " "))
}
