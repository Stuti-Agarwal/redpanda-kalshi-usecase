// Confidence score from quote coverage, model self-report, evidence completeness and timestamp margin, and the three-way branch on it.
// Weights and thresholds come from config.
// A labelled heuristic.

package explain

import (
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
)

type Action int

const (
	ActPublish Action = iota
	ActVerify
	ActReview
)

// clearMargin is how far from the cut-off evidence must sit to count as clearly before or after.
const clearMargin = 5 * time.Minute

type Inputs struct {
	Coverage float64       // share of citations whose quote was verified
	Model    float64       // the model's own confidence: the least reliable input, so weighted low
	Complete bool          // every evidence source answered
	Margin   time.Duration // from Decision
}

// Score is a heuristic in 0..1, not a probability.
func Score(in Inputs, w config.Weights) float64 {
	complete, margin := 0.0, 0.5
	if in.Complete {
		complete = 1
	}
	if in.Margin >= clearMargin {
		margin = 1
	}
	return w.Coverage*in.Coverage + w.Model*in.Model + w.Complete*complete + w.Margin*margin
}

func Branch(score float64, t config.Thresholds) Action {
	switch {
	case score >= t.Publish:
		return ActPublish
	case score >= t.Verify:
		return ActVerify
	}
	return ActReview
}
