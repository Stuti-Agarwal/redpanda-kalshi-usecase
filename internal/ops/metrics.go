// Prometheus counters and histograms shared by the binaries: records handled, moves emitted, late trades, model calls and seconds, repairs, findings by label and status, DLQ writes, breaker state.
// One constructor taking a registry so tests stay isolated.
// No global state.

package ops
