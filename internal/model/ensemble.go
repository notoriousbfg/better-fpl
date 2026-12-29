// Package model implements pure-Go inference for gradient-boosted regression
// trees exported by XGBoost (JSON format) and LightGBM (text format).
//
// Only numeric-split regression models are supported (no categorical
// features, no custom objectives) — which is what the training pipeline
// produces. Missing values (NaN) follow each tree's learned default
// direction, matching the native libraries.
package model

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Ensemble predicts with both models and exposes them individually.
type Ensemble struct {
	XGB *XGBoost
	LGB *LightGBM
}

// Meta describes training quality; written by training/train.py.
type Meta struct {
	TrainedAt string             `json:"trained_at"`
	NRows     int                `json:"n_rows"`
	Seasons   []string           `json:"seasons"`
	XGB       map[string]float64 `json:"xgb"`
	LGB       map[string]float64 `json:"lgb"`
	Blend     map[string]float64 `json:"blend"`
}

// LoadEnsemble reads models/xgb_model.json and models/lgb_model.txt.
func LoadEnsemble(modelsDir string) (*Ensemble, *Meta, error) {
	xgb, err := LoadXGBoost(filepath.Join(modelsDir, "xgb_model.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("loading xgboost model: %w", err)
	}
	lgb, err := LoadLightGBM(filepath.Join(modelsDir, "lgb_model.txt"))
	if err != nil {
		return nil, nil, fmt.Errorf("loading lightgbm model: %w", err)
	}
	var meta Meta
	if body, err := os.ReadFile(filepath.Join(modelsDir, "meta.json")); err == nil {
		if err := json.Unmarshal(body, &meta); err != nil {
			return nil, nil, fmt.Errorf("parsing model meta: %w", err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "warning: no models/meta.json (%v)\n", err)
	}
	return &Ensemble{XGB: xgb, LGB: lgb}, &meta, nil
}

// Prediction holds per-model outputs for one row.
type Prediction struct {
	XGB   float64 `json:"xgb_points"`
	LGB   float64 `json:"lgb_points"`
	Blend float64 `json:"predicted_points"`
}

// Predict runs both models over a feature vector.
func (e *Ensemble) Predict(features []float64) Prediction {
	x := e.XGB.Predict(features)
	l := e.LGB.Predict(features)
	return Prediction{XGB: x, LGB: l, Blend: (x + l) / 2}
}

// LoadFeatures reads the canonical feature order persisted by the dataset step.
func LoadFeatures(dataDir string) ([]string, error) {
	body, err := os.ReadFile(filepath.Join(dataDir, "features.json"))
	if err != nil {
		return nil, err
	}
	var f struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, err
	}
	return f.Features, nil
}

// LoadFeatures reads the canonical feature order persisted by the dataset step.
