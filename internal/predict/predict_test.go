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
