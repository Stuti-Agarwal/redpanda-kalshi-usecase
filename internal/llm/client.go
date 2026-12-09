// Client for any OpenAI-compatible chat completions endpoint: temperature 0, JSON schema response format, bearer key when set.
// Classifies 429 and 5xx as transient and other 4xx as permanent; Ping lists models for readiness.
// No prompt knowledge.

package llm
