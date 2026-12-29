#!/usr/bin/env python3
"""Train XGBoost + LightGBM models predicting FPL player points per match.

Reads  : data/train.csv, data/features.json   (produced by `go run . dataset`)
Writes : models/xgb_model.json, models/lgb_model.txt, models/meta.json
         (consumed by `go run . predict`)

The holdout is strictly chronological: the most recent gameweeks are kept out
of training, metrics are reported on them, then both models are retrained on
all data with the tuned iteration counts for deployment.
"""

import json
import sys
from datetime import datetime, timezone
from pathlib import Path

import numpy as np
import pandas as pd
import xgboost as xgb
import lightgbm as lgb
from sklearn.metrics import mean_absolute_error, root_mean_squared_error

ROOT = Path(__file__).resolve().parent.parent
DATA = ROOT / "data"
MODELS = ROOT / "models"

HOLDOUT_GW = 3  # most recent gameweeks kept out of training for metrics

XGB_PARAMS = dict(
    objective="reg:squarederror",
    max_depth=6,
    learning_rate=0.05,
    subsample=0.8,
    colsample_bytree=0.8,
    min_child_weight=5,
    reg_lambda=1.0,
    tree_method="hist",
    n_estimators=600,
)

LGB_PARAMS = dict(
    objective="regression",
    num_leaves=63,
    learning_rate=0.05,
    subsample=0.8,
    subsample_freq=1,
    colsample_bytree=0.8,
    min_child_samples=40,
    reg_lambda=1.0,
    verbose=-1,
    n_estimators=600,
)


def season_sort_key(season: str) -> str:
    # "current" is the live season and always sorts last.
    return "9999/99" if season == "current" else season


def metrics(y_true, y_pred):
    return {
        "mae": float(mean_absolute_error(y_true, y_pred)),
        "rmse": float(root_mean_squared_error(y_true, y_pred)),
    }


def main():
    features = json.loads((DATA / "features.json").read_text())["features"]
    df = pd.read_csv(DATA / "train.csv")
    missing = [f for f in features if f not in df.columns]
    if missing:
        sys.exit(f"train.csv is missing feature columns: {missing}")

    df["season_key"] = df["season"].map(season_sort_key)
    df = df.sort_values(["season_key", "round"]).reset_index(drop=True)

    # Chronological holdout: last HOLDOUT_GW rounds of the newest season.
    latest_season_key = df["season_key"].iloc[-1]
    latest_season = df["season"].iloc[-1]
    rounds = sorted(df.loc[df["season_key"] == latest_season_key, "round"].unique())
    cutoff_round = rounds[-HOLDOUT_GW] if len(rounds) > HOLDOUT_GW else rounds[0]
    holdout = (df["season_key"] == latest_season_key) & (df["round"] >= cutoff_round)
    train, valid = df[~holdout], df[holdout]
    print(f"rows: {len(df)} total, {len(train)} train, {len(valid)} holdout "
          f"({latest_season} GW{cutoff_round}+)")

    X = features
    dtrain = xgb.DMatrix(train[X], label=train["total_points"])
    dvalid = xgb.DMatrix(valid[X], label=valid["total_points"])

    # --- XGBoost: early stop on holdout to pick n_estimators ---
    xgb_eval = {}
    booster = xgb.train(
        {k: v for k, v in XGB_PARAMS.items() if k != "n_estimators"},
        dtrain,
        num_boost_round=XGB_PARAMS["n_estimators"],
        evals=[(dvalid, "valid")],
        early_stopping_rounds=50,
        verbose_eval=False,
        evals_result=xgb_eval,
    )
    xgb_best = booster.best_iteration + 1
    xgb_valid = booster.predict(dvalid, iteration_range=(0, xgb_best))
    xgb_m = metrics(valid["total_points"], xgb_valid)
    print(f"xgboost  : best_iteration={xgb_best} MAE={xgb_m['mae']:.4f} RMSE={xgb_m['rmse']:.4f}")

    # --- LightGBM: early stopping on holdout ---
    lgb_train = lgb.Dataset(train[X], label=train["total_points"])
    lgb_valid_ds = lgb.Dataset(valid[X], label=valid["total_points"], reference=lgb_train)
    lgb_booster = lgb.train(
        {k: v for k, v in LGB_PARAMS.items() if k != "n_estimators"},
        lgb_train,
        num_boost_round=LGB_PARAMS["n_estimators"],
        valid_sets=[lgb_valid_ds],
        callbacks=[lgb.early_stopping(50, verbose=False)],
    )
    lgb_best = lgb_booster.best_iteration
    lgb_valid = lgb_booster.predict(valid[X], num_iteration=lgb_best)
    lgb_m = metrics(valid["total_points"], lgb_valid)
    print(f"lightgbm : best_iteration={lgb_best} MAE={lgb_m['mae']:.4f} RMSE={lgb_m['rmse']:.4f}")

    blend_valid = (xgb_valid + lgb_valid) / 2
    blend_m = metrics(valid["total_points"], blend_valid)
    print(f"blend    : MAE={blend_m['mae']:.4f} RMSE={blend_m['rmse']:.4f}")

    # Baseline: always predict each player's recent average is unavailable at
    # train time, so compare against the global mean and FDR-free median.
    baseline = np.full(len(valid), train["total_points"].mean())
    base_m = metrics(valid["total_points"], baseline)
    print(f"baseline (global mean {train['total_points'].mean():.2f}): MAE={base_m['mae']:.4f}")

    # --- Retrain on everything for deployment ---
    dall = xgb.DMatrix(df[X], label=df["total_points"])
    xgb_final = xgb.train(
        {k: v for k, v in XGB_PARAMS.items() if k != "n_estimators"},
        dall,
        num_boost_round=xgb_best,
        verbose_eval=False,
    )
    lgb_all = lgb.Dataset(df[X], label=df["total_points"])
    lgb_final = lgb.train(
        {k: v for k, v in LGB_PARAMS.items() if k != "n_estimators"},
        lgb_all,
        num_boost_round=lgb_best,
    )

    MODELS.mkdir(parents=True, exist_ok=True)
    xgb_final.save_model(MODELS / "xgb_model.json")
    lgb_final.save_model(MODELS / "lgb_model.txt")

    meta = {
        "trained_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "n_rows": int(len(df)),
        "seasons": sorted(df["season"].unique().tolist(), key=season_sort_key),
        "holdout": {
            "season": latest_season,
            "from_round": int(cutoff_round),
            "n_rows": int(len(valid)),
        },
        "xgb": {**xgb_m, "n_estimators": int(xgb_best)},
        "lgb": {**lgb_m, "n_estimators": int(lgb_best)},
        "blend": blend_m,
        "baseline_mean": base_m,
        "features": features,
    }
    (MODELS / "meta.json").write_text(json.dumps(meta, indent=2))
    print(f"saved models + meta to {MODELS}")


if __name__ == "__main__":
    main()
