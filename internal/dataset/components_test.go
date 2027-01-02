package dataset

import (
	"math"
	"testing"
	"time"

	"better-fpl/internal/fpl"
)

func TestComponentEstimateMinutesAndGameweekAggregation(t *testing.T) {
	dc := 10
	row := fpl.MatchRow{Minutes: 90, GoalsScored: 1, Assists: 1, CleanSheets: 1, DefensiveContribution: &dc, YellowCards: 1, Bonus: 3}
	points := pointsLedger(row, 2)
	if points[attack] != 9 || points[cleanSheet] != 4 || points[contribution] != 2 || points[deductions] != -1 {
		t.Fatal(points)
	}
	el := fpl.Element{ID: 1, Team: 2, ElementType: 2}
	h := &componentHistory{}
	h.recent[2] = 1
	h.bands[2].add(points)
	model := componentModel{players: map[int]*componentHistory{1: h}, cutoff: time.Now()}
	model.positions[2] = *h
	fixture := PredictFixture{Fixture: &FixtureInfo{IsHome: true, OpponentID: 3}}
	one := model.estimate(el, []PredictFixture{fixture})
	double := model.estimate(el, []PredictFixture{fixture, fixture})
	blank := model.estimate(el, []PredictFixture{{Fixture: &FixtureInfo{IsBlank: true}}})
	if math.Abs(one.Appearance-1.5) > 1e-9 || math.Abs(one.Attack-6.4) > 1e-9 || math.Abs(one.Deductions+2./3) > 1e-9 || math.Abs(double.Total-2*one.Total) > 1e-9 || *blank != (ComponentEstimate{}) {
		t.Fatalf("single %+v double %+v blank %+v", one, double, blank)
	}
}
