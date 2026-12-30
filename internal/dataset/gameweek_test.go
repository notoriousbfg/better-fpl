package dataset

import (
	"testing"
	"time"

	"better-fpl/internal/fpl"
)

func gameweekTestEvents() []fpl.Event {
	return []fpl.Event{
		{ID: 17, Name: "Gameweek 17", DeadlineTime: time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC), IsCurrent: true, Finished: true},
		{ID: 18, Name: "Gameweek 18", DeadlineTime: time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC), IsNext: true, Finished: false},
		{ID: 19, Name: "Gameweek 19", DeadlineTime: time.Date(2027, 1, 1, 18, 30, 0, 0, time.UTC), Finished: false},
	}
}

func TestTargetGameweekSkipsPastDeadline(t *testing.T) {
	events := gameweekTestEvents()

	gw := targetGameweek(events, time.Date(2026, 12, 29, 18, 40, 0, 0, time.UTC))
	if gw == nil || gw.ID != 19 {
		t.Fatalf("after GW18 deadline got %v, want GW19", gw)
	}

	gw = targetGameweek(events, time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC))
	if gw == nil || gw.ID != 18 {
		t.Fatalf("before GW18 deadline got %v, want GW18", gw)
	}

	gw = targetGameweek(events, time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
	if gw != nil {
		t.Fatalf("after all deadlines got %v, want nil", gw)
	}
}

func TestCompletedMatchesExcludesUnfinishedFixtures(t *testing.T) {
	fixtures := map[int]fpl.Fixture{
		100: {ID: 100, Finished: true},
		101: {ID: 101, Finished: false},
	}
	matches := []fpl.MatchRow{
		{Fixture: 100, Round: 1},
		{Fixture: 101, Round: 2},
		{Fixture: 102, Round: 3},
	}

	completed := completedMatches(matches, fixtures)
	if len(completed) != 1 || completed[0].Round != 1 {
		t.Fatalf("got %v, want only the finished round 1 match", completed)
	}
}

func TestCompletedMatchesIncludesProvisionallyFinishedFixtures(t *testing.T) {
	fixtures := map[int]fpl.Fixture{
		100: {ID: 100, FinishedProvisional: true},
	}
	matches := []fpl.MatchRow{{Fixture: 100, Round: 18}}

	completed := completedMatches(matches, fixtures)
	if len(completed) != 1 || completed[0].Round != 18 {
		t.Fatalf("got %v, want the provisionally finished round 18 match", completed)
	}
}

func TestGameweekCompletionIncludesProvisionalFixtures(t *testing.T) {
	events := gameweekTestEvents()
	gw18 := 18
	gw19 := 19
	fixtures := []fpl.Fixture{
		{ID: 100, Event: &gw18, FinishedProvisional: true},
		{ID: 101, Event: &gw18, Finished: true},
		{ID: 102, Event: &gw19, FinishedProvisional: true},
		{ID: 103, Event: &gw19},
	}

	completedEvents := gameweeksWithFixtureCompletion(events, fixtures)
	last := lastCompletedGameweek(completedEvents)
	if last == nil || last.ID != 18 {
		t.Fatalf("lastCompletedGameweek = %v, want GW18", last)
	}
	excluded := excludedGameweeks(completedEvents, 18, 20)
	if len(excluded) != 1 || excluded[0] != 19 {
		t.Errorf("excludedGameweeks = %v, want [19]", excluded)
	}
	if events[1].Finished {
		t.Error("gameweeksWithFixtureCompletion mutated its input")
	}
}

func TestBuildTeamTimelinesIncludesProvisionallyFinishedFixtures(t *testing.T) {
	gw18 := 18
	kickoff := time.Date(2026, 12, 30, 19, 30, 0, 0, time.UTC)
	homeScore, awayScore := 2, 1
	fixtures := []fpl.Fixture{
		{
			ID: 100, Event: &gw18, TeamH: 1, TeamA: 2,
			TeamHScore: &homeScore, TeamAScore: &awayScore,
			KickoffTime: &kickoff, FinishedProvisional: true,
		},
	}

	timelines := buildTeamTimelines(&fpl.Bootstrap{}, fixtures, nil)
	if len(timelines[1]) != 1 || len(timelines[2]) != 1 {
		t.Fatalf("got home/away timeline lengths %d/%d, want 1/1", len(timelines[1]), len(timelines[2]))
	}
}

func TestChanceOfPlayingForGameweek(t *testing.T) {
	thisRound, nextRound := 25, 75
	element := fpl.Element{
		ChanceOfPlayingThisRound: &thisRound,
		ChanceOfPlayingNextRound: &nextRound,
	}
	tests := []struct {
		name      string
		currentID int
		targetID  int
		want      *int
	}{
		{name: "current", currentID: 17, targetID: 17, want: &thisRound},
		{name: "next", currentID: 17, targetID: 18, want: &nextRound},
		{name: "later target is unknown", currentID: 17, targetID: 19, want: nil},
		{name: "missing current event", currentID: 0, targetID: 18, want: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := chanceOfPlayingForGameweek(element, test.currentID, test.targetID)
			if got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestGameweekMetadataHelpers(t *testing.T) {
	events := gameweekTestEvents()
	if got := currentGameweekID(events); got != 17 {
		t.Errorf("currentGameweekID = %d, want 17", got)
	}
	last := lastCompletedGameweek(events)
	if last == nil || last.ID != 17 {
		t.Errorf("lastCompletedGameweek = %v, want GW17", last)
	}
	excluded := excludedGameweeks(events, 17, 20)
	if len(excluded) != 2 || excluded[0] != 18 || excluded[1] != 19 {
		t.Errorf("excludedGameweeks = %v, want [18 19]", excluded)
	}
}
