// Every setting the binaries read from the environment, with defaults, loaded and validated at startup.
// A missing or malformed value fails fast with the variable name; Redacted() returns a copy that is safe to log.
// LLM_MODEL has no default on purpose.

package config

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"
)

type Kafka struct {
	Brokers string // comma separated
}

type Detector struct {
	Kafka        Kafka
	OpsAddr      string
	LogLevel     string
	TradesTopic  string
	MovesTopic   string
	Lookback     time.Duration // how far back to read trades on start
	Window       time.Duration
	Grace        time.Duration
	MinDelta     float64
	MinContracts float64
	VolumeMult   float64
	IdleEvict    time.Duration
}

type LLM struct {
	BaseURL string
	Model   string
	APIKey  string
	Timeout time.Duration
	// ReasoningEffort is sent as reasoning_effort when set. "none" stops a thinking model
	// from spending its whole token budget on reasoning and returning empty content.
	ReasoningEffort string
	// MaxTokens caps one reply. The largest valid reply (30 citations and a summary) is well under it;
	// without a cap a model that rambles runs until the timeout.
	MaxTokens int
}

type Sources struct {
	KalshiURL string
	NWSURL    string
	GDELTURL  string
	FedURL    string // FOMC statement pages, read for Fed decision markets
	UserAgent string
	RSSURL    string // news fallback when GDELT fails: one RSS 2.0 feed, filtered locally by the query words
	Stations  string // path to seed/stations.json
	Timeout   time.Duration
}

type Thresholds struct{ Publish, Verify float64 }

type Weights struct{ Coverage, Model, Complete, Margin float64 }

type Worker struct {
	Kafka           Kafka
	OpsAddr         string
	LogLevel        string
	MovesTopic      string
	FindingsTopic   string
	DLQTopic        string
	GroupID         string
	DatabaseURL     string
	LLM             LLM
	Verify          LLM // defaults to LLM
	Sources         Sources
	Thresholds      Thresholds
	Weights         Weights
	NearClose       time.Duration
	NearCloseReview float64
	Attempts        int
	BreakerAfter    int
	BreakerWait     time.Duration
}

type API struct {
	Addr        string // public: JSON and pages only
	OpsAddr     string // internal: /healthz /readyz /metrics
	LogLevel    string
	DatabaseURL string
}

// env reads variables and collects every problem, so one start-up shows all of them.
type env struct {
	get  func(string) string
	errs []error
}

func (e *env) str(key, def string) string {
	if v := e.get(key); v != "" {
		return v
	}
	if def == "" {
		e.errs = append(e.errs, fmt.Errorf("%s is required", key))
	}
	return def
}

func (e *env) opt(key string) string { return e.get(key) }

func parse[T any](e *env, key string, def T, f func(string) (T, error)) T {
	v := e.get(key)
	if v == "" {
		return def
	}
	out, err := f(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s=%q: %w", key, v, err))
		return def
	}
	return out
}

func (e *env) float(key string, def float64) float64 {
	return parse(e, key, def, func(s string) (float64, error) { return strconv.ParseFloat(s, 64) })
}
func (e *env) integer(key string, def int) int { return parse(e, key, def, strconv.Atoi) }
func (e *env) duration(key string, def time.Duration) time.Duration {
	return parse(e, key, def, time.ParseDuration)
}

func (e *env) url(key, def string) string {
	v := e.str(key, def)
	if u, err := url.Parse(v); v != "" && (err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https")) {
		e.errs = append(e.errs, fmt.Errorf("%s=%q: not an http(s) URL", key, v))
	}
	return v
}

func (e *env) check(ok bool, msg string) {
	if !ok {
		e.errs = append(e.errs, errors.New(msg))
	}
}

// DetectBaseline is the trailing span the detector averages volume over, in whole windows, so a window must fit in it.
const DetectBaseline = time.Hour

func LoadDetector(getenv func(string) string) (Detector, error) {
	e := &env{get: getenv}
	c := Detector{
		Kafka:        Kafka{Brokers: e.str("KAFKA_BROKERS", "redpanda:9092")},
		OpsAddr:      e.str("OPS_ADDR", ":9090"),
		LogLevel:     e.str("LOG_LEVEL", "info"),
		TradesTopic:  e.str("TRADES_TOPIC", "kalshi.trades"),
		MovesTopic:   e.str("MOVES_TOPIC", "kalshi.moves"),
		Lookback:     e.duration("DETECT_LOOKBACK", 65*time.Minute),
		Window:       e.duration("DETECT_WINDOW", 5*time.Minute),
		Grace:        e.duration("DETECT_GRACE", 30*time.Second),
		MinDelta:     e.float("DETECT_MIN_DELTA", 0.15),
		MinContracts: e.float("DETECT_MIN_CONTRACTS", 200),
		VolumeMult:   e.float("DETECT_VOLUME_MULT", 4),
		IdleEvict:    e.duration("DETECT_IDLE_EVICT", 2*time.Hour),
	}
	e.check(c.Window > 0 && c.Window <= DetectBaseline, "DETECT_WINDOW must be positive and at most one hour, the baseline span")
	e.check(c.MinDelta > 0 && c.MinDelta <= 1, "DETECT_MIN_DELTA must be in (0,1]")
	e.check(c.Lookback >= c.Window, "DETECT_LOOKBACK must be at least one window")
	return c, errors.Join(e.errs...)
}

func LoadWorker(getenv func(string) string) (Worker, error) {
	e := &env{get: getenv}
	c := Worker{
		Kafka:         Kafka{Brokers: e.str("KAFKA_BROKERS", "redpanda:9092")},
		OpsAddr:       e.str("OPS_ADDR", ":9090"),
		LogLevel:      e.str("LOG_LEVEL", "info"),
		MovesTopic:    e.str("MOVES_TOPIC", "kalshi.moves"),
		FindingsTopic: e.str("FINDINGS_TOPIC", "kalshi.findings"),
		DLQTopic:      e.str("DLQ_TOPIC", "kalshi.dlq"),
		GroupID:       e.str("GROUP_ID", "explainer"),
		DatabaseURL:   e.str("DATABASE_URL", ""),
		LLM: LLM{
			BaseURL:         e.url("LLM_BASE_URL", "http://ollama:11434/v1"),
			Model:           e.str("LLM_MODEL", DefaultModel),
			APIKey:          e.opt("LLM_API_KEY"),
			Timeout:         e.duration("LLM_TIMEOUT", 120*time.Second),
			ReasoningEffort: e.opt("LLM_REASONING_EFFORT"),
			MaxTokens:       e.integer("LLM_MAX_TOKENS", 1500),
		},
		Sources: Sources{
			KalshiURL: e.url("KALSHI_BASE_URL", "https://external-api.kalshi.com/trade-api/v2"),
			NWSURL:    e.url("NWS_BASE_URL", "https://api.weather.gov"),
			GDELTURL:  e.url("GDELT_BASE_URL", "https://api.gdeltproject.org"),
			FedURL:    e.url("FED_BASE_URL", "https://www.federalreserve.gov"),
			RSSURL:    e.url("NEWS_RSS_URL", "https://www.federalreserve.gov/feeds/press_all.xml"),
			UserAgent: e.str("HTTP_USER_AGENT", "market-integrity-watch/0.1 (take-home exercise)"),
			Stations:  e.str("STATIONS_FILE", "seed/stations.json"),
			Timeout:   e.duration("FETCH_TIMEOUT", 10*time.Second),
		},
		Thresholds: Thresholds{Publish: e.float("CONF_PUBLISH", 0.8), Verify: e.float("CONF_VERIFY", 0.5)},
		Weights: Weights{
			Coverage: e.float("W_COVERAGE", 0.4), Model: e.float("W_MODEL", 0.2),
			Complete: e.float("W_COMPLETE", 0.2), Margin: e.float("W_MARGIN", 0.2),
		},
		NearClose: e.duration("NEAR_CLOSE", 10*time.Minute),
		// Ten times the detector's floor (DETECT_MIN_CONTRACTS=200): every move has at least 200.
		NearCloseReview: e.float("NEAR_CLOSE_REVIEW_CONTRACTS", 2000),
		Attempts:        e.integer("HANDLER_ATTEMPTS", 3),
		BreakerAfter:    e.integer("BREAKER_FAILURES", 3),
		BreakerWait:     e.duration("BREAKER_COOLDOWN", 30*time.Second),
	}
	c.Verify = LLM{
		BaseURL: cmp.Or(e.opt("VERIFY_BASE_URL"), c.LLM.BaseURL),
		Model:   cmp.Or(e.opt("VERIFY_MODEL"), c.LLM.Model),
		APIKey:  cmp.Or(e.opt("VERIFY_API_KEY"), c.LLM.APIKey),
		Timeout: c.LLM.Timeout, MaxTokens: c.LLM.MaxTokens,
		// Its own setting, so a thinking verifier can sit next to a main model with thinking off. Unset: the main model's.
		ReasoningEffort: cmp.Or(e.opt("VERIFY_REASONING_EFFORT"), c.LLM.ReasoningEffort),
	}
	c.LLM.ReasoningEffort = Effort(c.LLM)
	c.Verify.ReasoningEffort = Effort(c.Verify)
	for _, effort := range []string{c.LLM.ReasoningEffort, c.Verify.ReasoningEffort} {
		switch effort {
		case "", "none", "minimal", "low", "medium", "high":
		default:
			e.check(false, "LLM_REASONING_EFFORT and VERIFY_REASONING_EFFORT must be empty, none, minimal, low, medium or high")
		}
	}
	e.check(c.Thresholds.Verify > 0 && c.Thresholds.Verify < c.Thresholds.Publish && c.Thresholds.Publish <= 1,
		"need 0 < CONF_VERIFY < CONF_PUBLISH <= 1")
	w := c.Weights
	e.check(w.Coverage >= 0 && w.Model >= 0 && w.Complete >= 0 && w.Margin >= 0 &&
		math.Abs(w.Coverage+w.Model+w.Complete+w.Margin-1) < 1e-6, "W_* weights must be non-negative and sum to 1")
	e.check(c.LLM.MaxTokens >= 200, "LLM_MAX_TOKENS must be at least 200")
	e.check(c.NearCloseReview >= 0, "NEAR_CLOSE_REVIEW_CONTRACTS must not be negative")
	e.check(c.Attempts >= 1, "HANDLER_ATTEMPTS must be at least 1")
	e.check(c.BreakerAfter >= 1, "BREAKER_FAILURES must be at least 1")
	return c, errors.Join(e.errs...)
}

// DefaultModel is the model the benchmark picked. It is a thinking model: without
// reasoning_effort=none it can spend the whole token budget thinking and return empty content.
const DefaultModel = "nemotron-3-nano:4b"

// Effort is the configured reasoning effort, or "none" for the default model when nothing is set.
// Other models get no reasoning_effort field unless asked, because not every server accepts it.
func Effort(l LLM) string {
	if l.ReasoningEffort == "" && l.Model == DefaultModel {
		return "none"
	}
	return l.ReasoningEffort
}

func LoadAPI(getenv func(string) string) (API, error) {
	e := &env{get: getenv}
	c := API{
		Addr:        e.str("API_ADDR", ":8080"),
		OpsAddr:     e.str("OPS_ADDR", ":9090"),
		LogLevel:    e.str("LOG_LEVEL", "info"),
		DatabaseURL: e.str("DATABASE_URL", ""),
	}
	return c, errors.Join(e.errs...)
}

// Redacted returns a copy that is safe to log.
func (w Worker) Redacted() Worker {
	w.DatabaseURL = redactURL(w.DatabaseURL)
	w.LLM.APIKey = mask(w.LLM.APIKey)
	w.Verify.APIKey = mask(w.Verify.APIKey)
	return w
}

func (a API) Redacted() API { a.DatabaseURL = redactURL(a.DatabaseURL); return a }

// A key=value DSN ("host=db password=x"), which pgx also accepts, parses as a bare path, so only a URL with a scheme is shown.
func redactURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return "***"
	}
	return u.Redacted()
}

func mask(s string) string {
	if s == "" {
		return ""
	}
	return "***"
}
