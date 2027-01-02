// Package predict runs the trained XGBoost + LightGBM ensemble over the
// next-gameweek feature rows produced by the dataset step.
package predict

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"better-fpl/internal/dataset"
	"better-fpl/internal/model"
)

// NFloat marshals NaN as JSON null (raw features can legitimately be
// missing; Go's encoder rejects NaN in plain float64 fields).
type NFloat float64

func (f NFloat) MarshalJSON() ([]byte, error) {
	if math.IsNaN(float64(f)) {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatFloat(float64(f), 'g', -1, 64)), nil
}

// Player is one prediction output row for the site. Prediction and
// ExpectedPoints aggregate every target-gameweek fixture.
type Player struct {
	Component *dataset.ComponentEstimate `json:"component_estimate,omitempty"`
	dataset.PlayerInfo
	Fixture  *dataset.FixtureInfo `json:"fixture"`
	Fixtures []FixturePrediction  `json:"fixtures"`
	model.Prediction
	ExpectedPoints     float64           `json:"expected_points"`
	PointsPerMillion   float64           `json:"points_per_million"`
	ThreeWeekPredicted float64           `json:"three_week_predicted"`
	ThreeWeekExpected  float64           `json:"three_week_expected"`
	AdditionalWeeks    []WeekPrediction  `json:"additional_weeks,omitempty"`
	Form               Form              `json:"form"`
	FeatureValues      map[string]NFloat `json:"features"`
}

// FixturePrediction is one fixture's contribution to a gameweek total.
type FixturePrediction struct {
	Fixture *dataset.FixtureInfo `json:"fixture"`
	model.Prediction
	ExpectedPoints float64 `json:"expected_points"`
}

// WeekPrediction is one gameweek in the three-week prediction horizon.
type WeekPrediction struct {
	ID       int                  `json:"id"`
	Name     string               `json:"name"`
	Fixture  *dataset.FixtureInfo `json:"fixture"`
	Fixtures []FixturePrediction  `json:"fixtures"`
	model.Prediction
	ExpectedPoints float64 `json:"expected_points"`
}

// Form is a small human-readable slice of the raw recent data behind the
// prediction, for display in the UI.
type Form struct {
	MinutesLast3Avg NFloat `json:"minutes_last3_avg"`
	PointsLast3Avg  NFloat `json:"points_last3_avg"`
	XGLast5         NFloat `json:"xg_last5"`
	XALast5         NFloat `json:"xa_last5"`
	StartsLast5     NFloat `json:"starts_last5"`
	GoalsP90        NFloat `json:"goals_p90"`
	AssistsP90      NFloat `json:"assists_p90"`
	XGP90           NFloat `json:"xg_p90"`
	XAP90           NFloat `json:"xa_p90"`
	BPSP90          NFloat `json:"bps_p90"`
	SeasonApps      NFloat `json:"season_apps"`
}

// Output is the site's data.json payload.
type Output struct {
	GeneratedAt string             `json:"generated_at"`
	Gameweek    dataset.Gameweek   `json:"gameweek"`
	Features    []string           `json:"feature_names"`
	Model       *model.Meta        `json:"model"`
	Players     []Player           `json:"players"`
	Fixtures    []dataset.TeamForm `json:"fixtures"`
}

func availability(status string, chanceOfPlaying *int) float64 {
	if chanceOfPlaying != nil {
		return float64(*chanceOfPlaying) / 100
	}
	if status != "" && status != "a" {
		return 0
	}
	return 1
}

func predictionForFixture(fixture *dataset.FixtureInfo, prediction model.Prediction) model.Prediction {
	if fixture == nil || fixture.IsBlank {
		return model.Prediction{}
	}
	return prediction
}

func expectedPoints(prediction model.Prediction, fixture *dataset.FixtureInfo, chance float64) float64 {
	if fixture == nil || fixture.IsBlank {
		return 0
	}
	expected := prediction.Blend * chance
	if expected < 0 {
		return 0
	}
	return expected
}

func fixtureInputs(primary *dataset.FixtureInfo, features dataset.Features, additional []dataset.PredictFixture) []dataset.PredictFixture {
	inputs := make([]dataset.PredictFixture, 0, 1+len(additional))
	inputs = append(inputs, dataset.PredictFixture{Fixture: primary, Features: features})
	return append(inputs, additional...)
}

func scoreFixtures(inputs []dataset.PredictFixture, chance float64, score func([]float64) model.Prediction) []FixturePrediction {
	scored := make([]FixturePrediction, 0, len(inputs))
	for _, input := range inputs {
		prediction := predictionForFixture(input.Fixture, score([]float64(input.Features)))
		scored = append(scored, FixturePrediction{
			Fixture:        input.Fixture,
			Prediction:     prediction,
			ExpectedPoints: expectedPoints(prediction, input.Fixture, chance),
		})
	}
	return scored
}

func totalFixturePredictions(fixtures []FixturePrediction) (model.Prediction, float64) {
	var total model.Prediction
	expected := 0.0
	for _, fixture := range fixtures {
		total.XGB += fixture.XGB
		total.LGB += fixture.LGB
		total.Blend += fixture.Blend
		expected += fixture.ExpectedPoints
	}
	return total, expected
}

// averageOverWeeks converts a horizon total to a per-gameweek mean.
func averageOverWeeks(total float64, weeks int) float64 {
	if weeks <= 0 {
		return 0
	}
	return total / float64(weeks)
}

// Run loads data/predict.json, scores every player with both models and
// writes data/predictions.json.
func Run(dataDir, modelsDir string) (*Output, error) {
	body, err := os.ReadFile(filepath.Join(dataDir, "predict.json"))
	if err != nil {
		return nil, fmt.Errorf("reading predict.json (run the dataset command first): %w", err)
	}
	var input dataset.PredictInput
	if err := json.Unmarshal(body, &input); err != nil {
		return nil, fmt.Errorf("parsing predict.json: %w", err)
	}

	features, err := model.LoadFeatures(dataDir)
	if err != nil {
		return nil, fmt.Errorf("loading feature order: %w", err)
	}
	if len(features) != len(dataset.FeatureNames) {
		return nil, fmt.Errorf("features.json has %d features, dataset expects %d", len(features), len(dataset.FeatureNames))
	}

	ens, meta, err := model.LoadEnsemble(modelsDir)
	if err != nil {
		return nil, err
	}
	if ens.XGB.NumFeature != len(features) || ens.LGB.NumFeature != len(features) {
		return nil, fmt.Errorf("model feature count mismatch (xgb=%d lgb=%d want %d): retrain the models",
			ens.XGB.NumFeature, ens.LGB.NumFeature, len(features))
	}

	featureIdx := make(map[string]int, len(features))
	for i, name := range features {
		featureIdx[name] = i
	}
	get := func(vals []float64, name string) float64 {
		if i, ok := featureIdx[name]; ok {
			return vals[i]
		}
		return math.NaN()
	}

	fixtures := input.Fixtures
	out := &Output{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Gameweek:    input.Gameweek,
		Features:    features,
		Model:       meta,
		Players:     make([]Player, 0, len(input.Players)),
		Fixtures:    fixtures,
	}

	for _, p := range input.Players {
		targetInputs := fixtureInputs(p.Fixture, p.Features, p.AdditionalFixtures)
		targetFixtures := scoreFixtures(targetInputs, availability(p.Player.Status, p.Player.ChanceOfPlaying), ens.Predict)
		pred, expected := totalFixturePredictions(targetFixtures)
		horizonPredicted := pred.Blend
		horizonExpected := expected
		additional := make([]WeekPrediction, 0, len(p.AdditionalWeeks))
		for _, week := range p.AdditionalWeeks {
			weekInputs := fixtureInputs(week.Fixture, week.Features, week.AdditionalFixtures)
			weekFixtures := scoreFixtures(weekInputs, availability(p.Player.Status, week.ChanceOfPlaying), ens.Predict)
			weekPred, weekExpected := totalFixturePredictions(weekFixtures)
			horizonPredicted += weekPred.Blend
			horizonExpected += weekExpected
			additional = append(additional, WeekPrediction{
				ID:             week.ID,
				Name:           week.Name,
				Fixture:        week.Fixture,
				Fixtures:       weekFixtures,
				Prediction:     weekPred,
				ExpectedPoints: weekExpected,
			})
		}
		weekCount := len(additional) + 1
		ppm := 0.0
		if p.Player.Price > 0 {
			ppm = pred.Blend / p.Player.Price
		}
		out.Players = append(out.Players, Player{
			Component:          p.Component,
			PlayerInfo:         p.Player,
			Fixture:            p.Fixture,
			Fixtures:           targetFixtures,
			Prediction:         pred,
			ExpectedPoints:     expected,
			PointsPerMillion:   ppm,
			ThreeWeekPredicted: averageOverWeeks(horizonPredicted, weekCount),
			ThreeWeekExpected:  averageOverWeeks(horizonExpected, weekCount),
			AdditionalWeeks:    additional,
			Form: Form{
				MinutesLast3Avg: NFloat(get(p.Features, "minutes_last3_avg")),
				PointsLast3Avg:  NFloat(get(p.Features, "points_last3_avg")),
				XGLast5:         NFloat(get(p.Features, "xg_last5")),
				XALast5:         NFloat(get(p.Features, "xa_last5")),
				StartsLast5:     NFloat(get(p.Features, "starts_last5")),
				GoalsP90:        NFloat(get(p.Features, "goals_p90")),
				AssistsP90:      NFloat(get(p.Features, "assists_p90")),
				XGP90:           NFloat(get(p.Features, "xg_p90")),
				XAP90:           NFloat(get(p.Features, "xa_p90")),
				BPSP90:          NFloat(get(p.Features, "bps_p90")),
				SeasonApps:      NFloat(get(p.Features, "season_apps")),
			},
			FeatureValues: namedFeatures(features, p.Features),
		})
	}

	sort.Slice(out.Players, func(i, j int) bool {
		return out.Players[i].ExpectedPoints > out.Players[j].ExpectedPoints
	})

	enc, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dataDir, "predictions.json"), enc, 0o644); err != nil {
		return nil, err
	}
	fmt.Printf("predict: scored %d players for %s (deadline %s)\n",
		len(out.Players), out.Gameweek.Name, out.Gameweek.Deadline)
	return out, nil
}

// namedFeatures maps NaN to null so JSON stays valid.
func namedFeatures(names []string, vals []float64) map[string]NFloat {
	m := make(map[string]NFloat, len(names))
	for i, n := range names {
		if i < len(vals) {
			m[n] = NFloat(vals[i])
		}
	}
	return m
}
