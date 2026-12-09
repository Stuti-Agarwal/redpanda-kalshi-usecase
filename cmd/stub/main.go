// Local stand-in for the Kalshi REST API, used for offline demos and for every check on networks where Kalshi is unreachable.
// Serves /trade-api/v2/markets/trades (steady trades on three tickers plus one scripted jump, timestamps relative to now) and /markets/{ticker}.
// Shapes copy the real samples in the design notes; it holds no state beyond the clock.

package main
