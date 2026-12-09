// Wires the read-only API: config, store, http.Server with timeouts, graceful shutdown.
// Serves JSON under /api and two server-rendered pages, plus /healthz /readyz /metrics.
// No business logic lives here.

package main
