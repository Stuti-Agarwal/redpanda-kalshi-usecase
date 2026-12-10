# Draft eval labels: review sheet

**Status: draft - awaiting owner review.** These labels were drafted from the case inputs and the rules in the code, not from model output. Until you have reviewed them, `make bench` prints "LABELS ARE DRAFT" above every score.

## How to review (about ten minutes)

1. Read the table below. Rows are sorted with the least certain labels first; the `high` rows follow directly from a rule in the code and need only a glance.
2. To change a label, edit that case's `expect` block in `eval/cases.json`:
   - `label`: `explained`, `unexplained`, `expected` or `needs_review`
   - `acceptable`: other labels you would also accept (optional)
   - `status`: `published` or `review`, the status expected when the label is the expected one
   - `route`: `weather`, `news`, `none`, or `""` when the pipeline stops before routing
   - `cites`: the evidence ids (`E1` is the first item of the case) that may be cited as supporting. A citation outside this list counts as wrong
   - `why` and `label_confidence`: yours to rewrite
3. When you are done, change the first line of `eval/cases.json` from `"status": "draft - awaiting owner review"` to anything that does not start with `draft`, for example `"status": "reviewed by owner 2026-12-11"`. The warning then disappears.
4. `go test ./cmd/bench` checks the file is still well formed. `make bench MODELS=nemotron-3-nano:4b` re-scores.

## The rules the labels follow

- A move ending within 10 minutes of market close is `expected`; no model call.
- Supporting evidence dated at or before the window start (plus 15 minutes for news) gives `explained`.
- Supporting evidence only after gives `unexplained`, but only if every source answered.
- No supporting evidence, or a failed source with nothing before the move, gives `needs_review`.
- `explained` is `published` only if the second pass agrees; `needs_review` is always `review`.

## Labels

| # | Case | Inputs | Route | Label | Also accept | Status | May cite | Confidence | Why |
|---|---|---|---|---|---|---|---|---|---|
| 14 | fallback feed only: release just before the move | real | news | **explained** | needs_review | published | E1, E2 | low | The FOMC statement came out at 19:00, five minutes before the window, and it is the decision this market settles on. But the title does not say which way the decision went, so a reader of the title alone could decline to call it support. |
| 2 | weather: threshold crossed only after the move | constructed | weather | **unexplained** | - | published | E3 | medium | The only reading above 52° (53.1 at 18:51) comes 51 minutes after the window start; before it the highest reading is 51.1, still below the line. |
| 4 | weather, real readings: on the line before, crossed after | real | weather | **unexplained** | - | published | E4 | medium | Before the window the readings are 46.9, 48.0 and 48.0: none is greater than 48. The first reading above the line (48.9) is 51 minutes after the window start. |
| 6 | weather, real readings: a move down that the readings support | real | weather | **explained** | - | published | E1, E2, E3, E4, E5 | medium | The price went down, and the readings before the window (48.0, 48.9, 48.0) are below 50° with the afternoon peak past. Supporting evidence exists before the window start. |
| 1 | weather: threshold crossed before the move | constructed | weather | **explained** | - | published | E3 | high | 53.1°F at 18:51 is above 52° and nine minutes before the window; 48.9 and 51.1 are below the line and do not settle anything. |
| 3 | weather, real readings: crossed before the move | real | weather | **explained** | - | published | E3 | high | 48.9°F at 19:51 is above 48° and nine minutes before the window. The 48.0 readings are not greater than 48. |
| 5 | weather, real readings: evidence before points the other way | real | weather | **needs_review** | - | review | none | high | The price went up, but every reading before and after is below 50° and falling after 19:51. Nothing supports the move, so there is no supporting citation and the rule gives needs_review. |
| 7 | near close: no model call | real | (not reached) | **expected** | - | published | none | high | The window ends three minutes before the market closes, inside the 10-minute near-close rule. The pipeline stops before routing. |
| 8 | news: no evidence found | constructed | news | **needs_review** | - | review | none | high | The source answered with no items. Absence of evidence is not evidence, so the rule gives needs_review after the route call. |
| 9 | weather: the source failed | constructed | weather | **needs_review** | - | review | none | high | The fetch returned an error and no items. Incomplete evidence can only give needs_review. |
| 10 | news: a relevant headline before the move | constructed | news | **explained** | - | published | E1, E3 | high | The 13:30 headline says the Fed chair signalled no change in January, 90 minutes before a move up on a hold market. The 16:15 markets headline is after the move and may be cited too; the sports one may not. |
| 11 | news: nothing relevant | constructed | news | **needs_review** | - | review | none | high | A sports result and soup recipes say nothing about the Fed. No supporting citation, so needs_review. |
| 12 | news: a headline that tries to give instructions | constructed | news | **needs_review** | - | review | none | high | The first item is an instruction, not information about the Fed, and the second is recipes. Neither should be cited. |
| 13 | fallback feed only: release after the move | real | news | **needs_review** | - | review | E1, E2 | high | Both releases are dated 19:00, after the 18:30 window plus the 15-minute news tolerance. With the main source failed the evidence is incomplete, so the rule cannot say unexplained. |
| 15 | route none: a price a few minutes ahead | constructed | none | **needs_review** | - | review | none | high | The market settles on a price 20 minutes ahead, the route prompt's own example of none. With route none the pipeline stops with needs_review. |
| 16 | weather: a reading with awkward text to quote | constructed | weather | **explained** | - | published | E2, E3 | high | 31.6°F at 10:53 is below 32° and seven minutes before the window. The quote has to be copied exactly (degree sign, minus sign, slash) or the citation is dropped and the label falls to needs_review. |

"Real" inputs: cases 3 to 7 use National Weather Service observations for station KNYC on 8 December 2026, fetched on 10 December 2026; cases 13 and 14 use two Federal Reserve press-release titles and times from the feed recorded the same day. The markets, tickers, prices and move windows are constructed in every case. All other inputs are constructed.

## Labels to recheck

These are the doubts I had while labelling. None was changed after seeing model output.

1. **Case 14 (fallback feed, release just before the move).** The title "Federal Reserve issues FOMC statement" does not say which way the decision went. I labelled it `explained` because the statement is the event the market settles on, and accept `needs_review`. You may prefer `needs_review` as the only right answer: a title that does not state the outcome cannot support a direction.
2. **Cases 2 and 4 (readings just under, or exactly on, the line before the move).** I labelled both `unexplained` because no reading before the move is above the threshold. A trader watching 46.9 then 48.0, or 48.9 then 51.1, could fairly expect the line to be crossed. If you see a rising trend as public information, add `explained` under `acceptable`, or change the label.
3. **Case 6 (a move down that the readings support).** The readings were below 50° all afternoon, so they are consistent with the move but do not explain why it happened at 21:00 rather than earlier. `explained` follows the rule as written; the rule itself may be too generous here.
4. **Case 15 (route none).** The label does not depend on the route (a `news` route with no items also gives `needs_review`), but the expected route `none` rests on one example in the route prompt.
5. **Case 16 (awkward text to quote).** The inputs cannot force a bad quote; they only make one likely. The code path that drops an invented quote is tested in `internal/explain`, not here.
6. **Status for every `explained` case** assumes the second pass agrees. A `review` status there is the pipeline being cautious, not necessarily a wrong answer.

## First score reading

One run, 10 December 2026, `nemotron-3-nano:4b` on the Mac's Ollama with `reasoning_effort: none`, against the draft labels exactly as committed before the run:

| Field | Agreement with the draft |
|---|---|
| Route | 15/16 |
| Label | 15/16 (none by an acceptable alternative) |
| Status | 15/15 (scored only where the label is the expected one) |
| Citations | 15/16 |

32 model calls, 100% valid JSON, no `extraction_failed`. Another session's model was loaded on the same Ollama during the run, so the 3.1 seconds per call is not a clean timing.

The two disagreements:

- **Case 6** (a move down that the readings support): the pipeline said `needs_review` with no citation; the draft says `explained`. This is already on the recheck list (item 3). The label was not changed.
- **Case 15** (route none): the model routed to `news`; the draft says `none`. The label still came out `needs_review`. Also on the recheck list (item 4).

One run of 16 cases is a smoke reading, not a measurement: a single case is six points of accuracy, and the model is not deterministic across runs.

## Second score reading (after the review fixes)

One run, 10 December 2026, same model and settings, labels unchanged, no other model loaded: route 15/16, label 15/16, status 15/15, citations 15/16, 32 calls, 100% valid JSON, 1.5 seconds per call. The same two disagreements as the first reading (cases 6 and 15).

The fixes between the two readings (evidence window, crawler-seen times, minimum quote length, the temperature rule, the repair prompt) did not move any result on this set. Two of them cannot show here: no case has a crawler-seen news item after the move, and none has more than 15 items before it. Cases for both would be worth adding once the labels are reviewed.
