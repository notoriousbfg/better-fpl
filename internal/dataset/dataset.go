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

	"better-fpl/internal/fpl"
)

// MinSeason is the earliest season included in training data. The FPL API
// only exposes expected_goals / expected_assists from 2023/24 onwards.
const MinSeason = "2023/24"

// CurrentSeasonLabel is used for rows from the live season (the API's
// element-summary "history" block has no season field).
//
// Note: "history_past" holds per-SEASON aggregate rows (season_name, totals),
// not per-match rows, so match-level training data comes from the current
// season only. The dataset grows by ~600 rows per gameweek.
const CurrentSeasonLabel = "current"

var nan = math.NaN()

// FeatureNames is the canonical, ordered feature vector. Training (Python)
// and inference (Go) must agree on this order; it is persisted to
// features.json by Build and read back by the predict step.
var FeatureNames = []string{
	"position",
	"is_home",
	"fdr",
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
	Opponent     string  `json:"opponent"`
	OpponentID   int     `json:"opponent_id"`
	IsHome       bool    `json:"is_home"`
	FDR          float64 `json:"fdr"` // 0 when the team has no fixture (blank GW)
	Kickoff      string  `json:"kickoff"`
	IsDoubled    bool    `json:"is_doubled"`
	IsBlank      bool    `json:"is_blank"`
}

// PredictPlayer is one player's prediction input row.
type PredictPlayer struct {
	Player   PlayerInfo   `json:"player"`
	Fixture  *FixtureInfo `json:"fixture"`
	Features Features     `json:"features"`
}

// Gameweek is the target gameweek for predictions.
type Gameweek struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Deadline string `json:"deadline"`
}

// PredictInput is written to data/predict.json and consumed by the predict step.
type PredictInput struct {
	Gameweek Gameweek      `json:"gameweek"`
	Players  []PredictPlayer `json:"players"`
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

	gw := targetGameweek(bs.Events)
	if gw == nil {
		return nil, fmt.Errorf("could not determine target gameweek from events")
	}

	var rows []TrainRow
	predict := &PredictInput{
		Gameweek: Gameweek{
			ID:       gw.ID,
			Name:     gw.Name,
			Deadline: gw.DeadlineTime.Format("2006-01-02T15:04:05Z"),
		},
	}

	for _, el := range bs.Elements {
		s, ok := summaries[el.ID]
		if !ok {
			continue
		}
		matches := orderedMatches(s)

		// Training rows: one per completed match, features computed strictly
		// from data available before that match.
		for i, m := range matches {
			ctx := matchContext{fdr: nan}
			ctx.isHome = boolToFloat(m.WasHome)
			if f, ok := fixtureByID[m.Fixture]; ok {
				if m.WasHome {
					ctx.fdr = float64(f.TeamHDifficulty)
				} else {
					ctx.fdr = float64(f.TeamADifficulty)
				}
			}
			rows = append(rows, TrainRow{
				Season:   m.Season,
				Round:    m.Round,
				Element:  el.ID,
				Features: computeFeatures(el.ElementType, matches[:i], ctx),
				Target:   float64(m.TotalPoints),
			})
		}

		// Prediction row: features from everything played so far this season,
		// plus the target gameweek fixture context.
		fi := nextFixtureInfo(el.Team, gw.ID, fixtures, teamByID)
		ctx := matchContext{isHome: nan, fdr: nan}
		if fi != nil && !fi.IsBlank {
			ctx.isHome = boolToFloat(fi.IsHome)
			ctx.fdr = fi.FDR
		}
		pos := posByID[el.ElementType]
		predict.Players = append(predict.Players, PredictPlayer{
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
				ChanceOfPlaying:   el.ChanceOfPlayingNextRound,
				TotalPointsSeason: el.TotalPoints,
			},
			Fixture:  fi,
			Features: computeFeatures(el.ElementType, seasonMatches(matches), ctx),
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

func targetGameweek(events []fpl.Event) *fpl.Event {
	for i := range events {
		if events[i].IsNext {
			return &events[i]
		}
	}
	for i := range events {
		if events[i].IsCurrent && !events[i].Finished {
			return &events[i]
		}
	}
	for i := range events {
		if !events[i].Finished {
			return &events[i]
		}
	}
	return nil
}

func nextFixtureInfo(teamID, gwID int, fixtures []fpl.Fixture, teamByID map[int]fpl.Team) *FixtureInfo {
	var teamFixtures []fpl.Fixture
	for _, f := range fixtures {
		if f.Event != nil && *f.Event == gwID && (f.TeamH == teamID || f.TeamA == teamID) {
			teamFixtures = append(teamFixtures, f)
		}
	}
	if len(teamFixtures) == 0 {
		return &FixtureInfo{IsBlank: true}
	}
	f := teamFixtures[0]
	fi := &FixtureInfo{IsDoubled: len(teamFixtures) > 1}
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
	}
	return fi
}

type matchContext struct {
	isHome float64
	fdr    float64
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
	set("fdr", ctx.fdr)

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
