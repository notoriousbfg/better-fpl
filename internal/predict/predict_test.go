package predict

import (
	"testing"

	"better-fpl/internal/dataset"
	"better-fpl/internal/model"
)

func TestAvailability(t *testing.T) {
	fifty, zero := 50, 0
	tests := []struct {
		name   string
		status string
		chance *int
		want   float64
	}{
		{name: "available without probability", status: "a", chance: nil, want: 1},
		{name: "empty status without probability", status: "", chance: nil, want: 1},
		{name: "doubtful without probability", status: "d", chance: nil, want: 0},
		{name: "injured without probability", status: "i", chance: nil, want: 0},
		{name: "published probability", status: "d", chance: &fifty, want: 0.5},
		{name: "zero probability", status: "a", chance: &zero, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := availability(test.status, test.chance); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestFixtureScoring(t *testing.T) {
	prediction := model.Prediction{XGB: 4, LGB: 6, Blend: 5}
	blank := &dataset.FixtureInfo{IsBlank: true}

	if got := predictionForFixture(blank, prediction); got != (model.Prediction{}) {
		t.Errorf("blank prediction = %+v, want zero", got)
	}
	if got := expectedPoints(prediction, blank, 1); got != 0 {
		t.Errorf("blank expected points = %v, want 0", got)
	}
	if got := expectedPoints(prediction, nil, 1); got != 0 {
		t.Errorf("nil fixture expected points = %v, want 0", got)
	}

	fixture := &dataset.FixtureInfo{}
	if got := predictionForFixture(fixture, prediction); got != prediction {
		t.Errorf("fixture prediction = %+v, want %+v", got, prediction)
	}
	if got := expectedPoints(prediction, fixture, 0.5); got != 2.5 {
		t.Errorf("expected points = %v, want 2.5", got)
	}
	if got := expectedPoints(model.Prediction{Blend: -2}, fixture, 1); got != 0 {
		t.Errorf("negative expected points = %v, want 0", got)
	}
}

func TestAverageOverWeeks(t *testing.T) {
	tests := []struct {
		name  string
		total float64
		weeks int
		want  float64
	}{
		{name: "three weeks", total: 15, weeks: 3, want: 5},
		{name: "shortened horizon", total: 10, weeks: 2, want: 5},
		{name: "blank week stays in denominator", total: 10, weeks: 3, want: 10.0 / 3.0},
		{name: "no weeks", total: 10, weeks: 0, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := averageOverWeeks(test.total, test.weeks); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestFixtureInputsIncludesAdditionalFixtures(t *testing.T) {
	primary := &dataset.FixtureInfo{OpponentID: 1}
	additional := []dataset.PredictFixture{{Fixture: &dataset.FixtureInfo{OpponentID: 2}}}
	got := fixtureInputs(primary, dataset.Features{1, 2}, additional)
	if len(got) != 2 || got[0].Fixture != primary || got[1].Fixture != additional[0].Fixture {
		t.Fatalf("fixture inputs = %+v, want primary followed by additional fixture", got)
	}
}

func TestTotalFixturePredictions(t *testing.T) {
	fixtures := []FixturePrediction{
		{Prediction: model.Prediction{XGB: 4, LGB: 6, Blend: 5}, ExpectedPoints: 2.5},
		{Prediction: model.Prediction{XGB: 2, LGB: 4, Blend: 3}, ExpectedPoints: 1.5},
	}
	prediction, expected := totalFixturePredictions(fixtures)
	if prediction != (model.Prediction{XGB: 6, LGB: 10, Blend: 8}) {
		t.Errorf("prediction = %+v, want both fixtures summed", prediction)
	}
	if expected != 4 {
		t.Errorf("expected = %v, want 4", expected)
	}
	if average := averageOverWeeks(prediction.Blend+4, 2); average != 6 {
		t.Errorf("weekly average = %v, want 6 using weeks rather than fixtures", average)
	}
}

func TestScoreFixturesDoubleGameweek(t *testing.T) {
	inputs := []dataset.PredictFixture{
		{Fixture: &dataset.FixtureInfo{}, Features: dataset.Features{2}},
		{Fixture: &dataset.FixtureInfo{}, Features: dataset.Features{4}},
	}
	scored := scoreFixtures(inputs, 0.5, func(features []float64) model.Prediction {
		value := features[0]
		return model.Prediction{XGB: value, LGB: value * 2, Blend: value * 1.5}
	})
	if len(scored) != 2 {
		t.Fatalf("scored %d fixtures, want 2", len(scored))
	}
	prediction, expected := totalFixturePredictions(scored)
	if prediction != (model.Prediction{XGB: 6, LGB: 12, Blend: 9}) || expected != 4.5 {
		t.Fatalf("double gameweek total = %+v, expected %.1f", prediction, expected)
	}
}
