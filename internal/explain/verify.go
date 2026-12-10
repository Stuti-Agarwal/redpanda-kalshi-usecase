// Verify step: a second, narrower question about the one evidence item a label rests on.
// The model sees the market, the move and that item only, and answers yes, no or unclear, with one line of reason.
// Anything but a clean "yes" sends the finding to review; an unusable reply is not agreement.

package explain

import (
	"context"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

const maxReason = 200

// Verdict is the verify step's answer. Answer is "yes", "no" or "unclear", or "" when the reply was unusable.
type Verdict struct {
	Answer string
	Reason string // one sentence, "" when missing or unusable
}

type rawVerdict struct {
	Answer string `json:"answer"`
	Reason string `json:"reason"`
}

// Verify asks whether one evidence item supports a move in the direction it went.
// It makes exactly one call. An error is an infrastructure failure.
// shortcut: no repair loop, an unusable reply goes to review; add one if review fills with them.
func Verify(ctx context.Context, llm LLM, mv market.Move, m market.Market, it market.Item) (Verdict, error) {
	system, user, schema := verifyPrompt(mv, m, it)
	raw, err := llm.Complete(ctx, system, user, schema)
	if err != nil {
		return Verdict{}, err
	}
	r, err := ParseJSON[rawVerdict](raw)
	if err != nil || (r.Answer != "yes" && r.Answer != "no" && r.Answer != "unclear") {
		return Verdict{}, nil
	}
	// The reason is model output built from untrusted text and it is shown on the page.
	reason := Sanitize(r.Reason, maxReason)
	if forbidden(reason) {
		reason = ""
	}
	return Verdict{Answer: r.Answer, Reason: reason}, nil
}

// reviewNote is the sentence added to a finding the verify step did not confirm.
func reviewNote(v Verdict, id string) string {
	switch {
	case v.Answer == "":
		return " In the review queue: the second check on " + id + " gave no usable answer."
	case v.Reason == "":
		return " In the review queue: the second check answered \"" + v.Answer + "\" on " + id + "."
	}
	return " In the review queue: the second check answered \"" + v.Answer + "\" on " + id + ": " + v.Reason
}
