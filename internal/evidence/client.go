// Adapter for the fixed public sources (Kalshi, NWS, GDELT, one RSS search, FOMC statement pages): shared JSON GET with User-Agent, timeout, size cap and same-host redirect policy; Kalshi market lookup with a small cache.
// Identifiers are validated and path-escaped; no URL taken from a feed is ever dialled.
// No business rules.

package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

const (
	maxBody    = 2 << 20 // 2 MB
	maxRules   = 4000
	marketTTL  = 10 * time.Minute
	maxMarkets = 5000
	newsGap    = 5 * time.Second // GDELT asks for at most one request every 5 s
)

var stationRe = regexp.MustCompile(`^K[A-Z0-9]{3}$`)

// errNotFound marks a 404: for a page keyed by date it means "nothing that day", not a failure.
var errNotFound = errors.New("not found")

type cachedMarket struct {
	m  market.Market
	at time.Time
}

type Client struct {
	cfg      config.Sources
	hc       *http.Client
	stations map[string]string // series ticker -> NWS station

	mu          sync.Mutex
	markets     map[string]cachedMarket
	lastNews    time.Time
	marketRetry time.Time // set while the market lookup is failing for reasons that are not the ticker's
}

// marketCooldown is how long after a failed market lookup the worker waits before trying a record again.
const marketCooldown = 15 * time.Second

// MarketDown reports whether the last market lookup failed for a transient reason (timeout, 429, 5xx)
// less than marketCooldown ago. Every move needs that lookup, so the worker holds its records meanwhile.
func (c *Client) MarketDown() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.marketRetry)
}

// New takes the caller's HTTP client (its timeout and transport) and the station table as JSON,
// series ticker to NWS station. The redirect rule is set here, on a copy, whatever client is passed in.
func New(cfg config.Sources, hc *http.Client, stationsJSON io.Reader) (*Client, error) {
	stations := map[string]string{}
	if err := json.NewDecoder(io.LimitReader(stationsJSON, maxBody)).Decode(&stations); err != nil {
		return nil, fmt.Errorf("evidence: stations: %w", err)
	}
	for series, st := range stations {
		if !stationRe.MatchString(st) {
			return nil, fmt.Errorf("evidence: stations: %s has bad station %q", series, st)
		}
	}
	cfg.KalshiURL = strings.TrimRight(cfg.KalshiURL, "/")
	cfg.NWSURL = strings.TrimRight(cfg.NWSURL, "/")
	cfg.GDELTURL = strings.TrimRight(cfg.GDELTURL, "/")
	cfg.FedURL = strings.TrimRight(cfg.FedURL, "/")
	safe := *hc
	safe.CheckRedirect = sameHost
	return &Client{cfg: cfg, stations: stations, markets: map[string]cachedMarket{}, hc: &safe}, nil
}

// sameHost refuses a redirect that leaves the host we chose to call.
func sameHost(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("too many redirects")
	}
	if req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
		return fmt.Errorf("redirect to another host refused: %s", req.URL.Host)
	}
	return nil
}

// getJSON fetches one of our fixed URLs and decodes a JSON body.
func (c *Client) getJSON(ctx context.Context, rawURL string, v any) error {
	return c.get(ctx, rawURL, "application/json, application/geo+json", func(r io.Reader) error {
		return json.NewDecoder(r).Decode(v)
	})
}

// get fetches one of our fixed URLs. 404 and other 4xx are permanent; 429, 5xx and network errors are transient.
func (c *Client) get(ctx context.Context, rawURL, accept string, decode func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return retry.Permanent(err)
	}
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	req.Header.Set("Accept", accept)
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fmt.Errorf("%s: status %d", req.URL.Host, resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return retry.Permanent(fmt.Errorf("%s: status 404: %w", req.URL.Host, errNotFound))
	case resp.StatusCode >= 300:
		return retry.Permanent(fmt.Errorf("%s: status %d", req.URL.Host, resp.StatusCode))
	}
	// A body cut at the cap fails to decode, which is the behaviour we want.
	if err := decode(io.LimitReader(resp.Body, maxBody)); err != nil {
		return fmt.Errorf("%s: decode: %w", req.URL.Host, err)
	}
	return nil
}

// Market returns the rules and close time for a ticker. The trade feed carries neither.
func (c *Client) Market(ctx context.Context, ticker string) (market.Market, error) {
	if !market.TickerRe.MatchString(ticker) {
		return market.Market{}, retry.Permanent(fmt.Errorf("evidence: bad ticker %q", ticker))
	}
	c.mu.Lock()
	hit, ok := c.markets[ticker]
	c.mu.Unlock()
	if ok && time.Since(hit.at) < marketTTL {
		return hit.m, nil
	}
	var body struct {
		Market struct {
			Ticker         string    `json:"ticker"`
			Title          string    `json:"title"`
			Subtitle       string    `json:"yes_sub_title"`
			RulesPrimary   string    `json:"rules_primary"`
			RulesSecondary string    `json:"rules_secondary"`
			CloseTime      time.Time `json:"close_time"`
		} `json:"market"`
	}
	err := c.getJSON(ctx, c.cfg.KalshiURL+"/markets/"+url.PathEscape(ticker), &body)
	c.mu.Lock()
	c.marketRetry = time.Time{}
	if err != nil && !retry.IsPermanent(err) && ctx.Err() == nil {
		c.marketRetry = time.Now().Add(marketCooldown)
	}
	c.mu.Unlock()
	if err != nil {
		return market.Market{}, fmt.Errorf("evidence: market %s: %w", ticker, err)
	}
	k := body.Market
	if k.Ticker != ticker {
		return market.Market{}, retry.Permanent(fmt.Errorf("evidence: market %s: reply is for %q", ticker, k.Ticker))
	}
	series, _, _ := strings.Cut(ticker, "-")
	rules := strings.TrimSpace(k.RulesPrimary + "\n" + k.RulesSecondary)
	if len(rules) > maxRules {
		rules = rules[:maxRules]
	}
	m := market.Market{
		Ticker: ticker, Title: strings.TrimSpace(k.Title + " " + k.Subtitle),
		Rules: rules, CloseTime: k.CloseTime, Series: series,
	}
	c.mu.Lock()
	// shortcut: in-process cache emptied when full, use a shared cache once several workers repeat the same lookups.
	if len(c.markets) >= maxMarkets {
		clear(c.markets)
	}
	c.markets[ticker] = cachedMarket{m, time.Now()}
	c.mu.Unlock()
	return m, nil
}

// HasWeather reports whether we know a weather station for this market.
func (c *Client) HasWeather(m market.Market) bool {
	_, ok := c.stations[m.Series]
	return ok
}

// Fetch returns evidence items, oldest first, each stamped with our own fetch time.
// No cap here: explain caps the list itself, so it can tell when items before the move were cut.
func (c *Client) Fetch(ctx context.Context, kind market.Kind, m market.Market, query string, from, to time.Time) ([]market.Item, error) {
	items, err := c.fetch(ctx, kind, m, query, from, to)
	now := time.Now().UTC()
	for i := range items {
		items[i].Fetched = now
	}
	return items, err
}

func (c *Client) fetch(ctx context.Context, kind market.Kind, m market.Market, query string, from, to time.Time) ([]market.Item, error) {
	switch kind {
	case market.Weather:
		st, ok := c.stations[m.Series]
		if !ok {
			return nil, retry.Permanent(fmt.Errorf("evidence: no station for series %q", m.Series))
		}
		return c.weather(ctx, st, from, to)
	case market.News:
		return c.news(ctx, query, from, to)
	case market.Fed:
		return c.fed(ctx, from, to)
	}
	return nil, retry.Permanent(fmt.Errorf("evidence: no source for kind %q", kind))
}
