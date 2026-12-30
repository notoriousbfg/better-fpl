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
prediction breakdowns.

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
