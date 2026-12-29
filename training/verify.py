#!/usr/bin/env python3
"""Verify that the pure-Go tree inference matches Python XGBoost/LightGBM.

Reads data/predict.json (feature rows) and data/predictions.json (Go output),
recomputes predictions with the native libraries, and fails on any mismatch.
"""

import json
import sys
from pathlib import Path

import numpy as np
import pandas as pd
import xgboost as xgb
import lightgbm as lgb

ROOT = Path(__file__).resolve().parent.parent
DATA = ROOT / "data"
MODELS = ROOT / "models"

TOL = 1e-4


def main():
    features = json.loads((DATA / "features.json").read_text())["features"]
    predict = json.loads((DATA / "predict.json").read_text())
    go_out = json.loads((DATA / "predictions.json").read_text())

    booster = xgb.Booster()
    booster.load_model(MODELS / "xgb_model.json")
    lgb_booster = lgb.Booster(model_file=str(MODELS / "lgb_model.txt"))

    go_by_id = {p["id"]: p for p in go_out["players"]}
    worst_x, worst_l = 0.0, 0.0
    checked = 0

    for row in predict["players"]:
        pid = row["player"]["id"]
        x = np.array(
            [[np.nan if v is None else v for v in row["features"]]], dtype=np.float64
        )
        py_x = float(booster.predict(xgb.DMatrix(x, feature_names=features))[0])
        py_l = float(lgb_booster.predict(pd.DataFrame(x, columns=features))[0])
        go = go_by_id[pid]
        dx, dl = abs(py_x - go["xgb_points"]), abs(py_l - go["lgb_points"])
        worst_x, worst_l = max(worst_x, dx), max(worst_l, dl)
        checked += 1

    print(f"checked {checked} players")
    print(f"max |xgboost  diff| = {worst_x:.2e}")
    print(f"max |lightgbm diff| = {worst_l:.2e}")
    if worst_x > TOL or worst_l > TOL:
        sys.exit("FAIL: Go inference does not match Python native libraries")
    print("PASS: Go inference matches native XGBoost/LightGBM")


if __name__ == "__main__":
    main()
