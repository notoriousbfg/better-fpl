package dataset

import (
	"math"
	"testing"
	"time"

	"better-fpl/internal/fpl"
	"better-fpl/internal/historical"
)

func TestBuildHistoricalTrainRowsUsesOnlyPriorMatches(t *testing.T) {
	aug16 := time.Date(2025, 8, 16, 14, 0, 0, 0, time.UTC)
	aug23 := time.Date(2025, 8, 23, 15, 0, 0, 0, time.UTC)
	season := historical.SeasonData{
		Season: "2025-26",
		Rows: []historical.Row{
			historicalTestRow(10, 101, 2, 1, 2, false, aug23, 80, 8, 0, 3, 1.0),
			historicalTestRow(20, 101, 2, 2, 1, true, aug23, 90, 0, 0, 3, 0.1),
			historicalTestRow(10, 100, 1, 1, 2, true, aug16, 90, 6, 2, 1, 0.5),
			historicalTestRow(20, 100, 1, 2, 1, false, aug16, 90, 2, 2, 1, 0.2),
		},
	}

	rows := buildHistoricalTrainRows(season)
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4", len(rows))
	}
	for _, name := range FeatureNames {
		if name == "fdr" {
			t.Fatal("official FDR must not be a model feature")
		}
	}
	var first, second TrainRow
	for _, row := range rows {
		if row.Element != 10 {
			continue
		}
		switch row.Round {
		case 1:
			first = row
		case 2:
			second = row
		}
	}
	if first.Round != 1 || second.Round != 2 {
		t.Fatalf("missing player rows: first=%+v second=%+v", first, second)
	}
	for _, name := range []string{"minutes_last1", "opp_xg_for_last5", "rev_goal_diff"} {
		if !math.IsNaN(first.Features[featureIndex(t, name)]) {
			t.Errorf("first match %s = %v, want NaN", name, first.Features[featureIndex(t, name)])
		}
	}
	assertFeature(t, second, "minutes_last1", 90)
	assertFeature(t, second, "points_last3_avg", 6)
	assertFeature(t, second, "xg_last5", 0.5)
	assertFeature(t, second, "season_apps", 1)
	assertFeature(t, second, "opp_xg_for_last5", 0.2)
	assertFeature(t, second, "opp_xg_against_last5", 0.5)
	assertFeature(t, second, "rev_goal_diff", 1)
	assertFeature(t, second, "rev_xg_diff", 0.3)
	if second.Target != 8 {
		t.Errorf("second target = %v, want 8", second.Target)
	}
}

func historicalTestRow(element, fixture, round, team, opponent int, wasHome bool, kickoff time.Time, minutes, points, homeScore, awayScore int, xg float64) historical.Row {
	return historical.Row{
		MatchRow: fpl.MatchRow{
			Season:        "2025-26",
			Element:       element,
			Fixture:       fixture,
			OpponentTeam:  opponent,
			WasHome:       wasHome,
			Round:         round,
			Minutes:       minutes,
			ExpectedGoals: fpl.FlexFloat(xg),
			TotalPoints:   points,
		},
		Team:        team,
		Position:    3,
		KickoffTime: kickoff,
		TeamHScore:  homeScore,
		TeamAScore:  awayScore,
	}
}

func featureIndex(t *testing.T, name string) int {
	t.Helper()
	for i, candidate := range FeatureNames {
		if candidate == name {
			return i
		}
	}
	t.Fatalf("unknown feature %q", name)
	return -1
}

func assertFeature(t *testing.T, row TrainRow, name string, want float64) {
	t.Helper()
	got := row.Features[featureIndex(t, name)]
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("round %d %s = %v, want %v", row.Round, name, got, want)
	}
}

func TestPredictionFixturesIncludesDoubleGameweek(t *testing.T) {
	event := 19
	early := time.Date(2027, 1, 2, 15, 0, 0, 0, time.UTC)
	late := early.Add(2 * time.Hour)
	fixtures := []fpl.Fixture{
		{ID: 2, Event: &event, TeamH: 2, TeamA: 1, TeamADifficulty: 4, KickoffTime: &late},
		{ID: 1, Event: &event, TeamH: 1, TeamA: 3, TeamHDifficulty: 2, KickoffTime: &early},
		{ID: 3, Event: &event, TeamH: 2, TeamA: 3, KickoffTime: &early},
	}
	teams := map[int]fpl.Team{
		1: {ShortName: "AAA"},
		2: {ShortName: "BBB"},
		3: {ShortName: "CCC"},
	}

	got := predictionFixtures(1, event, 3, fixtures, teams, nil, nil)
	if len(got) != 2 {
		t.Fatalf("got %d fixtures, want 2", len(got))
	}
	if got[0].Fixture.OpponentID != 3 || !got[0].Fixture.IsHome {
		t.Errorf("first fixture = %+v, want home vs team 3", got[0].Fixture)
	}
	if got[1].Fixture.OpponentID != 2 || got[1].Fixture.IsHome {
		t.Errorf("second fixture = %+v, want away vs team 2", got[1].Fixture)
	}
	for _, fixture := range got {
		if !fixture.Fixture.IsDoubled {
			t.Errorf("fixture %+v is not marked doubled", fixture.Fixture)
		}
	}
	if got[0].Features[featureIndex(t, "is_home")] != 1 || got[1].Features[featureIndex(t, "is_home")] != 0 {
		t.Errorf("home features do not match their fixtures")
	}

	blank := predictionFixtures(1, 20, 3, fixtures, nil, nil, nil)
	if len(blank) != 1 || !blank[0].Fixture.IsBlank {
		t.Fatalf("blank gameweek got %+v, want one blank fixture", blank)
	}
}

func TestRecentTeamMatchesUsesFiveBeforeKickoff(t *testing.T) {
	start := time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)
	timeline := make([]teamMatch, 8)
	for i := range timeline {
		timeline[i] = teamMatch{kickoff: start.AddDate(0, 0, i*7), xgf: float64(i + 1), xaf: 1, xga: float64(i)}
	}
	before := start.AddDate(0, 0, 6*7)
	matches := recentTeamMatches(timeline, before)
	if len(matches) != 5 || matches[0].xgf != 2 || matches[4].xgf != 6 {
		t.Fatalf("recent matches = %+v, want xG 2 through 6", matches)
	}
	attack, attackCount := teamAttackRate(timeline, before)
	if attackCount != 5 || attack != 5 {
		t.Errorf("attack = %v over %d, want 5 over 5", attack, attackCount)
	}
	defence, defenceCount := teamDefenceRate(timeline, before)
	if defenceCount != 5 || defence != 3 {
		t.Errorf("defence = %v over %d, want 3 over 5", defence, defenceCount)
	}
	// A match at the same kickoff time is not yet completed for this fixture.
	atKickoff := recentTeamMatches(timeline, timeline[5].kickoff)
	if len(atKickoff) != 5 || atKickoff[4].xgf != 5 {
		t.Errorf("matches at kickoff = %+v, want strictly earlier matches", atKickoff)
	}
	if rate, count := teamAttackRate(nil, before); count != 0 || !math.IsNaN(rate) {
		t.Errorf("empty history = %v, %d; want NaN, 0", rate, count)
	}
}

func TestPredictionTeamFormsHasBothDirectionsAndDoubleFixtures(t *testing.T) {
	gw, otherGW := 20, 21
	kickoff := time.Date(2026, 1, 31, 15, 0, 0, 0, time.UTC)
	later := kickoff.Add(2 * time.Hour)
	fixtures := []fpl.Fixture{
		{Event: &gw, TeamH: 1, TeamA: 2, KickoffTime: &kickoff},
		{Event: &gw, TeamH: 1, TeamA: 3, KickoffTime: &later},
		{Event: &otherGW, TeamH: 2, TeamA: 3, KickoffTime: &later},
		{Event: &gw, TeamH: 2, TeamA: 3},
	}
	bs := &fpl.Bootstrap{Teams: []fpl.Team{{ID: 1, ShortName: "AAA"}, {ID: 2, ShortName: "BBB"}, {ID: 3, ShortName: "CCC"}}}
	timelines := map[int][]teamMatch{
		1: {{kickoff: kickoff.Add(-7 * 24 * time.Hour), xgf: 2, xaf: 1, xga: 0.5}},
		2: {{kickoff: kickoff.Add(-7 * 24 * time.Hour), xgf: 1, xaf: 0.5, xga: 1.5}},
		3: {{kickoff: kickoff.Add(-7 * 24 * time.Hour), xgf: 0.5, xaf: 0.5, xga: 2}},
	}
	forms := predictionTeamForms(bs, fixtures, gw, timelines)
	if len(forms) != 4 {
		t.Fatalf("got %d forms, want two directions for each of two fixtures: %+v", len(forms), forms)
	}
	first := forms[0]
	if first.Team != "AAA" || first.Opponent != "BBB" || !first.IsHome || first.AttackXGXAPerMatch == nil || *first.AttackXGXAPerMatch != 3 || first.DefenceXGAgainstPerMatch == nil || *first.DefenceXGAgainstPerMatch != 1.5 {
		t.Errorf("first direction = %+v", first)
	}
	if forms[1].Team != "BBB" || forms[1].Opponent != "AAA" || forms[1].IsHome || forms[1].AttackXGXAPerMatch == nil || *forms[1].AttackXGXAPerMatch != 1.5 || forms[1].DefenceXGAgainstPerMatch == nil || *forms[1].DefenceXGAgainstPerMatch != 0.5 {
		t.Errorf("reverse direction = %+v", forms[1])
	}
}
