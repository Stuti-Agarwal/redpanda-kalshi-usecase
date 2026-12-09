// Glue between Kafka records and the pipeline: parse the move, run it with version = record offset, encode the finding keyed by finding id.
// A move that cannot be parsed is a permanent error (straight to the DLQ).
// Counts outcomes in metrics.

package worker
