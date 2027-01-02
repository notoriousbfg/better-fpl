// Package dataset builds the ML training dataset and next-gameweek prediction
// features from raw scraped FPL data.
//
// Features are deliberately built from raw per-match data (minutes, xG, xA,
// BPS, creativity/influence/threat, ...) rather than the FPL API's own
// aggregated signals (form, ICT index, ep_next).
package dataset

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"better-fpl/internal/fpl"
	"better-fpl/internal/historical"
)

// CurrentSeasonLabel is used for rows from the live season (the API's
// element-summary "history" block has no season field). Imported historical
// match rows carry their own season labels; the API's "history_past" block
// holds per-season aggregates and is not used for match-level training.
const CurrentSeasonLabel = "current"

var nan = math.NaN()

// FeatureNames is the canonical, ordered feature vector. Training (Python)
// and inference (Go) must agree on this order; it is persisted to
// features.json by Build and read back by the predict step.
var FeatureNames = []string{
	"position",
	"is_home",
	"minutes_last1",
	"minutes_last3_avg",
	"minutes_last5_avg",
	"starts_last5",
	"points_last3_avg",
	"points_last5_avg",
	"goals_last5",
	"assists_last5",
	"xg_last5",
	"xa_last5",
	"bps_last3_avg",
	"influence_last3_avg",
	"creativity_last3_avg",
	"threat_last3_avg",
	"clean_sheets_last5",
	"goals_conceded_last5",
	"season_apps",
	"season_minutes",
	"goals_p90",
	"assists_p90",
	"xg_p90",
	"xa_p90",
	"points_p90",
	"bps_p90",
	// Derived fixture difficulty uses point-in-time raw data. Official FDR is
	// display-only because historical snapshots are not safe training inputs.
	// These features cover the opponent's recent form and the reverse fixture.
	"opp_xg_for_last5",
	"opp_xg_against_last5",
	"rev_goal_diff",
	"rev_xg_diff",
}

// Features is a feature vector that round-trips through JSON with NaN
// preserved (encoded as null, since JSON has no NaN literal).
type Features []float64

func (fs Features) MarshalJSON() ([]byte, error) {
	buf := make([]byte, 0, 16*len(fs))
	buf = append(buf, '[')
	for i, v := range fs {
		if i > 0 {
			buf = append(buf, ',')
		}
		if math.IsNaN(v) {
			buf = append(buf, "null"...)
		} else {
			buf = strconv.AppendFloat(buf, v, 'g', -1, 64)
		}
	}
	buf = append(buf, ']')
	return buf, nil
}

func (fs *Features) UnmarshalJSON(b []byte) error {
	var cells []json.RawMessage
	if err := json.Unmarshal(b, &cells); err != nil {
		return err
	}
	out := make(Features, len(cells))
	for i, c := range cells {
		if string(c) == "null" {
			out[i] = math.NaN()
			continue
		}
		v, err := strconv.ParseFloat(string(c), 64)
		if err != nil {
			return fmt.Errorf("feature %d: %w", i, err)
		}
		out[i] = v
	}
	*fs = out
	return nil
}

// TrainRow is one (player, match) observation.
type TrainRow struct {
	Season   string
	Round    int
	Element  int
	Features []float64
	Target   float64
}

// PlayerInfo is display/decision metadata for a prediction row.
type PlayerInfo struct {
	ID                int     `json:"id"`
	Name              string  `json:"name"`
	Team              string  `json:"team"`
	TeamID            int     `json:"team_id"`
	Position          string  `json:"position"`
	PositionID        int     `json:"position_id"`
	Price             float64 `json:"price"`
	Ownership         float64 `json:"ownership"`
	Status            string  `json:"status"`
	News              string  `json:"news"`
	ChanceOfPlaying   *int    `json:"chance_of_playing"`
	TotalPointsSeason int     `json:"total_points_season"`
}

// FixtureInfo describes the fixture a prediction is made for.
type FixtureInfo struct {
	Opponent   string  `json:"opponent"`
	OpponentID int     `json:"opponent_id"`
	IsHome     bool    `json:"is_home"`
	FDR        float64 `json:"fdr"` // 0 when the team has no fixture (blank GW)
	Kickoff    string  `json:"kickoff"`
	IsDoubled  bool    `json:"is_doubled"`
	IsBlank    bool    `json:"is_blank"`

	kickoffTime time.Time
}

// PredictFixture is one fixture and its model features within a gameweek.
type PredictFixture struct {
	Fixture  *FixtureInfo `json:"fixture"`
	Features Features     `json:"features"`
}

// PredictWeek is one future gameweek in a player's prediction horizon.
type PredictWeek struct {
	ID                 int              `json:"id"`
	Name               string           `json:"name"`
	Deadline           string           `json:"deadline"`
	Fixture            *FixtureInfo     `json:"fixture"`
	Features           Features         `json:"features"`
	AdditionalFixtures []PredictFixture `json:"additional_fixtures,omitempty"`
	ChanceOfPlaying    *int             `json:"chance_of_playing"`
}

// PredictPlayer is one player's prediction input row.
type PredictPlayer struct {
	Component          *ComponentEstimate `json:"component_estimate,omitempty"`
	Player             PlayerInfo         `json:"player"`
	Fixture            *FixtureInfo       `json:"fixture"`
	Features           Features           `json:"features"`
	AdditionalFixtures []PredictFixture   `json:"additional_fixtures,omitempty"`
	AdditionalWeeks    []PredictWeek      `json:"additional_weeks,omitempty"`
}

// Gameweek is the target gameweek for predictions.
type Gameweek struct {
	ID                    int    `json:"id"`
	Name                  string `json:"name"`
	Deadline              string `json:"deadline"`
	DataThroughID         int    `json:"data_through_id"`
	DataThroughName       string `json:"data_through_name"`
	ExcludedGameweeks     []int  `json:"excluded_gameweeks,omitempty"`
	AvailabilityThroughID int    `json:"availability_through_id"`
	HorizonEndID          int    `json:"horizon_end_id"`
}

// TeamForm contains descriptive team-matchup indicators for the fixture
// explorer. Both rates use the same last five completed team matches.
type TeamForm struct {
	TeamID                   int      `json:"team_id"`
	Team                     string   `json:"team"`
	OpponentID               int      `json:"opponent_id"`
	Opponent                 string   `json:"opponent"`
	IsHome                   bool     `json:"is_home"`
	Kickoff                  string   `json:"kickoff"`
	AttackXGXAPerMatch       *float64 `json:"attack_xg_xa_per_match"`
	DefenceXGAgainstPerMatch *float64 `json:"defence_xg_against_per_match"`
	AttackMatches            int      `json:"attack_matches"`
	DefenceMatches           int      `json:"defence_matches"`
}

// PredictInput is written to data/predict.json and consumed by the predict step.
type PredictInput struct {
	Gameweek Gameweek        `json:"gameweek"`
	Players  []PredictPlayer `json:"players"`
	Fixtures []TeamForm      `json:"fixtures,omitempty"`
}

// Build constructs the training dataset and prediction features.
func Build(bs *fpl.Bootstrap, fixtures []fpl.Fixture, summaries map[int]*fpl.Summary, dataDir string) (*PredictInput, error) {
	fixtureByID := make(map[int]fpl.Fixture, len(fixtures))
	for _, f := range fixtures {
		fixtureByID[f.ID] = f
	}
	teamByID := make(map[int]fpl.Team, len(bs.Teams))
	for _, t := range bs.Teams {
		teamByID[t.ID] = t
	}
	posByID := make(map[int]fpl.ElementType, len(bs.ElementTypes))
	for _, pt := range bs.ElementTypes {
		posByID[pt.ID] = pt
	}

	events := gameweeksWithFixtureCompletion(bs.Events, fixtures)
	gw := targetGameweek(events, time.Now().UTC())
	if gw == nil {
		return nil, fmt.Errorf("no upcoming gameweek with a future deadline")
	}
	currentID := currentGameweekID(events)
	horizon := horizonGameweeks(events, gw.ID, 3)
	timelines := buildTeamTimelines(bs, fixtures, summaries)
	historicalSeasons, err := historical.Load(dataDir)
	if err != nil {
		return nil, fmt.Errorf("loading historical data: %w", err)
	}

	rows := make([]TrainRow, 0)
	for _, season := range historicalSeasons {
		rows = append(rows, buildHistoricalTrainRows(season)...)
	}

	dataThroughID := 0
	dataThroughName := ""
	if last := lastCompletedGameweek(events); last != nil {
		dataThroughID = last.ID
		dataThroughName = last.Name
	}
	availabilityThroughID := 0
	if currentID > 0 {
		availabilityThroughID = currentID + 1
	}

	predict := &PredictInput{
		Gameweek: Gameweek{
			ID:                    gw.ID,
			Name:                  gw.Name,
			Deadline:              gw.DeadlineTime.Format("2006-01-02T15:04:05Z"),
			DataThroughID:         dataThroughID,
			DataThroughName:       dataThroughName,
			ExcludedGameweeks:     excludedGameweeks(events, dataThroughID, gw.ID),
			AvailabilityThroughID: availabilityThroughID,
			HorizonEndID:          horizon[len(horizon)-1].ID,
		},
	}
	predict.Fixtures = predictionTeamForms(bs, fixtures, gw.ID, timelines)

	components := newComponentModel(bs, fixtures, summaries, gw)
	for _, el := range bs.Elements {
		s, ok := summaries[el.ID]
		if !ok {
			continue
		}
		matches := completedMatches(orderedMatches(s), fixtureByID)

		// Training rows: one per completed match, features computed strictly
		// from data available before that match.
		for i, m := range matches {
			ctx := nanContext()
			ctx.isHome = boolToFloat(m.WasHome)
			cutoff := time.Time{}
			if f, ok := fixtureByID[m.Fixture]; ok {
				if f.KickoffTime != nil {
					cutoff = *f.KickoffTime
				}
				ctx.oppXGFor5, ctx.oppXGAgainst5 = oppFormBefore(timelines[m.OpponentTeam], cutoff)
				ctx.revGoalDiff, ctx.revXGDiff = reverseFixtureBefore(timelines[el.Team], m.OpponentTeam, cutoff)
			}
			rows = append(rows, TrainRow{
				Season:   m.Season,
				Round:    m.Round,
				Element:  el.ID,
				Features: computeFeatures(el.ElementType, matches[:i], ctx),
				Target:   float64(m.TotalPoints),
			})
		}

		// Prediction rows use current completed form with every horizon
		// fixture's context; future match outcomes are not simulated.
		formMatches := seasonMatches(matches)
		targetFixtures := predictionFixtures(el.Team, gw.ID, el.ElementType, fixtures, teamByID, timelines, formMatches)
		pos := posByID[el.ElementType]
		additional := make([]PredictWeek, 0, len(horizon)-1)
		for _, week := range horizon[1:] {
			weekFixtures := predictionFixtures(el.Team, week.ID, el.ElementType, fixtures, teamByID, timelines, formMatches)
			additional = append(additional, PredictWeek{
				ID:                 week.ID,
				Name:               week.Name,
				Deadline:           week.DeadlineTime.Format("2006-01-02T15:04:05Z"),
				Fixture:            weekFixtures[0].Fixture,
				Features:           weekFixtures[0].Features,
				AdditionalFixtures: weekFixtures[1:],
				ChanceOfPlaying:    chanceOfPlayingForGameweek(el, currentID, week.ID),
			})
		}
		predict.Players = append(predict.Players, PredictPlayer{
			Component: components.estimate(el, targetFixtures),
			Player: PlayerInfo{
				ID:                el.ID,
				Name:              el.WebName,
				Team:              teamByID[el.Team].ShortName,
				TeamID:            el.Team,
				Position:          pos.ShortName,
				PositionID:        el.ElementType,
				Price:             float64(el.NowCost) / 10.0,
				Ownership:         el.SelectedByPercent.Float64(),
				Status:            el.Status,
				News:              el.News,
				ChanceOfPlaying:   chanceOfPlayingForGameweek(el, currentID, gw.ID),
				TotalPointsSeason: el.TotalPoints,
			},
			Fixture:            targetFixtures[0].Fixture,
			Features:           targetFixtures[0].Features,
			AdditionalFixtures: targetFixtures[1:],
			AdditionalWeeks:    additional,
		})
	}

	if err := writeTrainCSV(filepath.Join(dataDir, "train.csv"), rows); err != nil {
		return nil, err
	}
	if err := writeFeaturesJSON(filepath.Join(dataDir, "features.json")); err != nil {
		return nil, err
	}
	predictBody, err := json.MarshalIndent(predict, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dataDir, "predict.json"), predictBody, 0o644); err != nil {
		return nil, err
	}
	fmt.Printf("dataset: %d training rows, %d prediction rows -> %s\n", len(rows), len(predict.Players), dataDir)
	return predict, nil
}

// orderedMatches returns the player's current-season matches in
// chronological order (see CurrentSeasonLabel note: the API's history_past
// block is season aggregates, not match rows).
func orderedMatches(s *fpl.Summary) []fpl.MatchRow {
	cur := append([]fpl.MatchRow(nil), s.History...)
	sort.SliceStable(cur, func(i, j int) bool { return cur[i].Round < cur[j].Round })
	for i := range cur {
		cur[i].Season = CurrentSeasonLabel
	}
	return cur
}

// seasonMatches returns only the current-season matches (prediction context).
func seasonMatches(matches []fpl.MatchRow) []fpl.MatchRow {
	return matches
}

func horizonGameweeks(events []fpl.Event, targetID, count int) []fpl.Event {
	if count <= 0 {
		return nil
	}
	ordered := append([]fpl.Event(nil), events...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	horizon := make([]fpl.Event, 0, count)
	for _, event := range ordered {
		if event.ID < targetID {
			continue
		}
		horizon = append(horizon, event)
		if len(horizon) == count {
			break
		}
	}
	return horizon
}

// gameweeksWithFixtureCompletion marks an event finished when all its fixtures
// have been played, including fixtures whose results are still provisional.
func gameweeksWithFixtureCompletion(events []fpl.Event, fixtures []fpl.Fixture) []fpl.Event {
	hasFixtures := make(map[int]bool)
	allCompleted := make(map[int]bool)
	for _, fixture := range fixtures {
		if fixture.Event == nil {
			continue
		}
		id := *fixture.Event
		if !hasFixtures[id] {
			hasFixtures[id] = true
			allCompleted[id] = true
		}
		if !fixtureCompleted(fixture) {
			allCompleted[id] = false
		}
	}

	completedEvents := append([]fpl.Event(nil), events...)
	for i := range completedEvents {
		id := completedEvents[i].ID
		if hasFixtures[id] && allCompleted[id] {
			completedEvents[i].Finished = true
		}
	}
	return completedEvents
}

// targetGameweek returns the earliest unfinished event whose deadline is
// still in the future. A past-deadline event is skipped even when its matches
// have not finished, since the site is intended for pre-deadline decisions.
func targetGameweek(events []fpl.Event, now time.Time) *fpl.Event {
	ordered := append([]fpl.Event(nil), events...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	for i := range ordered {
		if !ordered[i].Finished && ordered[i].DeadlineTime.After(now) {
			return &ordered[i]
		}
	}
	return nil
}

// currentGameweekID identifies the API event used for its this/next
// availability probability fields.
func currentGameweekID(events []fpl.Event) int {
	id := 0
	for _, event := range events {
		if event.IsCurrent && event.ID > id {
			id = event.ID
		}
	}
	return id
}

func lastCompletedGameweek(events []fpl.Event) *fpl.Event {
	var latest *fpl.Event
	for i := range events {
		if events[i].Finished && (latest == nil || events[i].ID > latest.ID) {
			latest = &events[i]
		}
	}
	return latest
}

// excludedGameweeks lists unfinished events between the last completed
// gameweek and the prediction target, for display as a data-freshness warning.
func excludedGameweeks(events []fpl.Event, throughID, targetID int) []int {
	var excluded []int
	for _, event := range events {
		if !event.Finished && event.ID > throughID && event.ID < targetID {
			excluded = append(excluded, event.ID)
		}
	}
	sort.Ints(excluded)
	return excluded
}

// fixtureCompleted reports whether a fixture has been played, including
// results the API marks provisional while it finalizes the gameweek.
func fixtureCompleted(fixture fpl.Fixture) bool {
	return fixture.Finished || fixture.FinishedProvisional
}

// completedMatches excludes unplayed and unknown fixtures from both training
// rows and prediction form, preventing unplayed matches becoming zero rows.
func completedMatches(matches []fpl.MatchRow, fixtures map[int]fpl.Fixture) []fpl.MatchRow {
	completed := make([]fpl.MatchRow, 0, len(matches))
	for _, match := range matches {
		fixture, ok := fixtures[match.Fixture]
		if ok && fixtureCompleted(fixture) {
			completed = append(completed, match)
		}
	}
	return completed
}

// chanceOfPlayingForGameweek keeps the API's current/next probability mapping
// explicit. Later targets return nil rather than reusing another round's value.
func chanceOfPlayingForGameweek(element fpl.Element, currentID, targetID int) *int {
	if currentID <= 0 {
		return nil
	}
	switch targetID {
	case currentID:
		return element.ChanceOfPlayingThisRound
	case currentID + 1:
		return element.ChanceOfPlayingNextRound
	default:
		return nil
	}
}

func fixtureInfos(teamID, gwID int, fixtures []fpl.Fixture, teamByID map[int]fpl.Team) []*FixtureInfo {
	var teamFixtures []fpl.Fixture
	for _, f := range fixtures {
		if f.Event != nil && *f.Event == gwID && (f.TeamH == teamID || f.TeamA == teamID) {
			teamFixtures = append(teamFixtures, f)
		}
	}
	if len(teamFixtures) == 0 {
		return []*FixtureInfo{{IsBlank: true}}
	}
	sort.Slice(teamFixtures, func(i, j int) bool {
		a, b := teamFixtures[i], teamFixtures[j]
		if a.KickoffTime == nil || b.KickoffTime == nil {
			if (a.KickoffTime == nil) != (b.KickoffTime == nil) {
				return a.KickoffTime != nil
			}
			return a.ID < b.ID
		}
		if a.KickoffTime.Equal(*b.KickoffTime) {
			return a.ID < b.ID
		}
		return a.KickoffTime.Before(*b.KickoffTime)
	})
	infos := make([]*FixtureInfo, 0, len(teamFixtures))
	for _, f := range teamFixtures {
		infos = append(infos, newFixtureInfo(teamID, f, teamByID, len(teamFixtures) > 1))
	}
	return infos
}

func newFixtureInfo(teamID int, f fpl.Fixture, teamByID map[int]fpl.Team, doubled bool) *FixtureInfo {
	fi := &FixtureInfo{IsDoubled: doubled}
	if f.TeamH == teamID {
		fi.IsHome = true
		fi.OpponentID = f.TeamA
		fi.FDR = float64(f.TeamHDifficulty)
	} else {
		fi.OpponentID = f.TeamH
		fi.FDR = float64(f.TeamADifficulty)
	}
	fi.Opponent = teamByID[fi.OpponentID].ShortName
	if f.KickoffTime != nil {
		fi.Kickoff = f.KickoffTime.Format("2006-01-02T15:04:05Z")
		fi.kickoffTime = *f.KickoffTime
	}
	return fi
}

// predictionTeamForms calculates one row per attacking direction directly
// from completed team matches. Player rolling windows are not averaged: their
// appearance counts can differ, which would distort a team-level rate.
func predictionTeamForms(bs *fpl.Bootstrap, fixtures []fpl.Fixture, gwID int, timelines map[int][]teamMatch) []TeamForm {
	teamByID := make(map[int]fpl.Team, len(bs.Teams))
	for _, team := range bs.Teams {
		teamByID[team.ID] = team
	}
	forms := make([]TeamForm, 0, len(fixtures)*2)
	for _, fixture := range fixtures {
		if fixture.Event == nil || *fixture.Event != gwID || fixture.KickoffTime == nil {
			continue
		}
		for _, side := range []struct {
			team, opponent int
			home           bool
		}{{fixture.TeamH, fixture.TeamA, true}, {fixture.TeamA, fixture.TeamH, false}} {
			attack, attackCount := teamAttackRate(timelines[side.team], *fixture.KickoffTime)
			defence, defenceCount := teamDefenceRate(timelines[side.opponent], *fixture.KickoffTime)
			forms = append(forms, TeamForm{
				TeamID: side.team, Team: teamByID[side.team].ShortName,
				OpponentID: side.opponent, Opponent: teamByID[side.opponent].ShortName,
				IsHome: side.home, Kickoff: fixture.KickoffTime.Format(time.RFC3339),
				AttackXGXAPerMatch: optionalRate(attack), DefenceXGAgainstPerMatch: optionalRate(defence),
				AttackMatches: attackCount, DefenceMatches: defenceCount,
			})
		}
	}
	sort.Slice(forms, func(i, j int) bool {
		a, b := forms[i], forms[j]
		if a.Kickoff != b.Kickoff {
			return a.Kickoff < b.Kickoff
		}
		if a.TeamID != b.TeamID {
			return a.TeamID < b.TeamID
		}
		return a.OpponentID < b.OpponentID
	})
	return forms
}

// recentTeamMatches returns up to five matches strictly before kickoff.
func recentTeamMatches(timeline []teamMatch, before time.Time) []teamMatch {
	end := len(timeline)
	for end > 0 && !timeline[end-1].kickoff.Before(before) {
		end--
	}
	start := end - 5
	if start < 0 {
		start = 0
	}
	return timeline[start:end]
}

func optionalRate(value float64) *float64 {
	if math.IsNaN(value) {
		return nil
	}
	return &value
}

func teamAttackRate(timeline []teamMatch, before time.Time) (float64, int) {
	matches := recentTeamMatches(timeline, before)
	if len(matches) == 0 {
		return nan, 0
	}
	var total float64
	for _, match := range matches {
		total += match.xgf + match.xaf
	}
	return total / float64(len(matches)), len(matches)
}

func teamDefenceRate(timeline []teamMatch, before time.Time) (float64, int) {
	matches := recentTeamMatches(timeline, before)
	if len(matches) == 0 {
		return nan, 0
	}
	var total float64
	for _, match := range matches {
		total += match.xga
	}
	return total / float64(len(matches)), len(matches)
}

func predictionFixtures(teamID, gwID, elementType int, fixtures []fpl.Fixture, teamByID map[int]fpl.Team, timelines map[int][]teamMatch, matches []fpl.MatchRow) []PredictFixture {
	infos := fixtureInfos(teamID, gwID, fixtures, teamByID)
	predictions := make([]PredictFixture, 0, len(infos))
	for _, fixture := range infos {
		ctx := nanContext()
		if fixture != nil && !fixture.IsBlank {
			ctx.isHome = boolToFloat(fixture.IsHome)
			ctx.oppXGFor5, ctx.oppXGAgainst5 = oppFormBefore(timelines[fixture.OpponentID], fixture.kickoffTime)
			ctx.revGoalDiff, ctx.revXGDiff = reverseFixtureBefore(timelines[teamID], fixture.OpponentID, fixture.kickoffTime)
		}
		predictions = append(predictions, PredictFixture{
			Fixture:  fixture,
			Features: computeFeatures(elementType, matches, ctx),
		})
	}
	return predictions
}

type matchContext struct {
	isHome        float64
	oppXGFor5     float64
	oppXGAgainst5 float64
	revGoalDiff   float64
	revXGDiff     float64
}

func nanContext() matchContext {
	return matchContext{
		isHome:    nan,
		oppXGFor5: nan, oppXGAgainst5: nan,
		revGoalDiff: nan, revXGDiff: nan,
	}
}

// teamMatch is one completed match from a team's perspective, used to derive
// fixture-difficulty features from raw results.
type teamMatch struct {
	kickoff  time.Time
	opp      int
	gf, ga   int
	xgf, xga float64
	xaf      float64
}

// buildTeamTimelines assembles a chronological match list per team from
// completed fixtures, with team xG aggregated from the per-player summaries.
func buildTeamTimelines(bs *fpl.Bootstrap, fixtures []fpl.Fixture, summaries map[int]*fpl.Summary) map[int][]teamMatch {
	teamByElement := make(map[int]int, len(bs.Elements))
	for _, el := range bs.Elements {
		teamByElement[el.ID] = el.Team
	}
	xgByFixtureTeam := make(map[int]map[int]float64)
	xaByFixtureTeam := make(map[int]map[int]float64)
	for elID, s := range summaries {
		team, ok := teamByElement[elID]
		if !ok {
			continue
		}
		for _, m := range s.History {
			if xgByFixtureTeam[m.Fixture] == nil {
				xgByFixtureTeam[m.Fixture] = make(map[int]float64, 2)
			}
			xgByFixtureTeam[m.Fixture][team] += m.ExpectedGoals.Float64()
			if xaByFixtureTeam[m.Fixture] == nil {
				xaByFixtureTeam[m.Fixture] = make(map[int]float64, 2)
			}
			xaByFixtureTeam[m.Fixture][team] += m.ExpectedAssists.Float64()
		}
	}

	timelines := make(map[int][]teamMatch, len(bs.Teams))
	for _, f := range fixtures {
		if f.Event == nil || !fixtureCompleted(f) || f.TeamHScore == nil || f.TeamAScore == nil || f.KickoffTime == nil {
			continue
		}
		h, a := *f.TeamHScore, *f.TeamAScore
		xg := xgByFixtureTeam[f.ID]
		xa := xaByFixtureTeam[f.ID]
		timelines[f.TeamH] = append(timelines[f.TeamH], teamMatch{
			kickoff: *f.KickoffTime, opp: f.TeamA,
			gf: h, ga: a, xgf: xg[f.TeamH], xga: xg[f.TeamA], xaf: xa[f.TeamH],
		})
		timelines[f.TeamA] = append(timelines[f.TeamA], teamMatch{
			kickoff: *f.KickoffTime, opp: f.TeamH,
			gf: a, ga: h, xgf: xg[f.TeamA], xga: xg[f.TeamH], xaf: xa[f.TeamA],
		})
	}
	for _, tl := range timelines {
		sort.Slice(tl, func(i, j int) bool { return tl[i].kickoff.Before(tl[j].kickoff) })
	}
	return timelines
}

// buildHistoricalTrainRows computes features independently within each
// imported season. Derived difficulty uses only data available before kickoff.
func buildHistoricalTrainRows(season historical.SeasonData) []TrainRow {
	byPlayer := make(map[int][]historical.Row)
	for _, row := range season.Rows {
		byPlayer[row.Element] = append(byPlayer[row.Element], row)
	}
	playerIDs := make([]int, 0, len(byPlayer))
	for id := range byPlayer {
		playerIDs = append(playerIDs, id)
	}
	sort.Ints(playerIDs)

	timelines := buildHistoricalTeamTimelines(season.Rows)
	rows := make([]TrainRow, 0, len(season.Rows))
	for _, playerID := range playerIDs {
		matches := byPlayer[playerID]
		sort.SliceStable(matches, func(i, j int) bool {
			a, b := matches[i], matches[j]
			if !a.KickoffTime.Equal(b.KickoffTime) {
				return a.KickoffTime.Before(b.KickoffTime)
			}
			if a.Round != b.Round {
				return a.Round < b.Round
			}
			return a.Fixture < b.Fixture
		})

		prior := make([]fpl.MatchRow, 0, len(matches))
		for _, match := range matches {
			ctx := nanContext()
			ctx.isHome = boolToFloat(match.WasHome)
			ctx.oppXGFor5, ctx.oppXGAgainst5 = oppFormBefore(timelines[match.OpponentTeam], match.KickoffTime)
			ctx.revGoalDiff, ctx.revXGDiff = reverseFixtureBefore(timelines[match.Team], match.OpponentTeam, match.KickoffTime)
			rows = append(rows, TrainRow{
				Season:   season.Season,
				Round:    match.Round,
				Element:  playerID,
				Features: computeFeatures(match.Position, prior, ctx),
				Target:   float64(match.TotalPoints),
			})
			raw := match.MatchRow
			raw.Season = season.Season
			prior = append(prior, raw)
		}
	}
	return rows
}

type historicalFixture struct {
	kickoff   time.Time
	home      int
	away      int
	homeScore int
	awayScore int
	xgByTeam  map[int]float64
}

// buildHistoricalTeamTimelines reconstructs team results and xG from player
// rows. IDs are only meaningful within this one season's timeline map.
func buildHistoricalTeamTimelines(rows []historical.Row) map[int][]teamMatch {
	fixtures := make(map[int]*historicalFixture)
	for _, row := range rows {
		if row.KickoffTime.IsZero() {
			continue
		}
		home, away := row.Team, row.OpponentTeam
		if !row.WasHome {
			home, away = row.OpponentTeam, row.Team
		}
		fixture := fixtures[row.Fixture]
		if fixture == nil {
			fixture = &historicalFixture{
				kickoff:   row.KickoffTime,
				home:      home,
				away:      away,
				homeScore: row.TeamHScore,
				awayScore: row.TeamAScore,
				xgByTeam:  make(map[int]float64),
			}
			fixtures[row.Fixture] = fixture
		}
		fixture.xgByTeam[row.Team] += row.ExpectedGoals.Float64()
	}

	timelines := make(map[int][]teamMatch)
	for _, fixture := range fixtures {
		xgFor := func(team int) float64 {
			value, ok := fixture.xgByTeam[team]
			if !ok {
				return nan
			}
			return value
		}
		homeXG, awayXG := xgFor(fixture.home), xgFor(fixture.away)
		timelines[fixture.home] = append(timelines[fixture.home], teamMatch{
			kickoff: fixture.kickoff, opp: fixture.away,
			gf: fixture.homeScore, ga: fixture.awayScore,
			xgf: homeXG, xga: awayXG,
		})
		timelines[fixture.away] = append(timelines[fixture.away], teamMatch{
			kickoff: fixture.kickoff, opp: fixture.home,
			gf: fixture.awayScore, ga: fixture.homeScore,
			xgf: awayXG, xga: homeXG,
		})
	}
	for _, timeline := range timelines {
		sort.Slice(timeline, func(i, j int) bool {
			return timeline[i].kickoff.Before(timeline[j].kickoff)
		})
	}
	return timelines
}

// oppFormBefore returns the opponent's mean xG scored/conceded over their
// last (up to) 5 matches kicked off strictly before `before`.
func oppFormBefore(tl []teamMatch, before time.Time) (float64, float64) {
	var fs, as []float64
	for i := len(tl) - 1; i >= 0 && len(fs) < 5; i-- {
		if tl[i].kickoff.Before(before) {
			fs = append(fs, tl[i].xgf)
			as = append(as, tl[i].xga)
		}
	}
	if len(fs) == 0 {
		return nan, nan
	}
	var sf, sa float64
	for i := range fs {
		sf += fs[i]
		sa += as[i]
	}
	return sf / float64(len(fs)), sa / float64(len(fs))
}

// reverseFixtureBefore finds the earlier meeting between the two teams this
// season (the reverse fixture) and returns its goal and xG difference from
// the team's perspective. NaN until it has been played.
func reverseFixtureBefore(tl []teamMatch, opp int, before time.Time) (float64, float64) {
	for i := len(tl) - 1; i >= 0; i-- {
		if tl[i].kickoff.Before(before) && tl[i].opp == opp {
			return float64(tl[i].gf - tl[i].ga), tl[i].xgf - tl[i].xga
		}
	}
	return nan, nan
}

// computeFeatures builds the feature vector from the matches played before
// the observation point. prior may span the current season only (predictions)
// or include earlier matches within the same season (training).
func computeFeatures(position int, prior []fpl.MatchRow, ctx matchContext) Features {
	f := make(Features, len(FeatureNames))
	idx := make(map[string]int, len(FeatureNames))
	for i, name := range FeatureNames {
		idx[name] = i
		f[i] = nan
	}
	set := func(name string, v float64) { f[idx[name]] = v }

	set("position", float64(position))
	set("is_home", ctx.isHome)
	set("opp_xg_for_last5", ctx.oppXGFor5)
	set("opp_xg_against_last5", ctx.oppXGAgainst5)
	set("rev_goal_diff", ctx.revGoalDiff)
	set("rev_xg_diff", ctx.revXGDiff)

	// Rolling windows over the most recent matches.
	if n := len(prior); n > 0 {
		w := func(k int) []fpl.MatchRow {
			if n < k {
				k = n
			}
			return prior[n-k:]
		}
		last := w(1)[0]
		set("minutes_last1", float64(last.Minutes))

		mean := func(ms []fpl.MatchRow, get func(fpl.MatchRow) float64) float64 {
			var sum float64
			for _, m := range ms {
				sum += get(m)
			}
			return sum / float64(len(ms))
		}
		sum := func(ms []fpl.MatchRow, get func(fpl.MatchRow) float64) float64 {
			var s float64
			for _, m := range ms {
				s += get(m)
			}
			return s
		}
		minutes := func(m fpl.MatchRow) float64 { return float64(m.Minutes) }
		points := func(m fpl.MatchRow) float64 { return float64(m.TotalPoints) }

		m3 := w(3)
		m5 := w(5)
		set("minutes_last3_avg", mean(m3, minutes))
		set("minutes_last5_avg", mean(m5, minutes))
		var starts float64
		for _, m := range m5 {
			if m.Minutes >= 60 {
				starts++
			}
		}
		set("starts_last5", starts/float64(len(m5)))
		set("points_last3_avg", mean(m3, points))
		set("points_last5_avg", mean(m5, points))
		set("goals_last5", sum(m5, func(m fpl.MatchRow) float64 { return float64(m.GoalsScored) }))
		set("assists_last5", sum(m5, func(m fpl.MatchRow) float64 { return float64(m.Assists) }))
		set("xg_last5", sum(m5, func(m fpl.MatchRow) float64 { return m.ExpectedGoals.Float64() }))
		set("xa_last5", sum(m5, func(m fpl.MatchRow) float64 { return m.ExpectedAssists.Float64() }))
		set("bps_last3_avg", mean(m3, func(m fpl.MatchRow) float64 { return float64(m.BPS) }))
		set("influence_last3_avg", mean(m3, func(m fpl.MatchRow) float64 { return m.Influence.Float64() }))
		set("creativity_last3_avg", mean(m3, func(m fpl.MatchRow) float64 { return m.Creativity.Float64() }))
		set("threat_last3_avg", mean(m3, func(m fpl.MatchRow) float64 { return m.Threat.Float64() }))
		set("clean_sheets_last5", sum(m5, func(m fpl.MatchRow) float64 { return float64(m.CleanSheets) }))
		set("goals_conceded_last5", sum(m5, func(m fpl.MatchRow) float64 { return float64(m.GoalsConceded) }))

		// Season-to-date totals and per-90 rates (prior only contains
		// same-season matches at every call site).
		seasonMinutes := sum(prior, minutes)
		set("season_apps", float64(len(prior)))
		set("season_minutes", seasonMinutes)
		if seasonMinutes > 0 {
			p90 := 90.0 / seasonMinutes
			set("goals_p90", sum(prior, func(m fpl.MatchRow) float64 { return float64(m.GoalsScored) })*p90)
			set("assists_p90", sum(prior, func(m fpl.MatchRow) float64 { return float64(m.Assists) })*p90)
			set("xg_p90", sum(prior, func(m fpl.MatchRow) float64 { return m.ExpectedGoals.Float64() })*p90)
			set("xa_p90", sum(prior, func(m fpl.MatchRow) float64 { return m.ExpectedAssists.Float64() })*p90)
			set("points_p90", sum(prior, points)*p90)
			set("bps_p90", sum(prior, func(m fpl.MatchRow) float64 { return float64(m.BPS) })*p90)
		}
	}
	return f
}

func writeTrainCSV(path string, rows []TrainRow) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := append([]string{"season", "round", "element"}, FeatureNames...)
	header = append(header, "total_points")
	if err := w.Write(header); err != nil {
		return err
	}
	rec := make([]string, 0, len(header))
	for _, r := range rows {
		rec = rec[:0]
		rec = append(rec, r.Season, strconv.Itoa(r.Round), strconv.Itoa(r.Element))
		for _, v := range r.Features {
			if math.IsNaN(v) {
				rec = append(rec, "")
			} else {
				rec = append(rec, strconv.FormatFloat(v, 'g', -1, 64))
			}
		}
		rec = append(rec, strconv.FormatFloat(r.Target, 'g', -1, 64))
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func writeFeaturesJSON(path string) error {
	body, err := json.MarshalIndent(map[string]any{"features": FeatureNames}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
