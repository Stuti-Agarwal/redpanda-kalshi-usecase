// Circuit breaker: opens after N consecutive transient failures, half-opens after a cooldown.
// The worker pauses consumption while it is open so the backlog stays in Redpanda.
// Mutex and a clock function, nothing else.

package llm
