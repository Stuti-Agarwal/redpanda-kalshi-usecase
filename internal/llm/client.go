// Client for any OpenAI-compatible chat completions endpoint: temperature 0, JSON schema response format, bearer key when set.
// Only 400 and 422 are permanent; every other failure is transient so the breaker can hold the backlog; Ping lists models for readiness.
// No prompt knowledge.

package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

const maxResponse = 1 << 20 // a completion larger than 1 MB is not an answer to these prompts

type Client struct {
	cfg     config.LLM
	hc      *http.Client
	breaker *Breaker // optional
}

// New builds a client. hc must carry a timeout; breaker may be nil.
func New(cfg config.LLM, hc *http.Client, breaker *Breaker) *Client {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &Client{cfg: cfg, hc: hc, breaker: breaker}
}

type chatRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	Temperature     float64       `json:"temperature"`
	Stream          bool          `json:"stream"`
	ResponseFormat  any           `json:"response_format,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	MaxTokens       int           `json:"max_tokens,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Complete sends one system and one user message and returns the reply text.
// The schema is a hint to the server; the caller still validates the reply.
func (c *Client) Complete(ctx context.Context, system, user string, schema []byte) (string, error) {
	out, err := c.complete(ctx, system, user, schema)
	if c.breaker != nil {
		c.breaker.Record(err)
	}
	return out, err
}

func (c *Client) complete(ctx context.Context, system, user string, schema []byte) (string, error) {
	req := chatRequest{
		Model:           c.cfg.Model,
		Messages:        []chatMessage{{"system", system}, {"user", user}},
		ReasoningEffort: c.cfg.ReasoningEffort,
		MaxTokens:       c.cfg.MaxTokens,
	}
	if len(schema) > 0 {
		req.ResponseFormat = map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "reply", "strict": true, "schema": json.RawMessage(schema)},
		}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return "", retry.Permanent(fmt.Errorf("llm: encode request: %w", err))
	}
	resp, err := c.do(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return "", err
	}
	var out struct {
		Choices []struct {
			Message chatMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(resp, &out); err != nil || len(out.Choices) == 0 {
		return "", errors.New("llm: reply has no choices") // transient: a proxy or a loading model can do this
	}
	return out.Choices[0].Message.Content, nil
}

// Ping lists models: cheap, and it fails when the server is down or the key is wrong.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/models", nil)
	return err
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("llm: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("llm: %w", err) // network errors and timeouts are transient
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return nil, fmt.Errorf("llm: read reply: %w", err)
	}
	if err := classify(resp.StatusCode); err != nil {
		return nil, err // the body may echo the prompt: do not put it in the error
	}
	return b, nil
}

// classify maps an HTTP status to nil, a transient error or a permanent one.
func classify(status int) error {
	switch {
	case status < 300:
		return nil
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		// Our request is wrong for this record; sending it again cannot help.
		return retry.Permanent(fmt.Errorf("llm: status %d", status))
	default:
		// 429 and 5xx, but also 401, 403 and 404: a missing key or a model that is still
		// being pulled is the operator's to fix. The breaker should open and the moves
		// should wait in the topic, not be dead-lettered one by one.
		return fmt.Errorf("llm: status %d", status)
	}
}
