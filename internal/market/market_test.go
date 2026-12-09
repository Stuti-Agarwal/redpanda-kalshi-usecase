// Tests for parsing and validation of trades and moves, the stability of MoveID and InputHash, and the enum parsers.
// Fails if a malformed record is accepted or an unknown label passes.
// Table-driven.

package market

import (
	"testing"
	"time"
)

func TestParseTrade(t *testing.T) {
	ok := `{"trade_id":"a","ticker":"KXHIGHNY-26DEC08-T52","price":0.06,"contracts":235,"ts":"2026-11-03T00:31:28.524386Z"}`
	tr, err := ParseTrade([]byte(ok))
	if err != nil || tr.Price != 0.06 || tr.Contracts != 235 || tr.Time.IsZero() {
		t.Fatalf("good trade: %+v %v", tr, err)
	}
	for name, bad := range map[string]string{
		"not json":    `nope`,
		"no id":       `{"ticker":"A","price":0.5,"contracts":1,"ts":"2026-11-03T00:31:28Z"}`,
		"bad ticker":  `{"trade_id":"a","ticker":"../etc","price":0.5,"contracts":1,"ts":"2026-11-03T00:31:28Z"}`,
		"price > 1":   `{"trade_id":"a","ticker":"A","price":6,"contracts":1,"ts":"2026-11-03T00:31:28Z"}`,
		"no contract": `{"trade_id":"a","ticker":"A","price":0.5,"contracts":0,"ts":"2026-11-03T00:31:28Z"}`,
		"no time":     `{"trade_id":"a","ticker":"A","price":0.5,"contracts":1}`,
	} {
		if _, err := ParseTrade([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMoveValidateAndHash(t *testing.T) {
	start := time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	m := Move{Ticker: "KXHIGHNY-26DEC08-T52", WindowStart: start, WindowEnd: start.Add(5 * time.Minute), PriceFrom: .12, PriceTo: .61, Contracts: 4210}
	m.ID = MoveID(m.Ticker, start)
	if m.ID != "KXHIGHNY-26DEC08-T52:2026-12-08T19:00:00Z" {
		t.Fatalf("id %s", m.ID)
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	h := m.InputHash()
	if h != m.InputHash() {
		t.Fatal("hash not stable")
	}
	re := m
	re.Reason = "recheck"
	if re.InputHash() == h {
		t.Fatal("recheck must change the hash, or the seen-check would skip it")
	}
	bad := m
	bad.ID = "other"
	if bad.Validate() == nil {
		t.Fatal("mismatched id accepted")
	}
	bad = m
	bad.Reason = "because"
	if bad.Validate() == nil {
		t.Fatal("unknown reason accepted")
	}
}

func TestEnums(t *testing.T) {
	if l, err := ParseLabel("  Explained\n"); err != nil || l != Explained {
		t.Fatalf("%v %v", l, err)
	}
	if _, err := ParseLabel("manipulation"); err == nil {
		t.Fatal("label outside the enum accepted")
	}
	if k, err := ParseKind("WEATHER"); err != nil || k != Weather {
		t.Fatalf("%v %v", k, err)
	}
	if _, err := ParseKind("sports"); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err := ParseStatus("done"); err == nil {
		t.Fatal("unknown status accepted")
	}
}
