// Tests the decision-model adapter's request shape and mapping against a fake /v1/systemone, and the route bench's counting.
// Fails if the question type, options or state change, or a chosen option stops reaching the pipeline's parsers.
// No model, no network beyond httptest.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

func TestSystemOneAsksOneChoiceQuestion(t *testing.T) {
	var options []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model, State string
			Questions    map[string]struct {
				Type, Instructions string
				Criteria           map[string]string
			}
		}
		json.NewDecoder(r.Body).Decode(&req)
		q := req.Questions["q"]
		if r.URL.Path != "/v1/systemone" || req.Model != "d" || q.Type != "choice" || q.Instructions == "" || len(q.Criteria) != 3 || !strings.Contains(req.State, "<<<TITLE") {
			t.Errorf("request: %s %+v", r.URL.Path, req)
		}
		pick := "unclear"
		if _, route := q.Criteria["weather"]; route {
			pick = "weather"
		}
		options = append(options, pick)
		fmt.Fprintf(w, `{"model":"d","answers":{"q":{"type":"choice","choice":%q,"probabilities":{},"confidence":0.9}}}`, pick)
	}))
	defer srv.Close()
	s := systemOne{url: srv.URL + "/v1/systemone", model: "d", hc: srv.Client()}
	m := market.Market{Ticker: "T", Title: "Will the high temp in NYC be >52°?"}
	v, err := explain.Verify(context.Background(), s, market.Move{Ticker: "T", PriceFrom: 0.1, PriceTo: 0.6}, m, market.Item{Text: "Station KNYC observed temperature 53.1°F"})
	if err != nil || v.Answer != "unclear" || v.Reason != "" {
		t.Fatalf("verify: %+v %v", v, err)
	}
	kind, query, calls, err := explain.Route(context.Background(), s, m)
	if err != nil || kind != market.Weather || query != m.Title || calls != 1 {
		t.Fatalf("route: %s %q %d %v", kind, query, calls, err)
	}
	// A refusal from the server is an error, not an answer.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"model 'd' not found"}`, http.StatusNotFound)
	}))
	defer bad.Close()
	if _, err := (systemOne{url: bad.URL, model: "d", hc: bad.Client()}).Complete(context.Background(), "", "u", nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("want the server's error, got %v", err)
	}
}

func TestRouteBenchCounts(t *testing.T) {
	cases := []benchCase{
		{Name: "a", Market: market.Market{Ticker: "A", Title: "a"}, Expect: expect{Route: "weather"}},
		{Name: "b", Market: market.Market{Ticker: "B", Title: "b"}, Expect: expect{Route: "news"}},
		{Name: "near close", Expect: expect{Route: ""}}, // never routed, so not counted
	}
	var out strings.Builder
	err := runRoute(context.Background(), cases, 2, []string{"m"}, func(string) explain.LLM { return alwaysWeather{} }, &out)
	if err != nil || strings.Contains(out.String(), "2/4") || !strings.Contains(out.String(), "(not scored)") || !strings.Contains(out.String(), "Only 3 rows") {
		t.Fatalf("a set under 50 rows must not be scored: %v\n%s", err, out.String())
	}
	for len(cases) < minRows {
		cases = append(cases, cases[2])
	}
	out.Reset()
	err = runRoute(context.Background(), cases, 2, []string{"m"}, func(string) explain.LLM { return alwaysWeather{} }, &out)
	if err != nil || !strings.Contains(out.String(), "2/4") || !strings.Contains(out.String(), "Rows: 2 of the set's 50 reach the route step.") || strings.Contains(out.String(), "Only ") || !strings.Contains(out.String(), "b | want news, got weather,weather") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

type alwaysWeather struct{}

func (alwaysWeather) Complete(context.Context, string, string, []byte) (string, error) {
	return `{"kind":"weather","query":"q","confidence":1}`, nil
}
