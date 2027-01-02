# Better FPL

Machine-learning predictions of Fantasy Premier League player points for the
next gameweek and a three-gameweek outlook, published as a static GitHub Pages
site.

Unlike heuristic tools that lean on the FPL API's own aggregated signals
(form, ICT index, ep_next), this project trains **XGBoost** and **LightGBM**
gradient-boosted models on **raw per-match player data** from the official FPL
API and the vaastav historical mirror: minutes, goals, assists, xG, xA, BPS,
bonus, clean sheets, creativity, influence and threat — turned into rolling
windows and per-90 rates.

## Architecture

```
FPL API ──scrape──▶ data/raw ────────┐
                                     ├─dataset──▶ train.csv + predict.json
vaastav ──import──▶ data/historical ─┘                     │
                                                            ▼
                              training/train.py (Python: XGBoost + LightGBM)
                                                            │
                                                  models/{xgb_model.json, lgb_model.txt}
                                                            │
                          predict (pure-Go tree inference) ──▶ predictions.json
                                                            │
                                site (embedded frontend) ──▶ public/ ──▶ GitHub Pages
```

- **Go** does everything at runtime: scraping, historical import, feature
  engineering, model inference (a from-scratch traversal of the exported
  boosted trees, verified against the native libraries) and site generation.
  No cgo or third-party dependencies. Historical caches live in the ignored
  `data/historical/` directory.
- **Python** is used only to *train* the models (`training/train.py`), with a
  chronological holdout for honest metrics before retraining on all data.
- **GitHub Actions** (`.github/workflows/update-predictions.yml`) reruns the
  whole pipeline on a daily cron and deploys `public/` to Pages.

## Features

Per player-match the model sees 30 features built only from data available
*before* kick-off:

- context: position and home/away
- rolling raw form: minutes/points/BPS/influence/creativity/threat (last 3),
  goals/assists/xG/xA/clean sheets/goals conceded/start rate (last 5)
- season-to-date: apps, minutes, and per-90 rates for goals, assists, xG, xA,
  points, BPS
- derived fixture difficulty: opponent mean xG for/against over their last
  five matches, plus goal and xG differences from the reverse fixture

Training data combines 2023-24, 2024-25, 2025-26 and the live season (~98k
rows at import time). The official API exposes match-level rows only for the
current season, so `make import-historical` backfills earlier seasons from
vaastav; the live dataset then grows by roughly 600 rows per gameweek.
Missing values are native to both models (NaN), such as rolling stats for
players who have not featured yet.

Official FDR remains visible as fixture context on the site but is not a model
input. The historical mirror retains later FDR snapshots rather than
point-in-time ratings, while the derived difficulty features use only data
available before each match.

The site shows predicted points per model, the 50/50 ensemble blend, and
**expected points** (blend × chance of playing, and the default sort). It also
shows **3-week average predicted points** (the mean weekly blend over the target
and following two gameweeks). Double gameweeks are scored fixture by fixture and
summed into weekly totals. Search, position/sort filters and a detail drawer expose
model inputs, availability-adjusted 3-week average expected points and per-fixture
prediction breakdowns. The gameweek scatter plot keeps expected points on the
vertical axis and uses the selected sort metric on the horizontal axis. With the
default expected-points sort, it compares against the standalone component
estimate instead; the dashed line marks where the two estimates agree. The shaded
box marks the filtered players’ top 5% on both axes by default. Price uses the
bottom 50% on X, while ownership uses a fixed cutoff of 20% or less. Both keep
the top 5% on Y. Hovering over a player shows their (X, Y) values.
The same filters apply to the
[experimental bonus probabilities view](docs/bonus-model.md),
which shows the chance of 0–3 bonus points in each fixture without changing rankings.

### Scope, Analyse and Compare

The site also has a shortlist workflow for choosing a handful of players:

- **Scope** maps each team's attacking direction against its opponent. The
  horizontal axis is team xG + xA per match and the vertical axis is opponent
  xG conceded per match. Both use up to five completed team matches strictly
  before kickoff. These are descriptive browsing indicators, not forecasts or
  ranking inputs. Matchups are colour-coded relative to the gameweek means as
  a browsing aid. Selecting one immediately opens Analyse scoped to the
  attacking team; there is no separate below-the-fold matchup panel.
- **Analyse** retains the forecast scatter and filterable player table. A team
  dropdown controls the scope, and a persistent banner names the selected team,
  any originating matchup and its next three fixtures with official FDR. Open a
  player for the full evidence drawer, or use the shortlist button on a card or
  row.
- **Compare** puts up to six shortlisted players side by side. It exposes minutes,
  availability, attacking involvement, price and forecasts over the same
  horizon. It deliberately does not declare a winner from tiny forecast
  differences.

The shortlist is stored in browser local storage and reset when the target
gameweek changes. Lists saved under the previous basket key are migrated on
first use. This is a personal shortlist, not a squad optimizer: it does
not know your actual team and does not validate budget, formation, club limits
or transfers.

## Usage

```sh
make scrape     # download raw API data (~700 requests, cached in data/raw)
make import-historical  # cache 2023-24 through 2025-26 from vaastav
make dataset    # build data/train.csv + data/predict.json
make train      # Python: train + export both models (needs training/.venv)
make predict    # Go inference -> data/predictions.json
make site       # render static site -> public/
make verify     # check native inference, weekly totals + 3-week averages
make serve      # preview at http://localhost:8080
```

First-time Python setup:

```sh
python3 -m venv training/.venv
training/.venv/bin/pip install -r training/requirements.txt
```

Or run the whole thing (after training once): `make pipeline`.

### FPL news, availability and set-piece snapshots

`go run . snapshot` makes one fresh request to the official FPL `bootstrap-static` endpoint. A normal `scrape` also archives the bootstrap it fetched. Captures are compressed, append-only files under `data/snapshots/<season-start-year>/`, with the UTC observation time and upcoming GW in the filename. The daily GitHub workflow commits the capture on `main` (requires Actions write access and branch rules allowing the push). For more coverage near a deadline you can run the lightweight snapshot command more often. Do not use file modification times to backfill old captures.

Run `go run . site` after a capture to refresh the player drawers without retraining or reranking. Each drawer shows the latest same-season FPL report and the last capture strictly before the target deadline when that GW was upcoming. If none exists, it says so. Times are observation times, not a claim that the data remained unchanged until the deadline. Availability percentages are tied to FPL’s current/next event flags; missing values and unlisted set-piece ranks remain unknown. News and duty order are display context, not new model inputs.

### Player drawer: component estimate

`make dataset predict site` regenerates the target-gameweek component total and its six signed categories alongside the ensemble prediction. It uses the standalone minutes-band and fixture-adjustment method from the backtest, not the enriched tree candidate. Doubles sum both fixtures; blanks score zero. FPL availability and set-piece ranks are not additional multipliers. Ranking and the three-week forecast still use the existing ensemble.

### Offline component experiment

See [the component backtest](docs/component-backtest.md) for reproduction commands, deadline assumptions and held-out results. The experiment does not change site rankings.

### Auditing component labels (offline)

Run `python3 training/scoring_audit.py data/historical/2025-26.json` for a
per-position reconciliation of the cached player-fixture outcomes. It reports
signed component totals, incomplete rows, unexplained points (official minus
known components), and example residuals. This is a label audit, not a source
of same-fixture prediction inputs. Test with `python3 -m unittest training.test_scoring_audit`.

In the current caches, all 29,725 rows for 2023–24 and all 27,283 player rows
for 2024–25 reconcile. Refresh older 2025–26 caches with `go run . import-historical -season 2025-26` to retain `defensive_contribution`. With this field all 29,747 rows reconcile, including 2,834 defensive-contribution points. Missing outcomes are not inferred from the residual. The audit checks normalized caches; it cannot detect optional source fields already defaulted to zero during import.

`python3 training/minutes_forecast.py data/historical/*.json` evaluates an offline three-band minutes forecast against a position-only prior. Pass `--csv /tmp/minutes.csv` to export features keyed by season, round, element and fixture. Both estimates use prior rounds only, freezing the whole target gameweek 24 hours before its first recorded kickoff (a proxy rather than an archived deadline). The player estimate blends the last five available fixture outcomes with two pseudo-observations from the position prior. This is a component benchmark, not a test of total-points improvement.

## Notes

- Predictions are point estimates with a holdout MAE of roughly a couple of
  points per player-match; individual gameweeks are noisy. Treat rankings as
  a signal, not gospel.
- The target is the earliest unfinished gameweek with a future deadline.
  Fixtures marked neither finished nor provisionally finished are excluded from
  training and rolling features; the site displays any skipped gameweeks rather
  than treating them as played.
- The prediction horizon is the target plus the following two gameweeks,
  shortened at season end. Each week reuses the current completed form with every
  fixture; it is not a recursive simulation of future form. The 3W averages divide
  by the actual number of horizon weeks, not fixtures.
- Availability probabilities are used only for the API's current/next rounds.
  For later target or horizon rounds, expected points fall back to FPL player
  status and the site displays a warning instead of reusing another round's
  probability. The same round availability is applied to each fixture in a double.
- Blank gameweeks: players with no fixture get NaN context features and score
  zero for that week; blank weeks remain in the 3-week average denominator and
  are flagged on the site.
- Double gameweeks: every fixture gets its own context features and prediction.
  Fixture predictions are summed into that week's totals, so a double can raise
  the 3W weekly average.
- The FPL API is unofficial and unauthenticated; scrape politely (the client
  is rate-limited to ~6 concurrent requests).
- Historical rows come from `vaastav/Fantasy-Premier-League`. Its license
  states that the data remains the property of fantasy.premierleague.com and
  understat.com; treat the import as personal, non-commercial use.
