// Fake-client tests: DLQ after the retry cap with metadata, commit only after the produce ack, nothing handled while paused.
// Fails if delivery order regresses.
// No broker.

package kafka
