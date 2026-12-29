package model

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// LightGBM is an inference-only view of a LightGBM booster saved with
// Booster.save_model("model.txt") for a regression objective.
type LightGBM struct {
	NumFeature    int
	AverageOutput bool
	Trees         []lgbTree
}

// LightGBM decision_type bit flags (see include/LightGBM/tree.h).
const (
	lgbCategoricalMask = 1
	lgbDefaultLeftMask = 2
)

type lgbTree struct {
	NumLeaves     int
	SplitFeature  []int
	Threshold     []float64
	DecisionType  []int
	LeftChild     []int
	RightChild    []int
	LeafValue     []float64
}

// LoadLightGBM parses a LightGBM text model file.
func LoadLightGBM(path string) (*LightGBM, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	m := &LightGBM{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 1024*1024), 64*1024*1024)

	var cur *lgbTree
	var inTree bool
	flush := func() error {
		if cur == nil {
			return nil
		}
		if err := validateTree(cur); err != nil {
			return err
		}
		m.Trees = append(m.Trees, *cur)
		cur = nil
		return nil
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		switch {
		case line == "end of trees":
			if err := flush(); err != nil {
				return nil, err
			}
			inTree = false
		case strings.HasPrefix(line, "Tree="):
			if err := flush(); err != nil {
				return nil, err
			}
			cur = &lgbTree{}
			inTree = true
		case line == "average_output":
			m.AverageOutput = true
		case strings.HasPrefix(line, "max_feature_idx=") && !inTree:
			v, err := strconv.Atoi(strings.TrimPrefix(line, "max_feature_idx="))
			if err != nil {
				return nil, err
			}
			m.NumFeature = v + 1
		case inTree && cur != nil:
			key, val, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			if err := setTreeField(cur, key, val); err != nil {
				return nil, fmt.Errorf("%s: tree %d: %w", path, len(m.Trees), err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(m.Trees) == 0 {
		return nil, fmt.Errorf("lightgbm model %s has no trees", path)
	}
	return m, nil
}

func setTreeField(t *lgbTree, key, val string) error {
	switch key {
	case "num_leaves":
		v, err := strconv.Atoi(val)
		t.NumLeaves = v
		return err
	case "num_cat":
		v, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		if v != 0 {
			return fmt.Errorf("categorical splits (num_cat=%d) are not supported", v)
		}
	case "split_feature":
		ints, err := parseInts(val)
		t.SplitFeature = ints
		return err
	case "threshold":
		floats, err := parseFloats(val)
		t.Threshold = floats
		return err
	case "decision_type":
		ints, err := parseInts(val)
		t.DecisionType = ints
		return err
	case "left_child":
		ints, err := parseInts(val)
		t.LeftChild = ints
		return err
	case "right_child":
		ints, err := parseInts(val)
		t.RightChild = ints
		return err
	case "leaf_value":
		floats, err := parseFloats(val)
		t.LeafValue = floats
		return err
	}
	return nil // ignore split_gain, internal_value, weights, counts, shrinkage, etc.
}

func validateTree(t *lgbTree) error {
	n := len(t.SplitFeature)
	if n == 0 && t.NumLeaves == 1 {
		// Degenerate single-leaf tree: represent as one leaf value.
		if len(t.LeafValue) != 1 {
			return fmt.Errorf("single-leaf tree without leaf_value")
		}
		return nil
	}
	if len(t.Threshold) != n || len(t.LeftChild) != n || len(t.RightChild) != n || len(t.DecisionType) != n {
		return fmt.Errorf("inconsistent node arrays (split_feature=%d)", n)
	}
	for _, dt := range t.DecisionType {
		if dt&lgbCategoricalMask != 0 {
			return fmt.Errorf("categorical split encountered")
		}
	}
	return nil
}

// Predict returns the regression output for one feature vector.
func (m *LightGBM) Predict(x []float64) float64 {
	sum := 0.0
	for i := range m.Trees {
		sum += m.Trees[i].value(x)
	}
	if m.AverageOutput {
		return sum / float64(len(m.Trees))
	}
	return sum
}

func (t *lgbTree) value(x []float64) float64 {
	if len(t.SplitFeature) == 0 {
		return t.LeafValue[0]
	}
	node := 0
	for node >= 0 {
		v := x[t.SplitFeature[node]]
		var goLeft bool
		if math.IsNaN(v) {
			goLeft = t.DecisionType[node]&lgbDefaultLeftMask != 0
		} else {
			// LightGBM's text model stores full-precision thresholds and the
			// native predictor compares doubles directly.
			goLeft = v <= t.Threshold[node]
		}
		if goLeft {
			node = t.LeftChild[node]
		} else {
			node = t.RightChild[node]
		}
	}
	return t.LeafValue[-node-1]
}

func parseInts(s string) ([]int, error) {
	fields := strings.Fields(s)
	out := make([]int, len(fields))
	for i, f := range fields {
		v, err := strconv.Atoi(f)
		if err != nil {
			return nil, fmt.Errorf("parsing %q: %w", f, err)
		}
		out[i] = v
	}
	return out, nil
}

func parseFloats(s string) ([]float64, error) {
	fields := strings.Fields(s)
	out := make([]float64, len(fields))
	for i, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return nil, fmt.Errorf("parsing %q: %w", f, err)
		}
		out[i] = v
	}
	return out, nil
}
