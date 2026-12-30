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


def native_predictions(booster, lgb_booster, features, row):
    x = np.array(
        [[np.nan if v is None else v for v in row["features"]]], dtype=np.float64
    )
    py_x = float(booster.predict(xgb.DMatrix(x, feature_names=features))[0])
    py_l = float(lgb_booster.predict(pd.DataFrame(x, columns=features))[0])
    return py_x, py_l


def is_blank(row):
    fixture = row.get("fixture")
    return fixture is None or fixture.get("is_blank", False)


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
    blanks = 0

    def check(row, go):
        nonlocal worst_x, worst_l, checked, blanks
        if is_blank(row):
            blanks += 1
            if any(go[key] != 0 for key in ["xgb_points", "lgb_points", "predicted_points", "expected_points"]):
                raise AssertionError(f"blank fixture has non-zero Go prediction: {go}")
            return
        py_x, py_l = native_predictions(booster, lgb_booster, features, row)
        dx = abs(py_x - go["xgb_points"])
        dl = abs(py_l - go["lgb_points"])
        worst_x, worst_l = max(worst_x, dx), max(worst_l, dl)
        checked += 1

    for row in predict["players"]:
        pid = row["player"]["id"]
        go = go_by_id[pid]
        check(row, go)

        go_weeks = {w["id"]: w for w in go.get("additional_weeks", [])}
        for week in row.get("additional_weeks", []):
            check(week, go_weeks[week["id"]])

        predicted_sum = go["predicted_points"] + sum(
            w["predicted_points"] for w in go.get("additional_weeks", [])
        )
        expected_sum = go["expected_points"] + sum(
            w["expected_points"] for w in go.get("additional_weeks", [])
        )
        if abs(predicted_sum - go["three_week_predicted"]) > TOL:
            sys.exit(f"FAIL: three-week predicted sum mismatch for player {pid}")
        if abs(expected_sum - go["three_week_expected"]) > TOL:
            sys.exit(f"FAIL: three-week expected sum mismatch for player {pid}")

    print(f"checked {checked} player-weeks ({blanks} blank)")
    print(f"max |xgboost  diff| = {worst_x:.2e}")
    print(f"max |lightgbm diff| = {worst_l:.2e}")
    if worst_x > TOL or worst_l > TOL:
        sys.exit("FAIL: Go inference does not match Python native libraries")
    print("PASS: Go inference and three-week sums match native libraries")


if __name__ == "__main__":
    main()
