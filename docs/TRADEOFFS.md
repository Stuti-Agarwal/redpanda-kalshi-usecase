# Tradeoffs taken in this build

Raw material for the README write-up, which the author writes by hand. Each row: what was chosen, the alternative, and when the alternative wins.
The first six map to the brief's list; the rest are specific to this build.

## The brief's six

| # | Chosen | Alternative | The alternative wins when |
|---|---|---|---|
| 1 | **Connect writes the sink.** The worker only produces to `kalshi.findings`; `sink_findings` upserts with a version guard | The worker writes Postgres itself | The write must be transactional with something else (an analyst claiming a case), or the worker must read its own write immediately. Here the read-after-write gap costs at most one repeated model run |
| 2 | **One `kalshi.findings` topic with `label` and `status` columns**, compacted by finding id | One topic per label | A different team or SLA consumes one label (an on-call feed of `unexplained`). Labels here change on recheck, and a record cannot move between topics without a tombstone dance |
| 3 | **Multi-step**: route → fetch → extract (repair) → rule decision → verify | One classification call | The input is short and self-contained and the label needs no outside evidence (a rules linter on a short rules text). Here the evidence differs by market type and the timestamp comparison must be checkable without trusting the model |
| 4 | **A worker on a topic** | The serve layer calls the model directly | A person is waiting for one answer (an analyst clicks "re-explain"). Here moves arrive in bursts and the model can be down; the topic holds the backlog |
| 5 | **Invalid output repaired in the service** (2 retries with the errors fed back), then stored as `extraction_failed`; **infrastructure failures** go to the DLQ | Dead-letter invalid output and reprocess later | Calls cost money per token and a later, better model or prompt is expected; or the invalid rate is high enough that retries double the bill |
| 6 | **Filter before the model, three layers**: Connect drops combos and block trades; the detector turns a trade stream into a few moves; early stops (seen, near-close, `none`) skip the model. Confidence gating only decides whether to verify | Batching in the service | The work is not urgent and items are small and alike (rules linting). A move is urgent and each needs its own evidence |

## Specific to this build

| # | Chosen | Alternative | The alternative wins when |
|---|---|---|---|
| 7 | **The label comes from rules over timestamps we recorded**; the model only cites and quotes | The model reads timestamps and picks the label | Evidence has no machine-readable time and only a model can place it (a long article that mentions when something happened) |
| 8 | **No dedupe in Connect**; the detector ignores a repeated trade id and every id downstream is deterministic | `dedupe` processor with a cache | Duplicates are expensive downstream and losing an item on a crash is acceptable. A cache-backed dedupe records the key before the output acks |
| 9 | **Cursor written by a cache output after the Redpanda output** (`fan_out_sequential`) | Cursor written by a processor | Never for data that matters: a crash between the two skips a window |
| 10 | **Detector state in memory, rebuilt by re-reading 65 minutes of trades**, single instance | Consumer group with a changelog topic or a state store | More than one detector instance is needed, or the lookback is long enough that replay is slow |
| 11 | **Tumbling 5-minute windows** | Sliding windows | Back-testing shows real moves split across a boundary |
| 12 | **Market rules fetched on demand per move** | Ingest all markets into a compacted topic and join | Many consumers need market metadata, or a rules linter exists. On-demand costs one request per move and cannot race the ingest |
| 13 | **Headlines only as news evidence** (GDELT title + seen time; Federal Reserve press-release title + published time as the fallback) | Fetch article bodies | Accuracy on news-driven markets matters enough to pay for an SSRF-guarded fetcher and a licensed source with precise timestamps |
| 14 | **NWS observations as weather evidence**, though the official settlement source is The Weather Company | Scrape the official source | A licence or API for the official source exists. The two can differ, so a finding says "consistent with", never "settles" |
| 15 | **A second look after 60 minutes** (`recheck`), once | Hold every move for an hour before explaining | Latency does not matter. The first pass gives an early `explained`; only the second can say `unexplained`, because evidence published after the move does not exist yet |
| 16 | **Circuit breaker pauses the consumer**; only HTTP 400/422 from the model are permanent | Retry then DLQ everything | The model is a paid API with hard quotas and a backlog must not build |
| 17 | **Shutdown abandons the in-flight record** (redelivered after restart) | Drain: let the record finish | Model calls are expensive enough that repeating one on every deploy matters; needs a stop grace period longer than the slowest move |
| 18 | **A 404 for the market goes to the DLQ** | Store a `needs_review` finding saying the market is gone | Settled markets moving to `/historical` turns out to be common in live data (not observable from this network) |
| 19 | **Verify with the same model, evidence reversed** | A different model | Always, if a second model is available: same-model agreement only catches instability. `VERIFY_*` switches it on |
| 20 | **Confidence is a weighted heuristic** | Calibrate against labelled outcomes | As soon as labelled data exists |
| 21 | **Connect default error handling plus an explicit `errored()` route to the DLQ** | `error_handling.strict: true` | A pipeline has no explicit error route. Strict mode changes how `catch` behaves, so it is a per-stream decision |
| 22 | **A local stub for the Kalshi API** | Recorded fixtures replayed by Connect | The real API is reachable and a recording can be made. On this network it is not |
| 23 | **Every `explained` must pass a second extraction** (evidence reversed) before it publishes, whatever its confidence | Trust a high score and publish on one pass | Model calls are the bottleneck and a wrong `explained` is cheap. Here it is the costly error: it closes a case nobody then looks at, and whether a quote really bears on the move is the one thing the quote check cannot test. Cost: one more model call per `explained` |
| 24 | **Fallback when GDELT refuses or fails: one public-domain feed (Federal Reserve press releases), filtered locally by the query words, and never counted as complete evidence** | A general news search feed (Google News, Bing News); or no fallback | A search feed wins on recall, but the two reachable without a key forbid this use in their own feed text, so they are out. No fallback wins when no market touches the Federal Reserve. Cost of this choice: recall is limited to one publisher and to releases whose title or category shares a word with the query. Terms: "information on Board's website is in the public domain and may be copied and distributed without permission" (<https://www.federalreserve.gov/disclaimer.htm>). The general fix is to ingest GDELT's 15-minute files as a stream, which GDELT's terms allow |
| 25 | **Default model `nemotron-3-nano:4b` with `reasoning_effort: none`** sent by default for that model only | Send `reasoning_effort` to every model; or leave thinking on | Thinking on wins when the task needs multi-step reasoning inside one call. Here each call is a short structured extraction, and a thinking model that runs out of budget returns empty content. Not sent to other models by default because some servers reject unknown fields |
| 26 | **The live smoke check is a Connect config** (`connect/live_check.yaml`) that imports the real mapping file | A Go command | The check needs logic Bloblang cannot express. A Go command could not run the Bloblang mapping, so it would test a copy of the rule rather than the rule |

## Improvements applied in the improvements phase

- A detector replay no longer undoes a rechecked finding: a fresh move is treated as seen when the stored row holds the recheck variant of its hash.
- The ingest no longer turns "the cursor read failed" into "first run". The cursor row is seeded in the schema and a failed read fails the tick. Before, a database blip after an outage restarted the poll five minutes back and skipped the gap.
- A trade dated in the future is rejected by the detector. One such trade would have moved the watermark forward and made every later trade count as late.
- The evidence source name is no longer placed in the prompt. It was outside data sitting outside the delimiters.
- Removed an unused method and a one-use error type.

## Known limits left in place (with reason)

| Limit | Why it is left | When to fix |
|---|---|---|
| A weather observation's timestamp is when it was measured, not when it became public (the feed lags by minutes), so "explained" is generous for weather | Publication time is not in the NWS reply | When a poller records first-seen times |
| Recheck can emit the same move more than once while the worker is behind | Each repeat costs one database read (seen-check) | If recheck volume grows |
| Readiness prints the failing dependency's error on the ops port | The port is not published | Before exposing the ops port |
| Nothing has been run against the live Kalshi API or a live GDELT reply | Kalshi is blocked by a DNS filter on the build network, and the block was not worked around; GDELT answered 429 or timed out | First run on an open network: `make live-check` covers field names, `min_ts`, cursor paging and ordering in a few minutes |
| A feed date with a zone name other than GMT or UTC is dropped | Go reads an unknown zone name as offset zero without an error, which would date a headline hours early and could produce a false `explained` | If a feed that uses zone names is added |
| The prompt version was not bumped when the always-verify rule was added | The prompts did not change and no findings exist yet | Before changing decision rules on a system that already holds findings: bump it so old findings are re-explained |
| News can no longer be labelled `unexplained` from GDELT alone | GDELT gives the time its crawler first saw an article, not the publication time, so "seen after the move" does not show the article came after it | When a source with real publication times is added (the item's `time_kind` then is `published`) |
| The search for evidence ends six hours after the move | Without a bound, a move explained late gets the newest items up to now and the ones from before the move are crowded out | If moves are routinely explained by information that arrives more than six hours later |
| One model reply is capped at 1500 tokens; the time bound is still 8 calls x `LLM_TIMEOUT` (16 minutes) per attempt if the server hangs | A cap on tokens bounds a model that rambles, not a server that stalls | If a stalled server is seen in practice: add a deadline per record |
| The temperature rule reads only titles shaped like ">52°" or "<32°" | Other shapes fall back to the model's judgement, which is the behaviour before the rule existed | As weather series with other title shapes are added |
