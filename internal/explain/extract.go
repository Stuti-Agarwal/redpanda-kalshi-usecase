// Extraction step: the model cites evidence ids with quotes and writes a summary; invalid output is retried at most twice with the errors appended.
// Returns ErrInvalidOutput when the cap is reached.
// The evidence order can be reversed for the verify pass.

package explain

import (
	"context"
	"errors"
	"strings"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

// ErrInvalidOutput means the model never produced a usable JSON object. It is a
// content failure, not an infrastructure one: the move goes to review, not the DLQ.
var ErrInvalidOutput = errors.New("model output invalid after retries")

const maxRepairs = 2

// extract runs the repair loop. It returns the best extraction and the number of model calls.
// If every reply was unparseable it returns ErrInvalidOutput. A reply that parsed but had
// problems left after the last retry is still returned: bad citations are already dropped
// and an unusable summary is empty, so the caller can go on with what was verified.
func (p *Pipeline) extract(ctx context.Context, llm LLM, mv market.Move, m market.Market, items []market.Item, reversed bool) (Extraction, int, error) {
	system, user, schema := extractPrompt(mv, m, items, reversed)
	var (
		best   Extraction
		parsed bool
		calls  int
	)
	prompt := user
	for calls = 0; calls < 1+maxRepairs; {
		raw, err := llm.Complete(ctx, system, prompt, schema)
		calls++
		if err != nil {
			return Extraction{}, calls, err
		}
		var errs []string
		r, perr := ParseJSON[rawExtraction](raw)
		if perr != nil {
			errs = []string{perr.Error()}
		} else {
			best, errs = Validate(r, items)
			parsed = true
			if len(errs) == 0 {
				return best, calls, nil
			}
		}
		prompt = user + repair(errs)
	}
	if !parsed {
		return Extraction{}, calls, ErrInvalidOutput
	}
	return best, calls, nil
}

// repair tells the model exactly what was wrong with its last reply.
func repair(errs []string) string {
	if len(errs) == 0 {
		return ""
	}
	return "\n\nYour last reply was rejected:\n- " + strings.Join(errs, "\n- ") + "\nReply again with the corrected JSON object only."
}
