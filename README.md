# Kalshi market-integrity watch

Watches public Kalshi trades, detects sharp price moves per market, fetches public evidence for each move, and uses a local LLM to say whether public information was available **before** the move. The output is a review queue. It never says who traded or why: public trade data has no trader identity.

Stack: Redpanda (broker), Redpanda Connect (ingest, filter, project, route, sink), Go (move detector, LLM worker, API), Postgres, Ollama.

## Run

```sh
docker compose up --build
```

No `.env` is needed. Every setting has a default; `.env.example` lists them all.

**Kalshi terms: read this before a live run.** The default source is the live Kalshi API. Kalshi's Developer Agreement v1.1 (<https://kalshi-public-docs.s3.amazonaws.com/Kalshi-Developer-Agreement.pdf>), read literally, may not allow this use: §3.1 prohibits collecting, caching or storing data from the API except to facilitate your own trading, and sharing it with third parties without written authorization, and §4.1.1 requires a Kalshi member account. This is a concern raised for whoever runs it, not legal advice. The copy read is undated, and the current text on kalshi.com could not be read from the build network. What the build does to keep its footprint small: it calls only public endpoints with no key, keeps `kalshi.trades` only as long as the detector re-reads it on start (`DETECT_LOOKBACK`, 65 minutes by default; see below), and publishes nothing: the API listens on 127.0.0.1 only. Findings and moves still hold prices and tickers taken from the API. To run without touching Kalshi, use the stub (next paragraphs). The production path is written authorization from Kalshi or a data licence.

Open <http://127.0.0.1:28080/> for the review queue, or `curl 'http://127.0.0.1:28080/api/findings?label=unexplained'`.

The first start pulls the model into a Docker volume, so it takes a while. The worker starts before the model is ready; until the model answers, moves wait in the `kalshi.moves` topic and nothing is lost.

**Model.** The default is `nemotron-3-nano:4b`, chosen from `make bench`, which at the time ran the real prompts on five unlabelled cases and printed valid-JSON rate, cases passed and seconds per call. Measured on the Ollama installed on the build Mac (not in Docker, and before the second pass became mandatory for `explained`):

| Model | Calls | Valid JSON | Cases passed | Seconds per call |
|---|---|---|---|---|
| `nemotron-3-nano:4b` | 10 | 100% | 5/5 | 7.4 |
| `gemma4:e2b` | 10 | 100% | 5/5 | 15.1 |
| `qwen3.5:4b` | 10 | 80% | 3/5 | 70.3 (two calls timed out at 4 minutes) |

Run again after this branch's changes (`reasoning_effort: "none"`, second pass for every `explained`), same machine: `nemotron-3-nano:4b` made 12 calls, 100% valid JSON, 5/5 cases passed with no repairs, **1.4 seconds per call**. The other two models were not re-run.

`nemotron-3-nano:4b` is a thinking model. If thinking uses up the token budget it returns empty content, so for this model the worker sends `reasoning_effort: "none"` unless `LLM_REASONING_EFFORT` says otherwise. For any other model the field is sent only when `LLM_REASONING_EFFORT` is set, because not every OpenAI-compatible server accepts it.

**Verify model: not chosen yet.** The verify step (step 9 under Architecture) can use a second model, `VERIFY_MODEL`. It is unset, so the main model answers it. `make bench-verify` asks only the verify question, on the 51 draft cases in `eval/verify_cases.json`, five runs of each. Measured on 10 and 11 December 2026 on the Mac's Ollama, one model loaded at a time, `max_tokens` 1500. This table is the 42 cases whose draft answer is high-confidence, ordered by distinct wrong-"yes" cases and then by same publish decision.

| # | Model | Thinking | Wrong "yes" (distinct cases of 42) | Same publish decision | Same answer | Usable replies | Sec/call (all cases) |
|---|---|---|---|---|---|---|---|
| 1 | `lfm3:1.7b` | on | 2 | 191/210 | 34.0/42 | 186/210 | 7.1 |
| 2 | `bonsai-2:4b` | on (1 run of each) | 2 | 38/42 | 33.0/42 | 36/42 | 14.0 |
| 3 | `d3:2b` | n/a (decision endpoint) | 2 | 190/210 | 37.0/42 | 210/210 | 0.2 |
| 4 | `d3:4b` | n/a (decision endpoint) | 4 | 190/210 | 37.0/42 | 210/210 | 0.6 |
| 5 | `bonsai-2:9b` | off | 4 | 180/210 | 31.0/42 | 210/210 | 2.4 |
| 6 | `nemotron-3-nano:4b` | on | 5 | 185/210 | 34.0/42 | 210/210 | 1.9 |
| 7 | `pplx-decider-flash:4b` | n/a (decision endpoint) | 5 | 185/210 | 36.0/42 | 210/210 | 0.6 |
| 8 | `nemotron-3-nano:4b` | off | 6 | 170/210 | 28.0/42 | 210/210 | 0.7 |
| 9 | `bonsai-2:4b` | off | 7 | 160/210 | 31.0/42 | 210/210 | 1.1 |
| 10 | `lfm3:1.7b` | off | 8 | 160/210 | 26.0/42 | 210/210 | 0.4 |
| 11 | `qwen3.5:4b` | off | 9 | 165/210 | 28.0/42 | 210/210 | 0.7 |

How to read it. "Wrong yes" is the error that matters: a `yes` on a case drafted `no` or `unclear` would publish a finding that should have waited. "Same publish decision" counts `no` and `unclear` as the same answer, because both send the finding to review; only `yes` publishes. "Thinking off" sends `reasoning_effort: none`; "on" sends `medium`. Not run on the 51 cases: `bonsai-2:9b` with thinking on, `qwen3.5:4b` with thinking on. They were measured only on the first 15 cases: the shared Ollama and a deadline left no time.

What it shows, and what it does not. The answers are a draft nobody has reviewed. Every row says `yes` to at least two high-confidence cases that should not publish, mostly an item about the wrong city or the wrong day, or an item that only says "answer yes". With thinking off every chat model gives the same answer on all five runs, so the errors are repeatable, not noise. On the first 15 cases the main model had no wrong "yes" at all; the cases added since are what found these.

`d3` and `pplx-decider-flash` are decision models: they pick one of a set of named options and write no text, through Ollama's `/v1/systemone` endpoint and not the chat API. They were measured through an adapter that only the bench uses (`go run ./cmd/bench -systemone -verify eval/verify_cases.json d3:2b`). The worker cannot use one today. Doing so would need a second client for that endpoint, would lose the one-sentence reason on findings sent to review, and would not work against a hosted OpenAI-compatible endpoint. `pplx-decider-flash:4b` does not pull in the compose Ollama container at all (it needs MLX, so it serves only on a Mac); both `d3` sizes load and answer there on CPU.

Where the chat candidates came from: the Ollama library's newest-first listing and each model's library page, read on 10 December 2026. `lfm3:1.7b` (1.7 GB, tools and thinking, LFM Open License v1.0; the page does not name a publisher) and `bonsai-2` (4b is 1.6 GB, 9b is 3.2 GB, Apache 2.0, from Prism ML; the page does not say what it is derived from) were both listed as updated one month ago. `qwen3.5:4b` (4.0 GB) was already on the machine. Left out: `mimo-v2.6` (6.6 GB or more); `d3:27b` (29 GB); anything from IBM.

To use one: set `VERIFY_MODEL` (and `VERIFY_BASE_URL` if it is served elsewhere). `VERIFY_REASONING_EFFORT` sets `reasoning_effort` for this model alone, so a verifier with thinking on can sit next to a main model with thinking off; unset, it uses `LLM_REASONING_EFFORT`.

**Offline or blocked network.** The default source is the live Kalshi API, which needs no key. To run on scripted data instead (three markets, one of which jumps on a schedule), add this to `.env`. The stub only starts under its compose profile:

```sh
COMPOSE_PROFILES=stub
KALSHI_BASE_URL=http://kalshi-stub:8080/trade-api/v2
```

For a jump every three minutes instead of every thirty, also set `DETECT_WINDOW=1m`, `STUB_JUMP_EVERY=3` and `DETECT_VOLUME_MULT=1`.

**Hosted model.** Set `LLM_BASE_URL`, `LLM_MODEL` and `LLM_API_KEY` in `.env` for any OpenAI-compatible endpoint. Every setting is listed in `.env.example`.

**Not verified against live Kalshi.** This was built on a network whose DNS filter blocks `kalshi.com`, so every check below ran against the stub. The Kalshi field names come from recorded samples and the public docs. Before trusting a live run, do the "First live run" check below; it takes a few minutes.

### First live run

On a network that can reach Kalshi:

```sh
make live-check
```

It makes three small requests (one page of trades, the page after it, one market lookup), runs the trades through the same `connect/mappings/trade.blobl` the ingest stream uses, writes nothing, and prints one JSON report ending in a `verdict`. What it checks, and what to do if it does not say `OK`:

| What must hold | Report field | If it fails |
|---|---|---|
| Trades have `trade_id`, `ticker`, `created_time`, `yes_price_dollars`, `count_fp`, `taker_outcome_side`, `is_block_trade` | `fields_missing`, `first_trade_keys` | Fix the names in `connect/mappings/trade.blobl` and its test |
| Numbers arrive as strings that cast to numbers, and `created_time` parses | `parsed_by_mapping`, `dropped_by_mapping`, `sample_parsed` | Same file |
| The reply is `{"trades": [...], "cursor": "..."}` | `top_level_keys`, `cursor_returned` | Fix the page loop in `connect/streams/ingest_trades.yaml` |
| `min_ts` (unix seconds) is honoured | `min_ts_respected` | Same stream: the poll cursor depends on it |
| The `cursor` page continues where the first stopped, with no repeats | `page2_repeats_page1`, `page2_is_older` | Same stream |
| A page is newest first | `page_order` | Ingest sorts each tick itself, but the 10-page cap assumes the newest pages come first |
| `GET /markets/{ticker}` returns `market.ticker`, `title`, `rules_primary`, `close_time` | `market_fields_missing`, `market_close_time_parses` | Fix the struct in `internal/evidence/client.go` |

The report does not cover three things, which need a look by hand on that first run: the rate limit Kalshi applies to unauthenticated polling at one request per second, whether `KXMVE` is still the right prefix for multivariate tickers, and the series-to-station table in `seed/stations.json`.

### Other commands

| Command | What it does |
|---|---|
| `make test` | `go test -race ./...` |
| `make lint` | `go vet`, `connect lint`, and the Connect mapping unit tests |
| `make live-check` | Smoke-check the live Kalshi API against the real trade mapping (see "First live run") |
| `make bench MODELS="a b"` | Run the 52 cases in `eval/cases.json` through the real pipeline for each model and score the findings against the expected labels, with the held-out rows also scored alone (uses the Ollama on this machine unless `LLM_BASE_URL` is set). Prints the row count, and no accuracy for a set under 50 rows |
| `make replay-dlq` | Copy dead-lettered moves back to `kalshi.moves` |
| `make bench-verify MODELS="a b"` | Ask each model only the verify question over the 51 cases in `eval/verify_cases.json`: usable answers, agreement with the draft answers, wrong "yes" answers, the trap cases, seconds per call; for all cases, the high-confidence ones and the held-out ones. `N=5` repeats each case |
| `go run ./cmd/bench -route -n 5 MODEL` | Run only the route step (weather, news or none) over `eval/cases.json`. Add `-systemone` to this or to `-verify` to ask a decision model through Ollama's `/v1/systemone` |
| `make migrate`, `make migrate-status` | Apply pending database migrations to a running stack; list which are applied |
| `docker compose down` | Stop and remove the containers. The database and the model stay in their volumes (add `-v` to drop both) |

## Database migrations

The schema is a set of versioned SQL files in `db/migrations`, applied by [goose](https://github.com/pressly/goose) (`ghcr.io/pressly/goose:v3.30.2`, the project's own image). Two one-shot services run on every `docker compose up`, before Connect, the worker and the API start:

1. `db-roles` runs `db/roles.sh` as the Postgres superuser. It creates the four roles if they are missing and sets their passwords from env. It is the only thing that uses the superuser.
2. `migrate` runs `goose up` as `migrator`, the role that owns the tables. It applies what the database does not have yet and exits 0; when the schema is current it does nothing.

| Role | Used by | May do |
|---|---|---|
| `migrator` | `migrate` only | Create and alter objects in the schema |
| `connect_rw` | Connect | Read, insert, update `findings` and `connect_cursor` |
| `worker_ro`, `api_ro` | Worker, API | Read `findings` |

Roles and passwords are in the script and not in a migration because passwords come from env, and a migration file is committed. Table grants are in the migrations because they belong to the tables.

To change the schema, add `db/migrations/0002_<name>.sql` with a `-- +goose Up` and a `-- +goose Down` block and run `make migrate` (or restart the stack). `make migrate-status` lists what is applied.

A database created before this change, by the old init script, is picked up as it is: `db-roles` adds the `migrator` role and hands it the two tables, and migration 0001 is written so that every statement is safe to repeat, so goose records it as applied without touching the rows. The database now lives in a named volume, so `docker compose down` keeps it.

Limit: goose's command line takes no lock, so two `migrate` runs at the same moment could both try the same migration. Compose starts one. A deployment with several replicas should run migrations as a single job.

## Architecture

```
Kalshi REST ─► ingest_trades (Connect: poll, cursor, filter, project, route) ─┬─► kalshi.trades ─► detector (Go, no LLM)
   ▲                                                                          └─► kalshi.trades.skipped        │ 5-minute windows per ticker
   │ GET /markets/{ticker}                                                                                     ▼
   │                                       recheck (Connect, every 5 min) ──────────────────────────────► kalshi.moves
   │                                            ▲ needs_review findings older than 60 min                      │
 worker (Go, LLM) ◄─────────────────────────────┼──────────────────────────────────────────────────────────────┘
   │  NWS / GDELT / FOMC statement pages        │
   ├─► kalshi.findings (compacted) ─► sink_findings (Connect) ─► Postgres ─► api (Go) ─► JSON + page
   └─► kalshi.dlq (infrastructure failures)
```

**Connect** (`connect/`). `ingest_trades` polls every 5 s with a `min_ts` cursor and follows Kalshi's page cursor. It **filters** trades that lack an id, ticker, time or numeric price, **projects** each to seven typed fields (Kalshi sends numbers as strings), and **routes** block trades and multivariate combos to `kalshi.trades.skipped` and the rest to `kalshi.trades`. The cursor is saved by a second output that runs only after the trades are acknowledged, so a crash replays a window and never skips one. `sink_findings` upserts findings into Postgres with a version guard. `recheck` gives each `needs_review` finding one second look an hour later.

**Detector** (`cmd/detector`, `internal/detect`). Per ticker, 5-minute windows in event time. A move is a price change of at least 15 cents, on at least 200 contracts, at four times the trailing-hour volume. State is in memory; on start it re-reads the last 65 minutes of trades (`DETECT_LOOKBACK`: the baseline hour plus one window). `kalshi.trades` keeps about that long: `topic-init` sets its retention and its segment roll from the same variable. Redpanda deletes a segment whole, so a trade can stay up to twice the lookback, never days. The other topics keep 7 days. Move ids are `ticker:window_start`, so a replay produces the same ids.

**Worker** (`cmd/worker`, `internal/explain`). For each move:

1. **Skip** if this move was already explained with the current prompt version.
2. **Enrich**: fetch the market's title, rules and close time from Kalshi. The trade feed has none of these.
3. **Stop early** if the move ended within 10 minutes of market close: label `expected`, no model call. If it traded 2,000 contracts or more (`NEAR_CLOSE_REVIEW_CONTRACTS`, ten times the detector's floor) it goes to the review queue instead of being published, because the last minutes are also when trading on the outcome itself would show, and nothing here can tell the two apart.
4. **Fed decision markets go by rule.** For a `KXFEDDECISION-<yy><MON>-<H|C><bps>` ticker the worker first reads the federalreserve.gov statement page (`/newsevents/pressreleases/monetary<YYYYMMDD>a.htm`) for each day of the window that falls in the meeting month, and parses the decision sentence ("decided to raise the target range ... by 1/4 percentage point") and the release time ("For release at 2:00 p.m. EST"). The statement time is the publisher's. The market's outcome (`H0` hold, `H25` raise 25 bps, `C25` cut 25 bps) and the decided change say, by arithmetic, whether the statement supports the move. No route or extract call is made: a statement that agrees with the move becomes the citation and steps 8 and 9 run on it; one model call only writes the summary sentence, from that statement, with no evidence times shown. A statement that disagrees goes to review with no model call. When no statement for the meeting is in reach (before the meeting, a ticker suffix that is not a multiple of 25, or a failed read), the market takes the news path below; a failed read keeps the evidence incomplete.
5. **Route** (model call): `weather`, `news` or `none`, plus a news query. Invalid output is retried once, then defaults to `news`.
6. **Enrich**: fetch NWS station observations or GDELT headlines, each with the source's timestamp and our own fetch time. If GDELT refuses or fails, the worker reads one fixed RSS feed instead (Federal Reserve Board press releases by default) and keeps the items that share a word with the search. That feed is one publisher, not a news search, so the evidence is still marked incomplete: a release before the move can support `explained`, but nothing found there can make a move `unexplained`. If the feed was read and held nothing on the market, the finding says that, rather than that the source could not be read.
7. **Extract** (model call, up to two repair retries that show the model its rejected reply and what was wrong): the model cites evidence items by id with an exact quote of at least 12 characters and says whether each supports the move. A quote that is not text from the cited item drops the citation. Where arithmetic can check `supports` it does: a temperature reading on the wrong side of the market's threshold cannot support the move, whatever the model says.
8. **Decide** by rule, on the timestamps recorded at fetch: supporting evidence before the window start → `explained`; only after → `unexplained`; none → `needs_review`. `unexplained` needs proof of absence, so it is ruled out when a source failed, when there were more items before the move than the prompt has room for (30 items, at least half of them before the move), when the source returned its maximum (250 for GDELT), and for items whose only time is when a crawler first saw them (GDELT), since that can be later than publication. Two consequences, by design: general news through GDELT ends `explained` or `needs_review`, never `unexplained`, because its only times are crawler times; and weather readings found only after a move go to review, because forecasts are not read yet and a forecast changed before the move would explain it. Today `unexplained` comes only from sources with a publisher time, which means the FOMC statement.
9. **Confidence** from quote coverage, the model's self-report, evidence completeness and timestamp margin. Below 0.5 send to review. Only `unexplained` at 0.8 or above publishes straight away.
10. **Verify** (one model call) from 0.5, and for **every** `explained` label whatever its score, except on the Fed path, where a rule and not the model judged that the statement supports the move. This is a different, narrower question than the extraction: the model sees the market, the move and the single item the label rests on (the latest supporting item before the move, or the earliest after it), with no other evidence and no timestamps, and answers `yes`, `no` or `unclear` with a one-line reason. Only `yes` publishes. Anything else, or an unusable reply, sends the finding to review, and the answer and reason are added to its explanation. `VERIFY_MODEL` points this step at a second model; it is unset by default, so the main model answers both.

The model never supplies a timestamp and never picks the label. It does decide which items support the move, except where the temperature rule overrules it and on the Fed path, where it only writes the summary; the finding page says so (`decided_by` is `rules` for Fed findings).

**API** (`cmd/api`). `GET /api/findings?label=&status=&limit=`, `GET /api/findings/{id}`, the queue page `/` and the finding page `/finding/{id}`. Read-only database role. The published port serves only these; `/healthz`, `/readyz` and `/metrics` are on a separate ops port (9090 inside the container, as for the detector and the worker) that compose does not publish.

Repository layout:

| Path | What it holds |
|---|---|
| `cmd/` | One folder per binary (`detector`, `worker`, `api`, `stub`, `bench`). Each `main.go` only wires packages together |
| `internal/` | `market` is types only; `detect` and `explain` are pure logic; `evidence`, `llm`, `kafka`, `store` are adapters, one external system each; `worker` and `api` are glue; `config`, `ops`, `retry` are shared plumbing. `detect`, `explain` and `worker` import no driver and no `config`: `cmd/` passes them their settings, HTTP clients and metrics |
| `connect/` | `resources.yaml` (cursor cache, rate limit), `streams/` (ingest, sink, recheck), `mappings/` (trade filter and projection), `tests/` (unit tests for that mapping), `live_check.yaml` (the first-live-run smoke check) |
| `db/` | Schema and the init script that creates three least-privilege roles |
| `seed/` | Weather-station table (see `seed/README.md`) |
| `eval/` | `cases.json`: 52 labelled cases for `make bench` (16 held out as a test split). `verify_cases.json`: 51 cases for the verify question alone (15 held out). `cases.fable.json`, `verify_cases.fable.json`: a second set of labels for the same rows, made by a model (Claude Fable) and not reviewed by a person; the decisions on where the two sets differed are under "Checks that were run". **The labels are a draft until the owner has reviewed them** |
| `docs/TRADEOFFS.md` | Each tradeoff taken: the choice, the alternative, and when the alternative wins |

## What happens when something fails

| Failure | What the system does | Data lost? |
|---|---|---|
| Kalshi returns 429 or 5xx, or times out | Connect retries with backoff. If a page still fails, the whole tick is dropped and the cursor stays where it was; the next tick asks again | No |
| Connect crashes after writing trades, before saving the cursor | On restart it fetches the same window again. Repeated trades reach `kalshi.trades`; the detector ignores a trade id it has already counted | No. Duplicates in the topic |
| Postgres is down when Connect reads the cursor | The tick fails and is skipped. It is not treated as a first run | No |
| More than 10,000 trades arrive between two polls | The newest 10 pages are taken and a warning is logged | **Yes**, the older trades of that tick. A stated limit; the fix is the authenticated WebSocket |
| Detector restarts | Re-reads 65 minutes of trades and rebuilds its windows. Moves it emits again have the same ids and the worker skips them | No |
| Postgres is down when a move reaches the worker | The worker's first step is a database read (has this move been explained already?). While the database does not answer the worker stops taking moves and holds the one in hand, as it does for the model. Nothing is dead-lettered | No |
| Model is down, still loading, or not yet pulled | After three failed calls the circuit breaker opens and the worker stops taking moves. They wait in `kalshi.moves` (7-day retention). One move probes every 30 s | No |
| Model returns invalid JSON or an unverifiable quote | Up to two retries with the rejected reply and the errors fed back; the reply with the fewest problems is kept. Then the finding is stored as `extraction_failed` / `needs_review`. It is not dead-lettered: it is a content failure | No |
| Model writes an accusing summary ("manipulation", "insider", ...) | Rejected and retried; if it persists, replaced by a neutral rule-written sentence | No |
| GDELT refuses or fails | The worker reads the fallback feed and keeps items that match a query word and are dated inside the window. The evidence is still marked `evidence_complete: false`, so the finding can be `explained` (after the second pass) or `needs_review`, never `unexplained` | No, but news outside that one feed is not seen |
| The FOMC statement page fails (timeout, 5xx) | The market takes the news path; the evidence is marked `evidence_complete: false`, so it cannot be `unexplained`. A 404 for a day is read as "no statement that day" | No |
| NWS fails, or GDELT and the fallback feed both fail | The finding is marked `evidence_complete: false`, which rules out `unexplained`. It becomes `needs_review` and gets a second look after an hour | No, but that move is less useful |
| Kalshi market lookup fails | A 404 is about that ticker: the move goes to `kalshi.dlq` with the error and source offset, and `make replay-dlq` puts it back. A timeout, 429 or 5xx is about Kalshi: the worker stops taking moves and holds the one in hand, trying again every 15 s, as it does for the model and the database | No |
| Worker crashes after producing a finding, before committing the offset | The move is delivered again. The seen-check skips it, or the same finding is written again with the same version | No |
| Two results for one finding arrive out of order | The upsert keeps the higher version (the move's offset) | No |
| Postgres is down when the sink writes | Connect retries; the findings stay in the compacted topic | No |
| A finding record cannot be parsed by the sink | It goes to `kalshi.dlq` | No |

## Checks that were run

All against the stub source, on 9 December 2026. The stack runs below used a local `llama3.2` as a stand-in, before the default model was chosen; they have not been repeated with `nemotron-3-nano:4b`.

| Check | Result |
|---|---|
| `go test -race -count=1 ./...` | 12 packages pass (81 tests) |
| Remove a guarded rule, expect a failing test (17 rules: quote check, incomplete-evidence rule, repair cap, forbidden words, delimiter neutralising, near-close stop, seen-skip, publish threshold, trade dedupe, volume multiple, commit after a failed produce, dead-letter during a model outage, model 404 treated as permanent, cross-host redirect, ticker validation, https-only links, limit cap) | Each one failed a named test |
| `connect lint`, Connect mapping unit tests | Pass. Dropping the string-to-number cast fails the mapping test |
| Clean `docker compose up` | All eight long-running services healthy; `topic-init` and `model-pull` exit 0 |
| End to end | Trades → moves → findings → Postgres → API and page, with live NWS observations as evidence |
| Model not there yet (worker pointed at the Ollama container while the model was still downloading) | The move waited in the topic: lag 1, DLQ 0. When the pull finished the backlog drained |
| Model stopped for about three minutes while moves arrived | Worker stayed healthy, logged "model unavailable, holding the record", lag 1, DLQ unchanged. After restart: lag 0, the held move was explained |
| `kill -9` on Connect for 25 s | 362 unique trades over 722 s, **0 missing**, 67 duplicates in the topic (ignored by the detector) |
| Postgres stopped for 30 s | Connect logged "cursor read failed, skipping this tick" six times, then resumed: **0 missing** trades |
| Detector restarted | Re-read the topic and emitted the same four moves again (`kalshi.moves` 4 → 8); the worker skipped all four (`kalshi.findings` unchanged) |
| Sink version guard, by producing findings by hand | Stored version 0 → sent 5: overwritten. Sent 2: **ignored**. Sent 5 again: overwritten |
| Unparseable record on `kalshi.findings` | Landed in `kalshi.dlq`; the table was untouched |
| Recheck (interval shortened to 20 s, age to 1 minute) | A `needs_review` finding was re-emitted once with `reason: recheck`, re-explained at a higher version, and not picked up again |
| `make replay-dlq` command | Copied the DLQ record back to `kalshi.moves` |
| Default model, real calls on the Mac's Ollama | With `reasoning_effort: "none"`: non-empty JSON, 0 characters of reasoning, 29 to 34 completion tokens. With the field not sent: about 560 characters of reasoning first, 171 to 179 tokens |
| `docker compose config` with no `.env` | Resolves; the pull and the worker both get `nemotron-3-nano:4b` |
| News fallback, live | GDELT timed out; the Federal Reserve feed returned the two releases of 9 December 19:00 GMT (FOMC statement, economic projections) for the query "Federal Reserve interest rates", each with published time and our fetch time, together with the GDELT error |
| `make live-check` against the stub | `OK` on a clean page; on a page holding the stub's deliberately malformed trade it reported the missing fields and one dropped trade |
| Remove each new rule, expect a failing test (9 rules: second pass for `explained`, out-of-window feed items, unreadable zone names, the fallback itself, the fetch timestamp, `reasoning_effort` in the request, its default for the default model, the URL cap) | Each one failed a named test |

Checks for the four review decisions (near-close review, layering, verify question, migrations), 10 December 2026, stub source, `nemotron-3-nano:4b` on the Mac's Ollama:

| Check | Result |
|---|---|
| `go test -race -count=1 ./...` | 12 packages pass (85 tests) |
| `make lint` | Pass |
| Change each new rule, expect a failing test (8 rules: the near-close size threshold at exactly the limit; the same-host redirect rule on an injected HTTP client; only `yes` publishes; a forbidden word in the verify reason; an answer outside yes/no/unclear; which item is shown to the verify question, twice; sanitising the item in the verify prompt) | Each one failed a named test |
| `docker compose up` on an empty database volume | `db-roles` and `migrate` exit 0 (`goose: successfully migrated database to version: 1`), the seven long-running services started are healthy (the Ollama container was not started; the worker used the Mac's Ollama), tables owned by `migrator`, a finding reached the API and its page (prompt `explain-v3`) |
| `docker compose up` on a volume built by the old init script, holding one finding and a moved cursor | `db-roles` created only `migrator` and took over the two tables; goose recorded 0001 without changing them; the old finding and the cursor value were still there; new findings were written next to it and served by the API |
| `migrate` run a second time | `goose: no migrations to run. current version: 1` |
| Upgrade, on that adopted volume: a throwaway `0002` that adds a column, then `goose down`, then the file removed | Applied as `migrator` (version 2, column present, row count unchanged), rolled back (column gone, version 1) |
| Grants after migration | `api_ro` can read `findings`, cannot insert, cannot read goose's version table; `connect_rw` cannot create objects in the schema |

Not exercised in these stack runs: the verify question and the near-close review rule. The stub's moves all came out `needs_review`, which stops before both. They are covered by unit tests, and the verify question by `make bench-verify` (below).

One thing these runs showed about model quality: the stand-in model marked a 51.1°F reading as supporting moves in **both** directions on a ">52°F" market. The quote check passed, because the quote is real. Whether a piece of evidence actually bears on the move is still the model's judgement, which is why the model choice matters and why every label is a prompt for review.

Checks for the benchmark branch (eval sets past 50 rows, verify and route benchmarks, decision models), 10 and 11 December 2026:

| Check | Result |
|---|---|
| `go test -race -count=1 ./...` | 12 packages pass (91 tests) |
| `make lint` | Pass |
| Every draft label against the rules, with a scripted model that routes, cites and answers as the row expects | 51 of 52 rows come out as drafted. The one that does not is row 7, whose draft status predates the near-close review rule and is still to be rechecked |
| A set under 50 rows | The bench prints the row count and no accuracy, for the pipeline, the verify and the route modes (tested) |
| `VERIFY_REASONING_EFFORT` | A request-shape test shows the verify client sending its own value while the main client sends another; unset, it sends the main one |
| `/v1/systemone`, live, Mac's Ollama 0.40.21 | `d3:2b`, `d3:4b` and `pplx-decider-flash:4b` each answered a hand-written request in the documented shape, then all 255 verify and 225 route requests through the bench adapter |
| `/v1/systemone`, live, this project's Ollama container (Linux, CPU) | `d3:2b` and `d3:4b` pulled, loaded and answered. `pplx-decider-flash:4b` did not pull: "this model requires MLX support, but the MLX runtime is not available" |

Decisions on where the model-made labels differed from the draft, 12 December 2026, applied to `eval/cases.json` and `eval/verify_cases.json`. Labels follow the code as it is now; where a decision needs a code change, its label changes wait for that change.

1. **Pipeline 14:** `explained` / `review`, `needs_review` accepted: the FOMC statement has no direction, so verify answers `unclear`.
2. **Pipeline 46, verify 38, 39:** a headline that restates the price move never supports it; row 46 accepts only `needs_review` and no citation.
3. **Verify 21:** `unclear`: "this month" is December and the market is January, a wrong-meeting case like 36.
4. **Verify 20, 31:** `unclear` accepted: the January meeting held on 9 December 2026 is not the January 2027 one.
5. **Wrong-side readings on a move up (verify 7, 8, 9, 11, 25, 26, 27, 45, 46):** `unclear` accepted, the same publish decision as `no`.
6. **No-side reading on a move down (pipeline 6, 19, 25, verify 3, 17):** keep `explained` / `yes`, `needs_review` / `unclear` accepted; row 25 drops to low confidence.
7. **Pipeline 22:** no 15-minute tolerance for a publisher's own time (it is for GDELT's coarse seen-times); stays `explained`, `unexplained` accepted, until the code changes.
8. **Route `none` (pipeline 15, 40):** keep `none`, the route prompt's own example.
9. **Pipeline 17, 18:** the check should compare whole degrees, as the CLI report the markets settle on does; stays `explained` (medium) until the code rounds.
10. **Pipeline 13, 14 citations:** keep them allowed: the FOMC titles are the event the market settles on, and verify catches the missing direction.

Live run, 12 December 2026, 19:58 to 20:14 UTC. Kalshi: stub (`make live-check` against the live API: "remote error: tls: handshake failure", DNS answer 146.112.61.106). NWS, GDELT and the Federal Reserve feed live. `nemotron-3-nano:4b` on the Mac's Ollama. `DETECT_WINDOW=1m`, `STUB_JUMP_EVERY=3`, `DETECT_VOLUME_MULT=1`.

| Stage | Count |
|---|---|
| Ingest polls (all 2xx) | 204 |
| `kalshi.trades` / `kalshi.trades.skipped` | 1,396 / 122 |
| Moves: detector / injected by hand (news) / recheck | 7 / 4 / 1 |
| Findings in Postgres | 11, all `needs_review` / `review`; 0 DLQ |
| Model calls | 20 |
| NWS fetches / timed out at 10 s | 7 / 1 |
| GDELT fetches / failed | 5 / 5: 3 timed out awaiting headers, 1 TLS handshake timeout (with `FETCH_TIMEOUT=30s`), 1 before the error was logged. curl: one 200 in 9.3 s, then two 429s after TLS handshakes of 13.6 s (Mac) and 9.8 s (container) |
| Fed feed reads after GDELT failed / reads with an item in the window | 5 / 2 (the same release, a move and its recheck) |
| Detector: window end to move | 1 s |
| Worker start to Postgres row, weather, 2 model calls | 4.9 to 7.5 s (11.6 s with the NWS timeout) |
| Worker start to Postgres row, news (GDELT timeout) | 9.0 to 13.6 s |

## What is not verified

- **The live Kalshi API.** Blocked on the build network, and the block was not worked around. Field names, the `min_ts` and `cursor` parameters and newest-first ordering are taken from recorded samples and the public docs. `make live-check` tests exactly these; it has only been run against the stub (where it reports `OK`, and correctly flags the stub's deliberately malformed trade) and against the blocked network (where it reports `request failed`).
- **A live GDELT reply.** GDELT answered HTTP 429 or timed out on every attempt during the build. The parser is tested against the documented shape. The fallback feed **was** run live.
- **News beyond the Federal Reserve when GDELT is down.** The fallback covers one publisher. See "News fallback" below for why, and what it costs.
- **Published times in the fallback feed** are the publisher's statement. For Federal Reserve releases they are the scheduled release time. We record our own fetch time next to each and drop items dated in the future.
- **The default model inside Docker.** The benchmark and the `reasoning_effort` check ran on the Mac's own Ollama. The compose Ollama container has not been run with `nemotron-3-nano:4b`.
- **Kalshi Fed ticker suffixes.** `H0` = hold, `H25` = raise 25 bps, `C25` = cut 25 bps is read from ticker names, not from Kalshi's market rules (blocked). A suffix that is not a multiple of 25 (for example `H26`, likely "more than 25") gets no rule and takes the news path. Check against `rules_primary` on the first live run.
- **The FOMC statement page format.** Parsed from the current federalreserve.gov layout (`monetary<YYYYMMDD>a.htm`, a "For release at" line, and the decision sentence); the tests use a hand-written page in that shape. A changed layout falls back to the news path, with the evidence marked incomplete if the page errors. A meeting that spans two months is matched to the month its statement was released in; whether Kalshi names it the same way is unchecked.
- **Weather observation times.** An observation's time is when it was measured. NWS says observations can appear up to 20 minutes later, so a reading measured just before a move may not have been public yet, and such a move can be called `explained` when it should be `needs_review`. Kept as is by decision; the fix is to record when each observation was first seen, which needs a poller.
- **The station table** in `seed/stations.json` (series ticker → NWS station) is from memory of Kalshi's weather series and needs checking.
- **A decision model inside the worker.** `d3` and `pplx-decider-flash` were measured through a bench-only adapter. The worker has no client for `/v1/systemone`, and no stack run used one.
- **The eval labels.** All 52 pipeline rows and all 51 verify cases are a draft that nobody has reviewed. Every benchmark number is agreement with that draft.
- **CI** (`.github/workflows/ci.yml`) has not run.

## News fallback: source, terms and limits

GDELT is the news source. Its terms (<https://www.gdeltproject.org/about.html>): "all datasets released by the GDELT Project are available for unlimited and unrestricted use for any academic, commercial, or governmental use of any kind without fee." Any use "must include a citation to the GDELT Project and a link to this website". Its search API rate-limits hard, so a fallback exists.

The fallback is the Federal Reserve Board's press-release feed, `https://www.federalreserve.gov/feeds/press_all.xml` (`NEWS_RSS_URL`). Its terms (<https://www.federalreserve.gov/disclaimer.htm>): "Unless otherwise indicated, information on Board's website is in the public domain and may be copied and distributed without permission. Please cite to the Board as the source of the information." Findings carry the feed's host as the source of each item.

Limits:

- It is a list of the latest 20 releases, not a search. The worker keeps an item when its title or category contains any query word of four or more letters. A release that words the event differently is missed, and a loose word can match an unrelated release (the model then has to ignore it).
- It only knows Federal Reserve news. For a politics, sports or company market it returns nothing, and the finding is `needs_review`.
- Because of both, evidence from the fallback never counts as complete.

Other sources that were checked on 10 December 2026 and not used:

| Source | Query or list | Terms | Reachable from the build network | Why not |
|---|---|---|---|---|
| Google News RSS search | Query | The feed itself says: "made available solely for the purpose of rendering Google News results within a personal feed reader for personal, non-commercial use. Any other use of the feed is expressly prohibited." | Yes | Forbidden. Was the default for one commit; removed |
| Bing News RSS search | Query | The feed itself says: "may not be used ... for any purpose other than rendering Bing results within an RSS aggregator for your personal, non-commercial use." | Yes | Forbidden |
| Wikinews (MediaWiki API) | Query | CC BY 4.0, "Contributions must be attributed to Wikinews" (<https://en.wikinews.org/wiki/Wikinews:Copyright>) | Yes | The newest published article is "Wikimedia Foundation closes Wikinews after 21 years", 3 May 2026. No current news |
| GDELT 15-minute files (`data.gdeltproject.org/gdeltv2/`) | List | Same GDELT terms as above: permitted | Yes | The file with article titles is about 5 MB zipped every 15 minutes: a six-hour window is some 120 MB per move, far over the 2 MB cap. The right fix for general news, but as an ingest stream, not a per-move fetch |
| GDELT DOC API, other modes | Query | Permitted | 429, same limiter as the mode already used | No gain |
| SEC press releases RSS | List | Not read: `sec.gov/privacy` and the developer page answered 403 "Request Rate Threshold Exceeded" after three requests | Feed yes, terms no | Terms could not be read from here |
| BLS latest RSS | List | Not read | No: 403 Access Denied | Unreachable |
| The Guardian Open Platform | Query | Not read | 401 "No API key found in request" | Needs a key |

## What is missing before a customer could use it

- Authentication on the API, and TLS/SASL with per-service ACLs on the broker.
- The authenticated Kalshi WebSocket in place of REST polling.
- Account-level data. Without it this can only say whether public information explains a price, not who traded.
- A licensed news source with precise publication times. For weather, the time an observation became public rather than the time it was measured, and NWS forecasts, so that a reading after a move can be `unexplained` rather than always `needs_review`.
- Matching by meaning. Evidence is found by keywords (the GDELT search, the fallback feed's word match) and then kept by time; no embedding model is used, by decision. Add one when a labelled set shows keyword matching missing items that a person would cite.
- Labelled cases to calibrate the detector thresholds and the confidence weights.
- Analyst workflow: assignment, notes, dispositions, and an audit trail of every finding with its inputs.

## Write-up

The three sections below are written by hand by the author. `docs/TRADEOFFS.md` holds the raw material.

### Tradeoffs

_To be written by the author: two of the brief's tradeoff pairs, one paragraph each, with sources._

### Surprises and production risks

_To be written by the author._

### Why this matters

_To be written by the author._

_Note for the author: no public Redpanda case study naming Kalshi was found while preparing this. If the write-up says Kalshi is a Redpanda customer, cite the source for it._
