package model

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// XGBoost is an inference-only view of an XGBoost model saved with
// Booster.save_model("model.json") for a reg:squarederror objective.
type XGBoost struct {
	BaseScore  float64
	NumFeature int
	Trees      []xgbTree
}

type xgbTree struct {
	SplitIndices    []int     `json:"split_indices"`
	SplitConditions []float64 `json:"split_conditions"`
	DefaultLeft     []int     `json:"default_left"`
	LeftChildren    []int     `json:"left_children"`
	RightChildren   []int     `json:"right_children"`
}

// xgbFile mirrors the parts of XGBoost's JSON model format we need.
type xgbFile struct {
	Learner struct {
		LearnerModelParam struct {
			BaseScore  string `json:"base_score"`
			NumFeature string `json:"num_feature"`
		} `json:"learner_model_param"`
		GradientBooster struct {
			Model struct {
				Trees []xgbTree `json:"trees"`
			} `json:"model"`
		} `json:"gradient_booster"`
		Objective struct {
			Name string `json:"name"`
		} `json:"objective"`
	} `json:"learner"`
}

// LoadXGBoost parses an XGBoost JSON model file.
func LoadXGBoost(path string) (*XGBoost, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f xgbFile
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if name := f.Learner.Objective.Name; name != "reg:squarederror" {
		return nil, fmt.Errorf("unsupported xgboost objective %q (want reg:squarederror)", name)
	}
	baseScore, err := parseXGBFloat(f.Learner.LearnerModelParam.BaseScore)
	if err != nil {
		return nil, fmt.Errorf("parsing base_score: %w", err)
	}
	numFeatureF, err := parseXGBFloat(f.Learner.LearnerModelParam.NumFeature)
	if err != nil {
		return nil, fmt.Errorf("parsing num_feature: %w", err)
	}
	numFeature := int(numFeatureF)
	m := &XGBoost{BaseScore: baseScore, NumFeature: numFeature, Trees: f.Learner.GradientBooster.Model.Trees}
	if len(m.Trees) == 0 {
		return nil, fmt.Errorf("xgboost model has no trees")
	}
	return m, nil
}

// Predict returns the regression output for one feature vector.
func (m *XGBoost) Predict(x []float64) float64 {
	sum := m.BaseScore
	for i := range m.Trees {
		sum += m.Trees[i].value(x)
	}
	return sum
}

// parseXGBFloat parses XGBoost JSON scalars, which are strings and may be
// wrapped in array brackets (e.g. "[1.3738854E0]" in XGBoost 3.x).
func parseXGBFloat(s string) (float64, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	return strconv.ParseFloat(s, 64)
}

func (t *xgbTree) value(x []float64) float64 {
	node := 0
	for t.LeftChildren[node] != -1 {
		left := t.LeftChildren[node]
		right := t.RightChildren[node]
		v := x[t.SplitIndices[node]]
		var goLeft bool
		if math.IsNaN(v) {
			goLeft = t.DefaultLeft[node] == 1
		} else {
			// XGBoost compares in float32 precision (features are cast when
			// the DMatrix is built, thresholds are stored as float32).
			goLeft = float32(v) < float32(t.SplitConditions[node])
		}
		if goLeft {
			node = left
		} else {
			node = right
		}
	}
	return t.SplitConditions[node]
}
