// Operational HTTP server: /healthz (process up), /readyz (calls the supplied check), /metrics (Prometheus).
// Shuts down when the context ends.
// Shared by detector, worker and api.

package ops
