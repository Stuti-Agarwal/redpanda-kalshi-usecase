// Domain types for the input side: Trade and Move, with parsing and validation.
// MoveID is deterministic (ticker + window start) so replays produce the same id; InputHash covers the fields that decide the outcome.
// Types only: imports nothing from this module.

package market

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// TickerRe is the only shape of ticker we accept anywhere, including in URLs we build.
var TickerRe = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]{0,99}$`)

// Trade is one public trade as projected by Connect (connect/mappings/trade.blobl).
type Trade struct {
	ID        string    `json:"trade_id"`
	Ticker    string    `json:"ticker"`
	Price     float64   `json:"price"` // yes price in dollars, 0..1
	Contracts float64   `json:"contracts"`
	Time      time.Time `json:"ts"`
}

func ParseTrade(b []byte) (Trade, error) {
	var t Trade
	if err := json.Unmarshal(b, &t); err != nil {
		return t, fmt.Errorf("trade: %w", err)
	}
	switch {
	case t.ID == "":
		return t, errors.New("trade: missing trade_id")
	case !TickerRe.MatchString(t.Ticker):
		return t, fmt.Errorf("trade: bad ticker %q", t.Ticker)
	case t.Price < 0 || t.Price > 1:
		return t, fmt.Errorf("trade: price %v outside 0..1", t.Price)
	case t.Contracts <= 0:
		return t, errors.New("trade: contracts must be positive")
	case t.Time.IsZero():
		return t, errors.New("trade: missing ts")
	}
	return t, nil
}

// Move is a sharp price change in one window of one market.
type Move struct {
	ID          string    `json:"move_id"`
	Ticker      string    `json:"ticker"`
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
	PriceFrom   float64   `json:"price_from"`
	PriceTo     float64   `json:"price_to"`
	Contracts   float64   `json:"contracts"`
	Baseline    float64   `json:"baseline"` // mean contracts per window over the trailing hour
	Trades      int       `json:"trades"`
	Reason      string    `json:"reason,omitempty"` // "" for a fresh move, "recheck" for a second look
}

func MoveID(ticker string, start time.Time) string {
	return ticker + ":" + start.UTC().Format(time.RFC3339)
}

func ParseMove(b []byte) (Move, error) {
	var m Move
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("move: %w", err)
	}
	return m, m.Validate()
}

func (m Move) Validate() error {
	switch {
	case !TickerRe.MatchString(m.Ticker):
		return fmt.Errorf("move: bad ticker %q", m.Ticker)
	case m.WindowStart.IsZero() || !m.WindowEnd.After(m.WindowStart):
		return errors.New("move: bad window")
	case m.ID != MoveID(m.Ticker, m.WindowStart):
		return fmt.Errorf("move: id %q does not match ticker and window", m.ID)
	case m.PriceFrom < 0 || m.PriceFrom > 1 || m.PriceTo < 0 || m.PriceTo > 1:
		return errors.New("move: price outside 0..1")
	case m.Reason != "" && m.Reason != "recheck":
		return fmt.Errorf("move: unknown reason %q", m.Reason)
	}
	return nil
}

// Up reports whether the yes price rose.
func (m Move) Up() bool { return m.PriceTo > m.PriceFrom }

// InputHash changes when anything that could change the finding changes.
func (m Move) InputHash() string {
	h := sha256.Sum256(fmt.Appendf(nil, "%s|%.4f|%.4f|%.2f|%s", m.ID, m.PriceFrom, m.PriceTo, m.Contracts, m.Reason))
	return hex.EncodeToString(h[:8])
}
