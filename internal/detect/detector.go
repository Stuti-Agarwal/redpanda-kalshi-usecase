// Pure move detection: tumbling event-time windows per ticker, closed by a watermark, compared against a trailing-hour volume baseline.
// Emits a Move when price change, contract count and volume multiple all pass; ignores repeated trade ids; evicts idle tickers.
// No I/O and no clock: time comes from the trades.

package detect
