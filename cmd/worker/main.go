// Wires the LLM worker: config, evidence client, LLM client + breaker, store (seen-check), explain.Pipeline, Kafka consumer, ops server.
// Readiness reports broker, database and model reachability; SIGTERM finishes in-flight records, commits, then exits.
// No business logic lives here.

package main

func main() {} // wired in the AI-code phase
