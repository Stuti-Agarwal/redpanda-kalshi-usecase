// At-least-once group consumer: one goroutine per partition, handler under the retry policy, outputs produced and acked before the offset is committed.
// A record that still fails goes to the DLQ topic; while paused nothing is polled.
// Commits finished work on revoke and shutdown.

package kafka
