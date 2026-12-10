// Where a rule can tell whether an item supports a move, the rule decides and the model's "supports" is overruled.
// One rule so far: a temperature reading against the threshold in a weather market's title.
// Everything else stays the model's judgement, and the detail page says so.

package explain

import (
	"regexp"
	"strconv"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

var (
	thresholdRe = regexp.MustCompile(`([<>])\s*(-?\d+(?:\.\d+)?)\s*°`)  // "... be >52° on ..."
	readingRe   = regexp.MustCompile(`temperature (-?\d+(?:\.\d+)?)°F`) // the text internal/evidence writes
)

// contradicts reports that a reading cannot support the move, by arithmetic:
//   - the price went up, so Yes became more likely, yet the reading is on the No side of the line;
//   - the price went down, yet the reading already settles Yes.
//
// It is false whenever the title or the item does not parse: then there is no rule and the model's answer stands.
// shortcut: knows "high above" and "low below" titles only, add the other shapes as weather series are added.
func contradicts(mv market.Move, m market.Market, it market.Item) bool {
	th := thresholdRe.FindStringSubmatch(m.Title)
	rd := readingRe.FindStringSubmatch(it.Text)
	if th == nil || rd == nil {
		return false
	}
	line, err1 := strconv.ParseFloat(th[2], 64)
	got, err2 := strconv.ParseFloat(rd[1], 64)
	if err1 != nil || err2 != nil {
		return false
	}
	yes := got > line
	if th[1] == "<" {
		yes = got < line
	}
	return mv.Up() != yes
}

// overrule drops supporting citations the rule contradicts. They still count as claimed, so coverage falls.
func overrule(ext Extraction, mv market.Move, m market.Market) Extraction {
	kept := ext.Supporting[:0:0]
	for _, c := range ext.Supporting {
		if !contradicts(mv, m, c.Item) {
			kept = append(kept, c)
		}
	}
	ext.Supporting = kept
	return ext
}
