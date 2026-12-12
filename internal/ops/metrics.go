// Prometheus counters and histograms shared by the binaries: records handled, moves emitted, late trades, model calls and seconds, repairs, findings by label and status, DLQ writes, breaker state.
// One constructor taking a registry so tests stay isolated.
// No global state.

package ops

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	Records      *prometheus.CounterVec // result: ok | dlq per record, plus skipped for seen-check skips (also counted as ok)| skipped | dlq | error
	Moves        prometheus.Counter
	LateTrades   prometheus.Counter
	BadTrades    prometheus.Counter
	Findings     *prometheus.CounterVec // label, status
	ModelCalls   prometheus.Counter
	HandleSecond prometheus.Histogram
	BreakerOpen  prometheus.Gauge
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Records:      prometheus.NewCounterVec(prometheus.CounterOpts{Name: "records_total", Help: "Records handled, by result."}, []string{"result"}),
		Moves:        prometheus.NewCounter(prometheus.CounterOpts{Name: "moves_emitted_total", Help: "Moves emitted by the detector."}),
		LateTrades:   prometheus.NewCounter(prometheus.CounterOpts{Name: "late_trades_total", Help: "Trades older than their ticker's open window, dropped."}),
		BadTrades:    prometheus.NewCounter(prometheus.CounterOpts{Name: "bad_trades_total", Help: "Trades that failed validation."}),
		Findings:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "findings_total", Help: "Findings produced, by label and status."}, []string{"label", "status"}),
		ModelCalls:   prometheus.NewCounter(prometheus.CounterOpts{Name: "model_calls_total", Help: "Model calls made for produced findings."}),
		HandleSecond: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "handle_seconds", Help: "Time to handle one record.", Buckets: prometheus.ExponentialBuckets(0.05, 2, 12)}),
		BreakerOpen:  prometheus.NewGauge(prometheus.GaugeOpts{Name: "breaker_open", Help: "1 while the model circuit breaker is open."}),
	}
	reg.MustRegister(m.Records, m.Moves, m.LateTrades, m.BadTrades, m.Findings, m.ModelCalls, m.HandleSecond, m.BreakerOpen)
	return m
}

// The three methods below are what internal/worker counts; they keep Prometheus types out of it.

func (m *Metrics) Skipped() { m.Records.WithLabelValues("skipped").Inc() }

func (m *Metrics) Finding(label, status string, modelCalls int) {
	m.Findings.WithLabelValues(label, status).Inc()
	m.ModelCalls.Add(float64(modelCalls))
}

func (m *Metrics) Handled(d time.Duration) { m.HandleSecond.Observe(d.Seconds()) }
