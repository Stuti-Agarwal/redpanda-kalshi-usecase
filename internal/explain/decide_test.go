// The before/after table including tolerance and incomplete evidence, and the confidence branch at its boundaries.
// Fails if the decision rule or thresholds shift.
// Table-driven.

package explain

import (
	"math"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

var (
	ws      = time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	testMv  = market.Move{ID: market.MoveID("KXHIGHNY-26DEC08-T52", ws), Ticker: "KXHIGHNY-26DEC08-T52", WindowStart: ws, WindowEnd: ws.Add(5 * time.Minute), PriceFrom: 0.12, PriceTo: 0.61, Contracts: 4210}
	weights = config.Weights{Coverage: 0.4, Model: 0.2, Complete: 0.2, Margin: 0.2}
	thresh  = config.Thresholds{Publish: 0.8, Verify: 0.5}
)

func at(offset time.Duration) market.Citation {
	return market.Citation{Item: market.Item{Time: ws.Add(offset)}}
}

func TestDecide(t *testing.T) {
	min := time.Minute
	cases := []struct {
		name     string
		cites    []market.Citation
		complete bool
		tol      time.Duration
		want     market.Label
		before   bool
		lead     time.Duration
	}{
		{"10 min before", []market.Citation{at(-10 * min)}, true, 0, market.Explained, true, 10 * min},
		{"10 min after", []market.Citation{at(10 * min)}, true, 0, market.Unexplained, false, 0},
		{"none", nil, true, 0, market.NeedsReview, false, 0},
		{"before and after: before wins, closest sets the lead", []market.Citation{at(-60 * min), at(-9 * min), at(20 * min)}, true, 0, market.Explained, true, 9 * min},
		{"exactly at the window start counts as before", []market.Citation{at(0)}, true, 0, market.Explained, true, 0},
		{"one second after is after", []market.Citation{at(time.Second)}, true, 0, market.Unexplained, false, 0},
		{"inside the tolerance counts as before", []market.Citation{at(10 * min)}, true, 15 * min, market.Explained, true, 0},
		{"past the tolerance is after", []market.Citation{at(16 * min)}, true, 15 * min, market.Unexplained, false, 0},
		{"after, but a source failed: never unexplained", []market.Citation{at(10 * min)}, false, 0, market.NeedsReview, false, 0},
		{"before, though a source failed: still explained", []market.Citation{at(-10 * min)}, false, 0, market.Explained, true, 10 * min},
		{"nothing and a source failed", nil, false, 0, market.NeedsReview, false, 0},
	}
	// GDELT gives the time its crawler first saw an article. Seen after the move does not show it was
	// published after the move, so it cannot make a move unexplained; seen before still explains.
	seen := func(offset time.Duration) market.Citation {
		c := at(offset)
		c.TimeKind = market.TimeSeen
		return c
	}
	cases = append(cases, []struct {
		name     string
		cites    []market.Citation
		complete bool
		tol      time.Duration
		want     market.Label
		before   bool
		lead     time.Duration
	}{
		{"only seen after: not proof of absence", []market.Citation{seen(30 * min)}, true, 15 * min, market.NeedsReview, false, 0},
		{"seen before: explained", []market.Citation{seen(-30 * min)}, true, 15 * min, market.Explained, true, 30 * min},
		{"seen after, and an observation after: the observation decides", []market.Citation{seen(30 * min), at(40 * min)}, true, 0, market.Unexplained, false, 0},
	}...)
	for _, c := range cases {
		d := Decide(testMv, c.cites, c.complete, c.tol)
		if d.Label != c.want || d.Before != c.before || d.Lead != c.lead {
			t.Errorf("%s: got %+v", c.name, d)
		}
	}
	if tolerance(market.News) != 15*time.Minute || tolerance(market.Weather) != 0 {
		t.Error("tolerances changed")
	}
}

func TestBranchBoundaries(t *testing.T) {
	for score, want := range map[float64]Action{0.49: ActReview, 0.50: ActVerify, 0.79: ActVerify, 0.80: ActPublish, 0: ActReview, 1: ActPublish} {
		if got := Branch(score, thresh); got != want {
			t.Errorf("score %.2f: got %v want %v", score, got, want)
		}
	}
}

func TestScore(t *testing.T) {
	for name, c := range map[string]struct {
		in   Inputs
		want float64
	}{
		"everything good":               {Inputs{1, 1, true, time.Hour}, 1.0},
		"model unsure, rest good":       {Inputs{1, 0.5, true, time.Hour}, 0.9},
		"half the quotes failed":        {Inputs{0.5, 1, true, time.Hour}, 0.8},
		"a source failed":               {Inputs{1, 1, false, time.Hour}, 0.8},
		"evidence close to the cut-off": {Inputs{1, 1, true, time.Minute}, 0.9},
		"only the model is confident":   {Inputs{0, 1, false, 0}, 0.3},
	} {
		if got := Score(c.in, weights); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: got %.3f want %.3f", name, got, c.want)
		}
	}
}
