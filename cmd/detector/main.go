// Wires the move detector: config from env, a groupless Kafka client that starts 65 minutes back, detect.Detector, ops server.
// run() returns an error and main() maps it to an exit code; SIGTERM stops the tail loop cleanly.
// No business logic lives here.

package main
