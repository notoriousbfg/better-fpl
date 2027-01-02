# Do scoring components improve points rankings?

**Decision: keep the current production model.** The fully enriched blend won on mean development RMSE but did not beat the equally trained baseline on the final period. The small ranking difference is not evidence of a statistically significant advantage for either model.

## Reproduce (offline after import)

From the project root, with the three historical caches present (refresh 2025–26 with `go run . import-historical -season 2025-26` if needed), and `training/requirements.txt` installed in the training virtualenv:

```sh
go run ./cmd/backtest-data > /tmp/fpl-frozen.csv
training/.venv/bin/python training/component_backtest.py /tmp/fpl-frozen.csv --report /tmp/fpl-results.json
```

The exporter accepts `-deadlines path.json` with RFC3339 timestamps, e.g. `{"2025-26":{"1":"2025-08-15T17:30:00Z"}}`. The checked-in run used the fallback for all rounds: first recorded kickoff minus 24 hours, **not verified historical deadlines or fixture-list snapshots**. Both sides use identical target fixtures and player pools from the archive. They only use outcomes from strictly earlier rounds with kickoff + 3 hours before the cutoff. GW features are frozen for both legs of a double; training labels must also be available before each evaluation fold starts. Historical squad/fixture membership and eventual position are assumed known, so this tests the scoring models, not a complete simulation of a manager's historical screen.

## Candidates

- Baseline: existing 30 Go feature definitions, recomputed from frozen inputs. This is a **retrained baseline**, not the saved production trees.
- Add three minutes probabilities: five latest eligible fixtures, smoothed with two pseudo-observations from the season-to-date position distribution.
- Add attacking and defensive points: goals, FPL assists, clean sheets and concessions. Estimate signed points in each minutes band from prior position/player outcomes; adjust the rates using team and opponent five-match xG and venue. Historical penalties scored already contribute to goal rates. There are no dated penalty-order or lineup inputs.
- Add saves and defensive contributions; then bonus, cards, own goals, and penalties missed/saved. Each component uses up to 12 recent outcomes in the relevant band with five position pseudo-observations. These are first-pass conditional means, not simulations of match events or bonus ranks. Season-specific rules enter via the audited ledger. Unobserved position/band rates start at zero, a limitation particularly early in the season.
- Standalone component total: sum the signed forecasts and expected appearance points; no extra availability multiplier. This is also evaluated without trees.

Every tree candidate uses the training script's XGBoost/LightGBM configurations, a 50:50 blend and the same fixed 160 boosting rounds. No early stopping on evaluation weeks. Development folds (one fit each): 2024–25 GW20–38; 2025–26 GW1–9 and GW10–19. Select the lowest equally weighted mean fold RMSE, then evaluate the selected model, the baseline and the component sum on 2025–26 GW20–38. All forecasts can use newly completed matches during a fold; the trees do not refit during it.

## Final results (15,572 player-fixtures, 19 gameweeks)

| Model | Fixture MAE ↓ | Fixture RMSE ↓ | Actual points per top-10 pick ↑ |
| --- | ---: | ---: | ---: |
| Baseline blend | 0.9128 | 1.8474 | 4.942 |
| Fully enriched blend | 0.9492 | 1.8499 | 4.900 |
| Component sum | 1.0707 | 1.9157 | 4.621 |

Rankings sum double-gameweek forecasts and outcomes before selecting ten players; the metric does not impose squad or budget constraints. [Full fold metrics](component-backtest-results.json) include signed bias (predicted minus observed) by position and actual minutes band. The enrichment reduced underprediction among actual 60+ minute players, but increased overprediction for nonparticipants and cameos. Minutes alone did not consistently improve development rankings. Do not tune against this final period and call it a fresh holdout.

No files used by `make predict` or `make site` are changed by the experiment. Before any eventual deployment, use new prospective weeks, collect dated team news/lineup proxies, and verify training/inference parity and availability handling. To compare actual selection quality more precisely, retain paired gameweek-level results and evaluate uncertainty across weeks.
