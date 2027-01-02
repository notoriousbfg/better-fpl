# Experimental penalty pathway

Offline, Python 3.10+, standard library only. The output is **direct penalty points per player-fixture**, not a total-points forecast or a ranking change.

```sh
python3 -m unittest discover -s training -p 'test_penalty_model.py' -v
python3 training/penalty_model.py evaluate training/penalty_synthetic_events.json
python3 training/penalty_model.py forecast training/penalty_synthetic_events.json 2025-26 904
python3 training/penalty_model.py snapshot \
  data/snapshots/2026/20270102T163304.013760395Z-gw20.json.gz \
  training/penalty_snapshot_example.json
```

## What the local data supports

The local historical caches cover 380 distinct fixtures each (29,725, 27,283, 29,747 rows in 2023–24 through 2025–26). They contain `penalties_missed` and `penalties_saved` (recorded totals: 11/8, 14/14, 15/11) but no scored-penalty/award label or dated taker orders. The raw cache has 380 fixture records (180 marked finished), bootstrap metadata for 695 players, and 695 summary files. Fixture stats and summaries likewise lack the scored-penalty/award label; fixture stats aggregate misses and saves without linking them to an attempt. Do **not** add misses and saves to count awards, or infer scored penalties from goals, xG, or scores. Current bootstrap order is not historical order. Three tracked deadline snapshots cover one target only (2026–27 GW20), enough for an example but not a backtest.

## Model and scoring

- **Awards:** estimate the expected count per attacking team-fixture as `(20 × 0.14 + prior awards) / (20 + prior team-fixtures)`, including zeros and multiple awards. The separate probability of at least one uses a Poisson approximation.
- **Takers:** each pre-deadline scenario describes who is on the pitch at the moment of a possible penalty. Assign it to the highest ranked eligible candidate (rank 1 is highest). Sum scenario mass to get each taker's share conditional on an award. Keep the unresolved share; don't redistribute it to known takers. The keeper has a separate presence distribution.
- **Outcomes:** pool same-season event history for a three-way goal/save/other miss probability with 20 pseudo-attempts at **78% / 15% / 7%**. All priors are assumptions, not estimates from the local caches. The team award rate is independent of lineups and the outcome mix does not depend on taker or keeper identity.
- **Points:** multiply award rate, player share, outcome probability, and FPL points. A goal earns GK/DEF/MID/FWD **10/6/5/4** (GK **6** in 2023–24); either kind of miss costs the taker **2**, and a save gives the opposing keeper **5** even when the taker is unresolved. This does not model winning-penalty assists, rebounds, ordinary save thresholds, clean sheets, goals conceded, or bonus/BPS effects.

**Do not add this to production points or any opaque forecast.** Goals from penalties are already counted in all-goal components; misses and saves may already be counted in their own components or learned in a total-points model. `combine_points` accepts only a baseline explicitly excluding all three *direct* terms, or an inclusive baseline with its own signed direct terms supplied for subtraction before replacement. Those must refer to the same player-fixture and scoring rules; the caller must verify that the decomposition is real. This is not an adjustment for indirect effects.

## Explicit event contract

See [`training/penalty_synthetic_events.json`](../training/penalty_synthetic_events.json) for a complete input. The top-level keys are `schema: "penalty-events-v1"`, `coverage: "complete_including_zero"`, `kind: "synthetic"` or `"observed"`, and `fixtures`. Coverage is a data-producer assertion: include **all** fixtures in the declared sample, not just matches with penalties; the validator cannot detect omitted fixtures or false timestamps.

- Each fixture has `season` (`YYYY-YY`), a season-scoped positive integer `fixture`, a positive integer `gameweek`, `inputs_at`, `deadline`, `kickoff`, and both `sides`. Use offset-bearing timestamps with `inputs_at < deadline < kickoff`. Only use information genuinely available at `inputs_at`. Fixtures in a gameweek share the same deadline and input timestamp, including both legs of a double. The model fits only same-season, earlier-gameweek fixtures with `results_available_at < inputs_at`.
- Each side contains `team`, `candidates` (`player`, `rank`, `position`: `GK/DEF/MID/FWD`), `keepers` (player IDs), and `scenarios` (`p`, `on`: ranked player IDs on pitch, `keeper`: a listed ID or `null` for other/unknown). IDs use the same season's FPL namespace. Scenarios must sum to 1; ranks may have gaps but not ties. Never populate forecast scenarios with realized minutes or lineups learned after the cutoff.
- A completed fixture has `results_available_at` (when its full checked labels were available, after kickoff) and `awards`, which must be explicitly `[]` for zero awards. An unlabeled target omits both fields. Each event is one final, officially taken regulation/stoppage-time penalty with a unique fixture-local string `award`, attacking `team`, `taker`, `taker_position`, `outcome` (`goal`, `saved`, `miss`), and `keeper` (opposing keeper ID only for `saved`; otherwise `null`). Count a retaken award once using the final official attribution; exclude voided decisions, invalidated attempts and shootouts. A saved kick is one event, not a second miss event. The actual taker or keeper may be unlisted in the forecast. No archive-to-event inference is attempted.

## Reproducible checks, not evidence of skill

The synthetic evaluation covers **3 completed fixtures / 6 team-fixtures / 3 awards**. Rolling vs fixed prior: Poisson count NLL **1.279 / 1.239**, outcome log loss **1.633 / 1.602**, taker log loss **0.572 / 0.572**, direct points MAE **1.395 / 1.371**. The taker metric pools unlisted takers into one category and caps zero-probability loss at `-log(1e-12)`; the MAE uses the union of modeled and actually attributed players, not the full player pool. This checks execution and accounting, not historical predictive skill.

The snapshot example uses the real checked-in Jan 2, 2027 16:33 UTC capture (before the Jan 5, 18:00 UTC GW20 deadline), with Arsenal–Brentford fixture 191 and position/keeper role metadata transcribed from the undated raw cache as static example inputs, not a verified deadline fixture list. Orders and player statuses come from the dated snapshot. Candidate and keeper presence probabilities are hand-set, not API appearance chances or actual lineups. The adapter assumes independent outfield presence and one categorical keeper per side; the event contract can represent correlated scenarios. With **zero fitted events**, it gives Saka **+0.388** direct expected points (80% taker share), Thiago **+0.319** (85%), and Raya and Kelleher **+0.100** each. Collect complete event labels and freeze dated availability inputs before attempting a real rolling evaluation.
