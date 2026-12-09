// Groupless read loop for the detector: handle a batch, produce the results, wait for the acks, repeat.
// No commits: a restart replays from the configured start time and downstream ids are deterministic.
// Returns on context cancel or a produce failure.

package kafka
