// Domain types for the output side: Market, evidence Item, Citation, Finding.
// String enums Label, Status and Kind with parsers that trim, lowercase and check membership.
// Types only: imports nothing from this module.

package market

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Market is the part of a Kalshi market the worker needs. The trade feed has none of it.
type Market struct {
	Ticker    string    `json:"ticker"`
	Title     string    `json:"title"`
	Rules     string    `json:"rules"`
	CloseTime time.Time `json:"close_time"`
	Series    string    `json:"series"` // ticker prefix before the first '-'
}

// Item is one piece of fetched evidence. Time is what the source says (observed, seen or published);
// Fetched is our own clock when we got it. Neither ever comes from the model.
type Item struct {
	ID      string    `json:"id"` // E1, E2, ...
	Source  string    `json:"source"`
	URL     string    `json:"url,omitempty"`
	Time    time.Time `json:"time"`
	Fetched time.Time `json:"fetched,omitzero"`
	Text    string    `json:"text"`
	// TimeKind says what Time is. A "seen" time is when a crawler first saw the page, which can be
	// well after it was published: it can show information existed before a move, never that it did not.
	TimeKind string `json:"time_kind,omitempty"`
}

const (
	TimeObserved  = "observed"  // when the reading was taken (NWS)
	TimeSeen      = "seen"      // when the crawler first saw the article (GDELT seendate)
	TimePublished = "published" // the publisher's own release time (RSS pubDate)
)

// ErrFallbackOnly is joined to the main source's error when the fallback source was read without error.
// It lets the finding say the fallback was read and held nothing, rather than that nothing could be read.
var ErrFallbackOnly = errors.New("only the fallback source was read")

// Citation is an evidence item the model called relevant, with a quote we verified.
type Citation struct {
	Item
	Quote string `json:"quote"`
}

type (
	Label  string
	Status string
	Kind   string
)

const (
	Explained   Label = "explained"    // public information precedes the move
	Unexplained Label = "unexplained"  // public information appears only after the move
	Expected    Label = "expected"     // move close to market close; prices converge
	NeedsReview Label = "needs_review" // not enough evidence either way

	Published        Status = "published"
	Review           Status = "review"
	ExtractionFailed Status = "extraction_failed"

	Weather Kind = "weather"
	News    Kind = "news"
	None    Kind = "none"
	// Fed is chosen by rule from the ticker, never by the model: ParseKind does not accept it.
	Fed Kind = "fed"
)

func ParseLabel(s string) (Label, error) {
	switch l := Label(clean(s)); l {
	case Explained, Unexplained, Expected, NeedsReview:
		return l, nil
	}
	return "", fmt.Errorf("unknown label %q", s)
}

func ParseStatus(s string) (Status, error) {
	switch st := Status(clean(s)); st {
	case Published, Review, ExtractionFailed:
		return st, nil
	}
	return "", fmt.Errorf("unknown status %q", s)
}

func ParseKind(s string) (Kind, error) {
	switch k := Kind(clean(s)); k {
	case Weather, News, None:
		return k, nil
	}
	return "", fmt.Errorf("unknown kind %q", s)
}

func clean(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Finding is the record written to kalshi.findings and stored as the row payload.
type Finding struct {
	ID               string     `json:"finding_id"`
	Ticker           string     `json:"ticker"`
	Title            string     `json:"title"`
	Move             Move       `json:"move"`
	Kind             Kind       `json:"kind,omitempty"`
	Label            Label      `json:"label"`
	Status           Status     `json:"status"`
	Explanation      string     `json:"explanation"`
	Evidence         []Citation `json:"evidence"`
	EvidenceComplete bool       `json:"evidence_complete"`
	PublicInfoBefore bool       `json:"public_info_before_move"`
	LeadTimeSeconds  int64      `json:"lead_time_seconds"`
	Confidence       float64    `json:"confidence"`
	DecidedBy        string     `json:"decided_by"` // "rules" or "model+rules"
	ModelCalls       int        `json:"model_calls"`
	Model            string     `json:"model"`
	PromptVersion    string     `json:"prompt_version"`
	InputHash        string     `json:"input_hash"`
	Version          int64      `json:"version"` // offset of the move record; guards the upsert
	CreatedAt        time.Time  `json:"created_at"`
}
