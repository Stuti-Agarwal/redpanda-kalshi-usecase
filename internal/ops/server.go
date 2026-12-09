// Operational HTTP server: /healthz (process up), /readyz (calls the supplied check), /metrics (Prometheus).
// Shuts down when the context ends.
// Shared by detector, worker and api.

package ops

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Mount adds the three operational routes to mux.
func Mount(mux *http.ServeMux, ready func(context.Context) error, reg *prometheus.Registry) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := ready(ctx); err != nil {
			http.Error(w, "not ready: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ready\n"))
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
}

// Serve runs h on addr until ctx ends, then drains for up to 10 s.
func Serve(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{
		Addr: addr, Handler: h,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// HealthcheckArg runs the container healthcheck when the binary is started as "<binary> healthcheck"
// and exits. The image is distroless, so there is no shell or curl to do it.
func HealthcheckArg(addr string) {
	if len(os.Args) < 2 || os.Args[1] != "healthcheck" {
		return
	}
	_, port, err := net.SplitHostPort(addr)
	if err == nil {
		var resp *http.Response
		if resp, err = (&http.Client{Timeout: 2 * time.Second}).Get("http://127.0.0.1:" + port + "/healthz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				os.Exit(0)
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
	}
	fmt.Fprintln(os.Stderr, "unhealthy:", err)
	os.Exit(1)
}
