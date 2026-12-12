// Tests that required variables are enforced, bad numbers and durations are reported by name, and Redacted hides the API key and DSN password.
// Fails if startup validation is weakened.
// Uses a map-backed getenv.

package config

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func getenv(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

var workerOK = map[string]string{"DATABASE_URL": "postgres://worker_ro:hunter2@db:5432/x", "LLM_MODEL": "some-model"}

func with(extra map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range workerOK {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func TestWorkerDefaultsAndRequired(t *testing.T) {
	c, err := LoadWorker(getenv(workerOK))
	if err != nil {
		t.Fatal(err)
	}
	if c.LLM.BaseURL != "http://ollama:11434/v1" || c.Thresholds.Publish != 0.8 || c.Thresholds.Verify != 0.5 ||
		c.NearClose != 10*time.Minute || c.Attempts != 3 || c.Verify != c.LLM {
		t.Fatalf("%+v", c)
	}
	if c.LLM.Model != "some-model" || c.LLM.ReasoningEffort != "" {
		t.Fatalf("another model must get no reasoning_effort unless asked: %+v", c.LLM)
	}
	// With no LLM_MODEL the benchmarked default is used, with thinking turned off for both passes.
	c, err = LoadWorker(getenv(map[string]string{"DATABASE_URL": workerOK["DATABASE_URL"]}))
	if err != nil || c.LLM.Model != DefaultModel || c.LLM.ReasoningEffort != "none" || c.LLM.MaxTokens != 1500 || c.Verify != c.LLM {
		t.Fatalf("%+v %v", c.LLM, err)
	}
	c, _ = LoadWorker(getenv(map[string]string{"DATABASE_URL": workerOK["DATABASE_URL"], "LLM_REASONING_EFFORT": "low"}))
	if c.LLM.ReasoningEffort != "low" {
		t.Fatalf("an explicit effort must win over the default: %q", c.LLM.ReasoningEffort)
	}
	_, err = LoadWorker(getenv(map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Fatalf("want the missing variable named, got: %v", err)
	}
}

func TestWorkerRejectsBadValuesByName(t *testing.T) {
	for key, val := range map[string]string{
		"CONF_PUBLISH":         "high",
		"CONF_VERIFY":          "0.9", // not below CONF_PUBLISH
		"W_COVERAGE":           "0.9", // weights no longer sum to 1
		"NEAR_CLOSE":           "ten minutes",
		"HANDLER_ATTEMPTS":     "0",
		"LLM_BASE_URL":         "ollama:11434",
		"LLM_REASONING_EFFORT": "off",
		"LLM_MAX_TOKENS":       "50",
		"NEWS_RSS_URL":         "feeds.example/rss",
		"KALSHI_BASE_URL":      "file:///etc/passwd",
	} {
		_, err := LoadWorker(getenv(with(map[string]string{key: val})))
		name := strings.SplitN(key, "_", 2)[0]
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: got %v", key, val, err)
		}
	}
}

func TestVerifyOverridesAndRedaction(t *testing.T) {
	c, err := LoadWorker(getenv(with(map[string]string{"LLM_API_KEY": "sk-secret-1", "VERIFY_MODEL": "other", "VERIFY_API_KEY": "sk-secret-2"})))
	if err != nil {
		t.Fatal(err)
	}
	if c.Verify.Model != "other" || c.Verify.BaseURL != c.LLM.BaseURL || c.Verify.APIKey != "sk-secret-2" {
		t.Fatalf("%+v", c.Verify)
	}
	logged := fmt.Sprintf("%+v", c.Redacted())
	for _, secret := range []string{"sk-secret-1", "sk-secret-2", "hunter2"} {
		if strings.Contains(logged, secret) {
			t.Errorf("%q would be logged", secret)
		}
	}
	if c.LLM.APIKey != "sk-secret-1" {
		t.Error("Redacted changed the original")
	}
	a, _ := LoadAPI(getenv(map[string]string{"DATABASE_URL": "postgres://api_ro:hunter2@db/x"}))
	if strings.Contains(fmt.Sprintf("%+v", a.Redacted()), "hunter2") {
		t.Error("API config leaks the password")
	}
	a, _ = LoadAPI(getenv(map[string]string{"DATABASE_URL": "host=db user=api_ro password=hunter2 dbname=x"}))
	if strings.Contains(fmt.Sprintf("%+v", a.Redacted()), "hunter2") {
		t.Error("a key=value DSN leaks the password")
	}
}

func TestDetector(t *testing.T) {
	c, err := LoadDetector(getenv(map[string]string{}))
	if err != nil || c.Window != 5*time.Minute || c.MinDelta != 0.15 || c.MinContracts != 200 || c.VolumeMult != 4 || c.Lookback != 65*time.Minute {
		t.Fatalf("%+v %v", c, err)
	}
	// A 2h window with a long enough lookback once passed and split the baseline into zero windows: no move was ever reported.
	for _, bad := range []map[string]string{
		{"DETECT_WINDOW": "0s"}, {"DETECT_WINDOW": "2h", "DETECT_LOOKBACK": "3h"},
		{"DETECT_MIN_DELTA": "15"}, {"DETECT_LOOKBACK": "1m"}, {"DETECT_GRACE": "soon"},
	} {
		if _, err := LoadDetector(getenv(bad)); err == nil || !strings.Contains(err.Error(), "DETECT_") {
			t.Errorf("%v accepted: %v", bad, err)
		}
	}
}
