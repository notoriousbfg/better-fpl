package bonus

import (
	"math"
	"reflect"
	"testing"
	"time"

	"better-fpl/internal/dataset"
	"better-fpl/internal/fpl"
)

func TestUpcomingMatchesPredictionScheduleAndFreezesHistory(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2027, time.January, n, 16, 0, 0, 0, time.UTC) }
	match := func(id, round, n int, finished bool) fpl.Fixture {
		kickoff := day(n)
		return fpl.Fixture{ID: id, Event: &round, TeamH: 1, TeamA: 2, KickoffTime: &kickoff, Finished: finished}
	}
	fixtures := []fpl.Fixture{
		match(1, 1, 1, true), match(2, 2, 5, true), match(4, 3, 9, false),
		match(3, 3, 8, false), match(5, 2, 2, false),
	}
	entry := func(opponent, n int, home bool) SiteFixture {
		return SiteFixture{&dataset.FixtureInfo{OpponentID: opponent, Kickoff: day(n).Format(time.RFC3339), IsHome: home}}
	}
	players := []SitePlayer{
		{ID: 1, TeamID: 1, PositionID: 3, Fixtures: []SiteFixture{entry(2, 9, true), entry(2, 8, true)}},
		{ID: 2, TeamID: 2, PositionID: 3, Fixtures: []SiteFixture{entry(1, 8, false), entry(1, 9, false)}},
		{ID: 3, TeamID: 3, PositionID: 2, Fixtures: []SiteFixture{{&dataset.FixtureInfo{IsBlank: true}}}},
		{ID: 4, TeamID: 1, PositionID: 2, Fixtures: []SiteFixture{entry(2, 10, true)}}, // stale kickoff
	}
	history := map[int]*fpl.Summary{
		1: {History: []fpl.MatchRow{{Fixture: 1, WasHome: true, Minutes: 90, BPS: 23, Bonus: 2}}},
		2: {History: []fpl.MatchRow{{Fixture: 1, Minutes: 90, BPS: 30, Bonus: 3}}},
	}
	forecast := upcoming(3, day(6), day(4), fixtures, history, players)
	for _, id := range []int{1, 2} {
		if len(forecast[id]) != 2 || forecast[id][0].Fixture.Kickoff != day(8).Format(time.RFC3339) {
			t.Fatalf("player %d: wanted both fixtures in kickoff order, got %+v", id, forecast[id])
		}
		for _, leg := range forecast[id] {
			var sum, expected float64
			for points, p := range leg.Probability {
				sum += p
				expected += float64(points) * p
			}
			if math.Abs(sum-1) > 1e-9 || expected != leg.Expected {
				t.Fatalf("invalid distribution: %+v", leg)
			}
		}
	}
	if len(forecast) != 2 {
		t.Fatalf("unexpected forecasts for blank gameweek or unmatched fixtures: %+v", forecast)
	}
	for _, fixture := range []int{2, 3, 4, 5} {
		history[1].History = append(history[1].History, fpl.MatchRow{Fixture: fixture, Minutes: 90, BPS: 999, Bonus: 3})
	}
	withLaterData := upcoming(3, day(6), day(4), fixtures, history, players)
	if !reflect.DeepEqual(forecast, withLaterData) {
		t.Fatal("fixture unavailable at forecast time or unfinished contributed to the forecast")
	}
	if got := upcoming(3, day(6), day(4), fixtures, nil, players); len(got) != 0 {
		t.Fatalf("generated a forecast without eligible history: %+v", got)
	}
}
