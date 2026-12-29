# Better FPL

Machine-learning predictions of Fantasy Premier League player points for the
next gameweek, published as a static GitHub Pages site.

Unlike heuristic tools that lean on the FPL API's own aggregated signals
(form, ICT index, ep_next), this project trains **XGBoost** and **LightGBM**
gradient-boosted models on **raw per-match player data** scraped from the FPL
API: minutes, goals, assists, xG, xA, BPS, bonus, clean sheets, creativity,
influence and threat — turned into rolling windows and per-90 rates.

## Architecture

```
FPL API ──scrape──▶ data/raw ──dataset──▶ train.csv + predict.json   (Go)
                                              │
                              training/train.py (Python: XGBoost + LightGBM)
                                              │
                                    models/{xgb_model.json, lgb_model.txt}
                                              │
                    predict (pure-Go tree inference) ──▶ predictions.json
                                              │
                          site (embedded frontend) ──▶ public/ ──▶ GitHub Pages
```

- **Go** does everything at runtime: scraping, feature engineering, model
  inference (a from-scratch traversal of the exported boosted trees, verified
  against the native libraries) and site generation. No cgo, no dependencies.
- **Python** is used only to *train* the models (`training/train.py`), with a
  chronological holdout for honest metrics before retraining on all data.
- **GitHub Actions** (`.github/workflows/update-predictions.yml`) reruns the
  whole pipeline on a daily cron and deploys `public/` to Pages.

## Features

Per player-match the model sees 27 features built only from data available
*before* kick-off:

- context: position, home/away, fixture difficulty (FDR)
- rolling raw form: minutes/points/BPS/influence/creativity/threat (last 3),
  goals/assists/xG/xA/clean sheets/goals conceded/start rate (last 5)
- season-to-date: apps, minutes, and per-90 rates for goals, assists, xG, xA,
  points, BPS

Training data is every completed player-match of the live season: the FPL
API exposes match-level rows only for the current season (its
`history_past` block holds per-season aggregates), so the dataset starts at
~11k rows and grows by ~600 rows per gameweek — retraining on the daily cron
keeps it fresh. Missing values are native to both models (NaN) — e.g. rolling
stats for players who haven't featured yet.

The site shows predicted points per model, the 50/50 ensemble blend, and
**expected points** (blend × chance of playing), with search, position/sort
filters and a detail drawer showing every raw model input per player.

## Usage

```sh
make scrape     # download raw API data (~700 requests, cached in data/raw)
make dataset    # build data/train.csv + data/predict.json
make train      # Python: train + export both models (needs training/.venv)
make predict    # Go inference -> data/predictions.json
make site       # render static site -> public/
make verify     # assert Go inference == native XGBoost/LightGBM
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
- Blank gameweeks: players with no fixture get NaN context features and are
  flagged on the site. Double gameweeks are flagged (2x) but predicted for a
  single fixture in v1.
- The FPL API is unofficial and unauthenticated; scrape politely (the client
  is rate-limited to ~6 concurrent requests).
