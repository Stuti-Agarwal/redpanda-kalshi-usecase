// httptest-backed tests for request shape, status classing and the breaker's open, cooldown and close transitions.
// Fails if error classing or the breaker breaks.
// No real model.

package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

func TestCompleteSendsTheRequestAndReturnsContent(t *testing.T) {
	var efforts, maxTokens []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		msgs := req["messages"].([]any)
		rf := req["response_format"].(map[string]any)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer k" || req["model"] != "m" ||
			req["temperature"] != 0.0 || req["stream"] != false || len(msgs) != 2 || rf["type"] != "json_schema" {
			t.Errorf("request: %s %v", r.URL.Path, req)
		}
		efforts = append(efforts, req["reasoning_effort"])
		maxTokens = append(maxTokens, req["max_tokens"])
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{\"kind\":\"news\"}"}}]}`)
	}))
	defer srv.Close()
	c := New(config.LLM{BaseURL: srv.URL + "/v1/", Model: "m", APIKey: "k"}, srv.Client(), nil)
	out, err := c.Complete(context.Background(), "sys", "user", []byte(`{"type":"object"}`))
	if err != nil || out != `{"kind":"news"}` {
		t.Fatalf("%q %v", out, err)
	}
	// reasoning_effort is sent only when configured: not every server accepts the field.
	New(config.LLM{BaseURL: srv.URL + "/v1/", Model: "m", APIKey: "k", ReasoningEffort: "none", MaxTokens: 1500}, srv.Client(), nil).Complete(context.Background(), "sys", "user", []byte(`{"type":"object"}`))
	if len(maxTokens) != 2 || maxTokens[0] != nil || maxTokens[1] != 1500.0 {
		t.Fatalf("max_tokens per call: %v", maxTokens)
	}
	if len(efforts) != 2 || efforts[0] != nil || efforts[1] != "none" {
		t.Fatalf("reasoning_effort per call: %v", efforts)
	}
}

func TestStatusClassing(t *testing.T) {
	status := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, `{"error":"the prompt was: SECRET PROMPT TEXT"}`)
	}))
	defer srv.Close()
	b := NewBreaker(100, time.Minute)
	c := New(config.LLM{BaseURL: srv.URL, Model: "m"}, srv.Client(), b)
	// 400 and 422 are our fault for this record. Everything else (including a model that is not
	// pulled yet, 404, or a wrong key, 401) must pause the worker, not dead-letter the move.
	for code, permanent := range map[int]bool{400: true, 422: true, 401: false, 404: false, 429: false, 500: false, 503: false} {
		status = code
		_, err := c.Complete(context.Background(), "s", "u", nil)
		if err == nil || retry.IsPermanent(err) != permanent {
			t.Errorf("status %d: permanent=%v err=%v", code, retry.IsPermanent(err), err)
		}
		if err != nil && len(err.Error()) > 40 {
			t.Errorf("status %d: the error carries the response body: %v", code, err)
		}
	}
	if b.failures != 5 {
		t.Errorf("breaker saw %d transient failures, want 5 (permanent ones do not count)", b.failures)
	}
	srv.Close()
	if _, err := c.Complete(context.Background(), "s", "u", nil); err == nil || retry.IsPermanent(err) {
		t.Errorf("server down must be transient: %v", err)
	}
	if err := c.Ping(context.Background()); err == nil {
		t.Error("ping to a dead server succeeded")
	}
}

func TestEmptyChoicesIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"choices":[]}`) }))
	defer srv.Close()
	if _, err := New(config.LLM{BaseURL: srv.URL}, srv.Client(), nil).Complete(context.Background(), "s", "u", nil); err == nil {
		t.Fatal("empty reply accepted")
	}
}

func TestBreaker(t *testing.T) {
	now := time.Unix(0, 0)
	b := NewBreaker(3, 30*time.Second)
	b.now = func() time.Time { return now }
	down := errors.New("down")

	b.Record(down)
	b.Record(down)
	if b.Open() {
		t.Fatal("opened before the threshold")
	}
	b.Record(nil) // a success resets the count: failures must be consecutive
	b.Record(down)
	b.Record(down)
	if b.Open() {
		t.Fatal("non-consecutive failures opened the breaker")
	}
	b.Record(retry.Permanent(errors.New("bad request")))
	if b.Open() {
		t.Fatal("a permanent error counted against the server")
	}
	b.Record(down)
	if !b.Open() {
		t.Fatal("did not open at the threshold")
	}
	now = now.Add(29 * time.Second)
	if !b.Open() {
		t.Fatal("closed before the cooldown")
	}
	now = now.Add(2 * time.Second)
	if b.Open() {
		t.Fatal("did not half-open after the cooldown")
	}
	b.Record(down) // the probe failed: open again at once
	if !b.Open() {
		t.Fatal("a failed probe did not re-open the breaker")
	}
	now = now.Add(31 * time.Second)
	b.Record(nil) // the probe succeeded
	if b.Open() {
		t.Fatal("did not close after a successful probe")
	}
}

func TestVerifierGetsItsOwnReasoningEffort(t *testing.T) {
	// From env to the wire: a main model with thinking off and a verifier with thinking on.
	efforts := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		efforts[req["model"].(string)] = req["reasoning_effort"]
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{}"}}]}`)
	}))
	defer srv.Close()
	env := map[string]string{"DATABASE_URL": "postgres://u:p@db:5432/x", "LLM_BASE_URL": srv.URL + "/v1",
		"VERIFY_MODEL": "checker", "VERIFY_REASONING_EFFORT": "medium"}
	load := func() config.Worker {
		cfg, err := config.LoadWorker(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		New(cfg.LLM, srv.Client(), nil).Complete(context.Background(), "s", "u", []byte(`{}`))
		New(cfg.Verify, srv.Client(), nil).Complete(context.Background(), "s", "u", []byte(`{}`))
		return cfg
	}
	load()
	if efforts[config.DefaultModel] != "none" || efforts["checker"] != "medium" {
		t.Fatalf("reasoning_effort by model: %v", efforts)
	}
	// Unset, the verifier takes the main model's setting, as before.
	delete(env, "VERIFY_REASONING_EFFORT")
	env["LLM_REASONING_EFFORT"] = "low"
	load()
	if efforts[config.DefaultModel] != "low" || efforts["checker"] != "low" {
		t.Fatalf("inherited reasoning_effort: %v", efforts)
	}
	env["VERIFY_REASONING_EFFORT"] = "loud"
	if _, err := config.LoadWorker(func(k string) string { return env[k] }); err == nil {
		t.Fatal("an unknown VERIFY_REASONING_EFFORT was accepted")
	}
}
