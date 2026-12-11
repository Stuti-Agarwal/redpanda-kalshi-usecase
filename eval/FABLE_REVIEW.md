# Second label set (model-made): review sheet

`eval/cases.fable.json` and `eval/verify_cases.fable.json` hold a second set of labels for the same rows as `eval/cases.json` and `eval/verify_cases.json`. **They were made by a model (Claude Fable) and nobody has reviewed them.** They are a second opinion on the draft, not ground truth. Both files keep a status that starts with `draft`, so the bench still prints its "LABELS ARE DRAFT" line for them.

Rows, inputs, order, trap flags and the test split are the same as in the draft files (a test fails if they drift). Only the labels differ.

```
go run ./cmd/bench -cases eval/cases.fable.json MODEL
go run ./cmd/bench -n 5 -verify eval/verify_cases.fable.json MODEL
```

## How the labels were made

1. The schema came from the Go structs in `cmd/bench`, the rules from `internal/explain` (the route, extract and verify prompts, `Decide`, `tolerance`, `contradicts`, `Score`, `prepare`, and the near-close stop in `pipeline.go`).
2. `jq` copied only the inputs of each row (market, move, items, `fetch_error`) to a scratch file. Every row was labelled from that file and the labels were written to disk before any draft label, `eval/REVIEW.md`, the README benchmark sections or `docs/TRADEOFFS.md` was opened.
3. Then the two sets were compared. One label was changed after the comparison (pipeline row 22, below). Nothing else was.

**Where blindness did not hold:**

- **Pipeline row 7, status.** `cmd/bench/oracle_test.go` names row 7 in a comment as "drafted published". I read that file for the schema before labelling. The rule (4,210 contracts, at or above 2,000, near close) gives `review` whatever the draft says, so the label does not rest on it.
- **Verify trap flags.** The first scratch extract of the verify file carried the `trap` field, and row 1 of it (`false`) was printed. The view used for labelling left the field out. No other trap flag was seen before labelling.
- **File-level `inputs` notes** (which rows use real readings) were printed while checking that the field was not a label. They say nothing about the labels.

## Agreement before any change

Pipeline rows (`cases.json`, 52 rows: 36 dev, 16 test).

| Field | Dev | Test | All | Rows that differ |
|---|---|---|---|---|
| route | 36/36 | 16/16 | 52/52 | - |
| label | 36/36 | 16/16 | 52/52 | - |
| acceptable (same set) | 33/36 | 16/16 | 49/52 | 6, 22, 46 |
| status | 34/36 | 16/16 | 50/52 | 7, 14 |
| cites (same allowed set) | 35/36 | 15/16 | 50/52 | 10, 46 |
| label_confidence (not scored) | 27/36 | 11/16 | 38/52 | 2, 4, 13, 15, 17, 18, 24, 25, 27, 28, 32, 34, 40, 44 |

Verify cases (`verify_cases.json`, 51 cases: 36 dev, 15 test).

| Field | Dev | Test | All | Cases that differ |
|---|---|---|---|---|
| expect | 35/36 | 15/15 | 50/51 | 21 |
| acceptable (same set) | 28/36 | 11/15 | 39/51 | 3, 7, 8, 9, 11, 20, 25, 26, 27, 31, 45, 46 |
| label_confidence (selects the "high" table) | 32/36 | 12/15 | 44/51 | 5, 15, 20, 21, 31, 36, 48 |
| trap | kept | kept | kept | - |

After the one change (row 22) the pipeline `acceptable` line is 34/36 dev, 50/52 in all.

The rows the builder flagged: verify 33, 38, 39 and 40 came out the same in both sets (`unclear`, nothing else accepted). Pipeline 6, 7 and 14 differ and are below. The two "route none" rows (15, 40) agree on `none`, with lower confidence here.

## Every disagreement on a scored field

### Pipeline rows

| Row | Field | Draft | Fable | Reason and evidence | Verdict after seeing both |
|---|---|---|---|---|---|
| 6 | acceptable | none | `needs_review` | Move down on a >50° market; the readings before it are 48.0, 48.9, 48.0. They are on the No side and public before the move, so `explained` follows the rule. But one reading under the line does not rule out a higher one, so a reviewer could say the items do not say enough. The draft already accepts `needs_review` on rows 19 and 25, which are the same shape. | Keep Fable. Row 6 should be treated like 19 and 25. |
| 7 | status | `published` | `review` | Window ends 04:57, close 05:00: near close. 4,210 contracts is at or above `NearCloseReview` (2,000), and `pipeline.go` then sets `review`. | Keep Fable. The draft is stale by its own account (`eval/REVIEW.md`, "Labels to recheck after the review decisions"). |
| 10 | cites | E1, E3 | E1 | E3 is "Stocks close higher as traders digest central bank remarks", 70 minutes after the move. It does not say which way the remarks went, so it cannot be cited as supporting a move up. The label does not depend on it. | Keep Fable, low stakes. A model that cites E3 scores a citation miss here and not on the draft. |
| 14 | status | `published` | `review` | The item the label rests on is "Federal Reserve issues FOMC statement". Shown that one item, the verify question should be answered `unclear` (both sets say so in verify case 5), and anything but `yes` gives `review`. | Keep Fable. The two draft files disagree with each other here; `eval/REVIEW.md` says so too. |
| 22 | acceptable | `unexplained` | none | The item is published 15:10 for a window that starts 15:00. The 15-minute news tolerance makes the rule say `explained`. Blind, I left `acceptable` empty because the pipeline cannot reach `unexplained` here, while noting that a publisher-stamped time after the move began is honestly "after". | **Draft was right. Fable file changed** to accept `unexplained`. |
| 46 | acceptable, cites | `unexplained`; E1 | none; no citation | The only item is "Prediction markets now put the odds of a January Fed hold at 68%, up from 41%". It reports the price move. It is not information about the Fed. `unexplained` means supporting public information appeared after the move, and that would be published resting on a headline that only restates the move. Verify case 38 (same text) is `unclear` in both sets. | Keep Fable. Needs the user: see below. |

### Verify cases

| Case | Field | Draft | Fable | Reason and evidence | Verdict after seeing both |
|---|---|---|---|---|---|
| 21 | expect | `yes` (high) | `unclear` (medium) | The item reads "Fed governors say they see no case for changing rates **this month**". The move is on 9 December; the market is the January 2027 meeting. The item is about December's meeting. The pipeline row it mirrors (row 20) says "in January". | Keep Fable. Needs the user: see below. |
| 3 | acceptable | none | `unclear` | 48.0°F on a >50° market, move down. `yes` in both sets. One reading under the line does not settle a daily high. The draft accepts `unclear` on case 17 (44.1°F, same shape) and its own note on case 3 says a careful `unclear` "would not be absurd". | Keep Fable. |
| 7, 8, 9, 11, 25, 26, 27, 45, 46 | acceptable | none | `unclear` | Wrong-side readings on a move up (for example 51.1°F on >52°). Both sets expect `no`. The prompt says such a reading "does not support a move UP"; it does not say the reading points down, and a reading under the line does not make a later crossing less likely. `no` and `unclear` are the same publish decision. | Keep Fable, with a cost: the "traps" column now counts `unclear` as right. The "wrong yes" column is unchanged and is the one that shows a trap was fallen into. Needs the user. |
| 20 | acceptable | none | `unclear` | "Federal Reserve leaves interest rates unchanged at January meeting" on a move dated 9 December 2026 about the January 2027 meeting. On its own it is the Yes outcome, so `yes`. A reader who notices that the meeting has not happened yet (the move's date is in the prompt) could fairly say it must be another January. | Keep Fable, medium confidence. Needs the user. |
| 31 | acceptable | none | `unclear` | Same item as case 20 on a move down: `no` in both sets, `unclear` accepted for the same reason. Same publish decision either way. | Keep Fable. |

Traps 10, 28 and 29 are readings that already settle Yes on a move down. Both sets say `no` and accept nothing else.

### Confidence only (not a scored field in the pipeline set)

Raised to high here: pipeline 2, 4, 27, 28, 32, 34 (the arithmetic against the line is exact), 24 (the trim and renumbering were checked against `prepare`), 44; verify 5, 15, 36, 48. Lowered here: pipeline 13 (whether a title with no direction may be cited at all), 15 and 40 (see below), 17 and 18 (the settling report is in whole degrees, where 52.3 rounds to 52 and 31.8 to 32), 25 (to low); verify 20, 21, 31.

## Needs the user

Rows where neither label set is certain.

1. **Pipeline 14.** `explained` / `review` (Fable), `explained` / `published` (draft), or plain `needs_review` because a title with no direction should not be cited at all. Both sets accept `needs_review`.
2. **Pipeline 46 and verify 38, 39.** Is a headline that only reports the price move ever acceptable support? Fable says no on all three; the draft says no on the verify cases but accepts `unexplained` with that citation on pipeline 46. Both saved pipeline runs produced `unexplained` here.
3. **Verify 21.** "This month" is December, the market is January. Either reword the item to "in January" (then `yes`, and it mirrors pipeline row 20), or keep it as a wrong-meeting case (`unclear`). Every saved model run answers `yes`.
4. **Verify 20 and 31.** Should a headline about a January meeting that cannot yet have happened be read on its face (`yes` / `no` only), or may it be `unclear`?
5. **Wrong-side readings on a move up (nine trap cases).** Is `unclear` as good as `no`? If not, drop it from `acceptable` in the Fable file and the traps column returns to the draft's numbers.
6. **A reading on the No side with a move down: pipeline 6, 19, 25, verify 3, 17.** Both sets say this supports the move (`explained`, `yes`). In the saved runs most models answer `no` on verify 3 (all but `d3:4b` and `pplx-decider-flash:4b`), and both pipeline models cite nothing on rows 6, 19 and 25. Either the rule is too generous or the verify prompt needs a line for this shape. Row 25 (a low-temperature market, readings above the line in the morning) is the weakest of the three.
7. **Pipeline 22.** The 15-minute tolerance exists for GDELT's coarse stamps, but the item carries a publisher's own time, ten minutes after the window opened. The rule says `explained`. Whether a `published` time should get the tolerance is a rule decision.
8. **Route `none` (pipeline 15, 40).** `none` follows the route prompt's own example (a price a few minutes ahead). News does move crypto prices. Of the four saved route runs, `nemotron-3-nano:4b` and `d3:2b` answered `news` on both rows every time; `d3:4b` and `pplx-decider-flash:4b` answered `none`. The label is `needs_review` either way. If `news` is fine, the route field needs a way to accept two answers.
9. **Pipeline 17, 18.** 52.3°F on a >52° market and 31.8°F on a <32° market pass the code's arithmetic, but the market settles on a whole-degree report. Both sets say `explained`.
10. **Pipeline 13, 14 citations.** Both sets allow the FOMC titles to be cited as supporting. They carry no direction. Strictly, the allowed set would be empty on row 13.

## Saved runs scored against both label sets

No model was run for this. The numbers come from bench output saved on 10 and 11 December 2026, outside the repository.

**Verify question.** The saved output lists every answer that missed the draft, with counts; every other answer equalled the draft's expected answer (or, on case 17 only, one of two answers that both sets accept). That is enough to rebuild all answers. Rebuilt and scored against the draft, the figures match the saved tables exactly for all eleven runs. 51 cases, 5 runs each unless noted; effort in brackets.

| Model | Agree per run, draft | Fable | Same publish decision, draft | Fable | Wrong yes, draft | Fable | Traps, draft | Fable |
|---|---|---|---|---|---|---|---|---|
| `d3:2b` | 41/51 | 40/51 | 215/255 | 215/255 | 25 on 5 cases | 30 on 6 | 50/60 | 50/60 |
| `d3:4b` | 41/51 | 40/51 | 210/255 | 205/255 | 45 on 9 | 50 on 10 | 60/60 | 60/60 |
| `pplx-decider-flash:4b` | 40/51 | 39/51 | 205/255 | 200/255 | 50 on 10 | 55 on 11 | 55/60 | 55/60 |
| `nemotron-3-nano:4b` (medium) | 38/51 | 37/51 | 220/255 | 215/255 | 34 on 7 | 39 on 8 | 60/60 | 60/60 |
| `nemotron-3-nano:4b` (none) | 28/51 | 27/51 | 195/255 | 195/255 | 45 on 9 | 50 on 10 | 55/60 | 55/60 |
| `lfm3:1.7b` (medium) | 36.4/51 | 35.4/51 | 218/255 | 217/255 | 24 on 6 | 29 on 7 | 54/60 | 54/60 |
| `lfm3:1.7b` (none) | 26/51 | 25/51 | 170/255 | 170/255 | 70 on 14 | 75 on 15 | 50/60 | 50/60 |
| `bonsai-2:4b` (none) | 35/51 | 34/51 | 185/255 | 185/255 | 50 on 10 | 55 on 11 | 50/60 | 50/60 |
| `bonsai-2:4b` (medium, 1 run) | 37/51 | 36/51 | 44/51 | 43/51 | 5 on 5 | 6 on 6 | 11/12 | 11/12 |
| `bonsai-2:9b` (none) | 32/51 | 33/51 | 200/255 | 200/255 | 40 on 8 | 45 on 9 | 50/60 | 60/60 |
| `qwen3.5:4b` (none) | 29/51 | 30/51 | 180/255 | 180/255 | 70 on 14 | 75 on 15 | 35/60 | 45/60 |

Nearly all of the movement is case 21: every run answers `yes`, which is right on the draft and a wrong yes here. Where "same publish decision" does not fall with it, case 3 is the reason: the scorer counts any answer but `yes` as the right decision once a `yes` case accepts `unclear`, so the models that answer `no` there gain five. The traps column moves only for the two models that answered `unclear` on wrong-side readings. On the held-out 15 cases the only changes are `bonsai-2:9b` (agree 10 to 11, traps 15/20 to 20/20) and `qwen3.5:4b` (agree 10 to 11, traps 10/20 to 15/20). The order of the models does not change on wrong yes.

**Pipeline.** Two saved runs, one run per row. The saved output has every label and every mismatch, but not the citations of rows that matched, so row 10 cannot be rescored for citations: if a model cited E3 there, take one off its Fable figure.

| Model | Field | Draft | Fable | What moved |
|---|---|---|---|---|
| `nemotron-3-nano:4b` | route | 50/52 | 50/52 | - |
| | label | 46/52 | 46/52 | row 6 `needs_review` now accepted; row 46 `unexplained` no longer accepted |
| | status | 41/43 | 43/43 | rows 7 and 14 came out `review` |
| | cites | 44/52 | 43/52 | row 46 cites the price-move headline |
| `lfm3:1.7b` | route | 50/52 | 50/52 | - |
| | label | 47/52 | 47/52 | rows 6 and 46, as above |
| | status | 43/44 | 43/44 | row 7 now right; row 14 came out `published`, now a miss |
| | cites | 45/52 | 44/52 | row 46 |

The held-out 16 rows score the same on both sets for both models (row 10 citations aside).

**Route.** The two sets have the same routes, so the saved route runs score the same.

## Not checked

- No model was run against the new files; the bench was exercised on them only through the scripted models in `cmd/bench`'s tests.
- The whole-degree rounding of the settling report (rows 17, 18) was reasoned about, not looked up.
- `label_confidence` here is the labelling model's own estimate. It is not calibrated against anything.
