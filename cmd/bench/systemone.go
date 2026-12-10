// Bench-only adapter for Ollama's /v1/systemone endpoint, which decision models (d3, pplx-decider-flash) answer instead of chat.
// It turns the route and verify prompts into one "choice" question each and turns the chosen option back into the JSON the pipeline parses.
// Measurement only: the worker does not use it. Such a model writes no text, so there is no reason string and no news query.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type systemOne struct {
	url   string // .../v1/systemone
	model string
	hc    *http.Client
}

// The options are the answers the chat prompts define, in the same words.
var (
	verifyChoice = map[string]any{"type": "choice",
		"instructions": "The state holds a prediction market, a price move and ONE piece of public evidence between <<<ITEM and >>>. Does this evidence, on its own, point the same way as the move? Compare any number in the evidence with the number in the market first.",
		"criteria": map[string]string{
			"yes":     "The evidence makes the Yes outcome more likely and the move was UP, or less likely and the move was DOWN.",
			"no":      "The evidence points the other way.",
			"unclear": "The evidence is about something else, or it does not say enough to tell.",
		}}
	routeChoice = map[string]any{"type": "choice",
		"instructions": "The state holds a prediction market. Where should one look for public information about it?",
		"criteria": map[string]string{
			"weather": "The market settles on a measured temperature or other weather reading at a place.",
			"news":    "The outcome depends on events that news outlets report.",
			"none":    "No public report could bear on the outcome, for example a market on a price a few minutes ahead.",
		}}
)

// Complete ignores the system prompt (the question's instructions carry it) and tells route from verify by the reply schema.
func (s systemOne) Complete(ctx context.Context, _, user string, schema []byte) (string, error) {
	q, reply := verifyChoice, `{"answer":%q,"reason":""}`
	if bytes.Contains(schema, []byte(`"kind"`)) {
		q, reply = routeChoice, `{"kind":%q,"query":"","confidence":1}`
	}
	body, err := json.Marshal(map[string]any{"model": s.model, "state": user, "questions": map[string]any{"q": q}})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("systemone: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Answers map[string]struct {
			Choice string `json:"choice"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("systemone: %w", err)
	}
	return fmt.Sprintf(reply, out.Answers["q"].Choice), nil
}
