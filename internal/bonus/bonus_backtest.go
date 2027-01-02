package bonus

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"time"

	"better-fpl/internal/historical"
)

type fixture struct {
	id, round int
	kickoff   time.Time
	rows      []historical.Row
}

func groupFixtures(rows []historical.Row) ([]fixture, error) {
	byID := make(map[int]*fixture)
	for _, r := range rows {
		if r.Fixture < 1 || r.Round < 1 || r.Element < 1 || r.KickoffTime.IsZero() || r.Position < 1 || r.Position > 4 ||
			r.Minutes < 0 || r.Bonus < 0 || r.Bonus > 3 {
			return nil, fmt.Errorf("invalid archived row: fixture %d, element %d", r.Fixture, r.Element)
		}
		f := byID[r.Fixture]
		if f == nil {
			f = &fixture{id: r.Fixture, round: r.Round, kickoff: r.KickoffTime}
			byID[r.Fixture] = f
		}
		if f.round != r.Round || !f.kickoff.Equal(r.KickoffTime) {
			return nil, fmt.Errorf("inconsistent kickoff or round in fixture %d", f.id)
		}
		f.rows = append(f.rows, r)
	}
	out := make([]fixture, 0, len(byID))
	for _, f := range byID {
		var teams, opponents [2]int
		slices.SortFunc(f.rows, func(a, b historical.Row) int { return cmp.Compare(a.Element, b.Element) })
		for i, r := range f.rows {
			s := side(r)
			if i > 0 && r.Element == f.rows[i-1].Element || teams[s] != 0 && teams[s] != r.Team ||
				opponents[s] != 0 && opponents[s] != r.OpponentTeam || r.Team < 1 || r.OpponentTeam < 1 {
				return nil, fmt.Errorf("inconsistent fixture %d roster", f.id)
			}
			teams[s], opponents[s] = r.Team, r.OpponentTeam
		}
		if teams[0] == teams[1] || teams[0] != opponents[1] || teams[1] != opponents[0] {
			return nil, fmt.Errorf("fixture %d lacks two consistent teams", f.id)
		}
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b fixture) int {
		if byTime := b.kickoff.Compare(a.kickoff); byTime != 0 {
			return byTime
		}
		return cmp.Compare(b.id, a.id)
	})
	return out, nil
}

func gameweekCutoff(target []fixture, supplied time.Time) (time.Time, error) {
	first := target[0].kickoff
	for _, f := range target[1:] {
		if f.kickoff.Before(first) {
			first = f.kickoff
		}
	}
	if supplied.IsZero() {
		return first.Add(-24 * time.Hour), nil
	}
	if !supplied.Before(first) {
		return time.Time{}, fmt.Errorf("deadline must precede first kickoff")
	}
	return supplied, nil
}

func predictFixture(season string, g fixture, current, older *form, seed int64, draws int) ([]forecast, []profile) {
	// Label fields on target rows are deliberately not passed into the model.
	profiles := make([]profile, 0, len(g.rows))
	var teams [2]roster
	for i, r := range g.rows {
		profiles = append(profiles, makeProfile(player{r.Element, r.Position}, current, older))
		t := &teams[side(r)]
		if r.Position == 1 {
			t.keepers = append(t.keepers, i)
		} else {
			t.outfield = append(t.outfield, i)
		}
	}
	shapes := current.shapes
	if len(shapes) == 0 {
		shapes = older.shapes
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%d/%s/%d/%d", seed, season, g.round, g.id)
	return simulate(rand.New(rand.NewSource(int64(h.Sum64()))), profiles, teams, shapes, draws), profiles
}

type errors struct {
	N    int     `json:"n"`
	MAE  float64 `json:"mae"`
	RMSE float64 `json:"rmse"`
	Bias float64 `json:"bias"`
}

func (e *errors) add(delta float64) {
	e.N++
	e.MAE += math.Abs(delta)
	e.RMSE += delta * delta
	e.Bias += delta
}

func (e *errors) finish() {
	if n := float64(e.N); n > 0 {
		e.MAE /= n
		e.RMSE = math.Sqrt(e.RMSE / n)
		e.Bias /= n
	}
}

type metrics struct {
	Gameweeks            int     `json:"gameweeks"`
	ProxyDeadlines       int     `json:"proxy_deadlines"`
	Fixtures             int     `json:"fixtures"`
	BPSAwardMismatchRows int     `json:"bps_award_mismatch_rows"`
	Simulation           errors  `json:"simulation"`
	Component            errors  `json:"component"`
	SimulationPlayed     errors  `json:"simulation_played"`
	ComponentPlayed      errors  `json:"component_played"`
	Minutes              errors  `json:"simulation_minutes"`
	AnyBonusBrier        float64 `json:"simulation_any_bonus_brier"`
	ParticipationBrier   float64 `json:"simulation_participation_brier"`
	SimulationMeanBonus  float64 `json:"simulation_mean_bonus_per_fixture"`
	ComponentMeanBonus   float64 `json:"component_mean_bonus_per_fixture"`
	ObservedMeanBonus    float64 `json:"observed_mean_bonus_per_fixture"`
}

func (m *metrics) add(fs []forecast, ps []profile, g fixture) {
	m.Fixtures++
	minutes, bps, points := make([]int, len(fs)), make([]int, len(fs)), make([]int, len(fs))
	for i, r := range g.rows {
		minutes[i], bps[i] = r.Minutes, r.BPS
	}
	awardBonus(minutes, bps, points)
	for i, r := range g.rows {
		f, base, actual := fs[i], ps[i].baseline, float64(r.Bonus)
		xp := f.expected()
		m.Simulation.add(xp - actual)
		m.Component.add(base - actual)
		m.Minutes.add(f.minutes - float64(r.Minutes))
		played, won := 0., 0.
		if r.Minutes > 0 {
			played = 1
			m.SimulationPlayed.add(xp - actual)
			m.ComponentPlayed.add(base - actual)
		}
		if r.Bonus > 0 {
			won = 1
		}
		m.AnyBonusBrier += square(1 - f.p[0] - won)
		m.ParticipationBrier += square(f.play - played)
		m.SimulationMeanBonus += xp
		m.ComponentMeanBonus += base
		m.ObservedMeanBonus += actual
		if points[i] != r.Bonus {
			m.BPSAwardMismatchRows++
		}
	}
}

func square(x float64) float64 { return x * x }

func (m *metrics) finish() {
	for _, e := range []*errors{&m.Simulation, &m.Component, &m.Minutes, &m.SimulationPlayed, &m.ComponentPlayed} {
		e.finish()
	}
	m.AnyBonusBrier /= float64(m.Simulation.N)
	m.ParticipationBrier /= float64(m.Simulation.N)
	m.SimulationMeanBonus /= float64(m.Fixtures)
	m.ComponentMeanBonus /= float64(m.Fixtures)
	m.ObservedMeanBonus /= float64(m.Fixtures)
}

type deadlineMap map[string]map[int]time.Time

type report struct {
	Seed    int64               `json:"seed"`
	Draws   int                 `json:"draws_per_fixture"`
	Overall metrics             `json:"overall"`
	Seasons map[string]*metrics `json:"seasons"`
}

func run(seasons []historical.SeasonData, wanted []string, deadlines deadlineMap, seed int64, draws int, csvOut *csv.Writer) (report, error) {
	res := report{Seed: seed, Draws: draws, Seasons: make(map[string]*metrics)}
	if draws < 1 {
		return res, fmt.Errorf("draws must be positive")
	}
	if csvOut != nil {
		if err := csvOut.Write(strings.Split("season,round,fixture,cutoff,kickoff,element,team,position,p_play,expected_minutes,mean_bps_if_play,p_bonus_0,p_bonus_1,p_bonus_2,p_bonus_3,sim_bonus,component_bonus,actual_minutes,actual_bps,actual_bonus", ",")); err != nil {
			return res, err
		}
	}
	var previous []fixture
	for _, season := range seasons { // historical.Load supplies ascending seasons.
		games, err := groupFixtures(season.Rows)
		if err != nil {
			return res, fmt.Errorf("%s: %w", season.Season, err)
		}
		if slices.Contains(wanted, season.Season) {
			if len(games) == 0 {
				return res, fmt.Errorf("empty cache for %s", season.Season)
			}
			m := new(metrics)
			res.Seasons[season.Season] = m
			rounds := make(map[int][]fixture)
			for _, g := range games {
				rounds[g.round] = append(rounds[g.round], g)
			}
			var keys []int
			for gw := range rounds {
				keys = append(keys, gw)
			}
			slices.Sort(keys)
			for _, gw := range keys {
				target := rounds[gw]
				supplied := deadlines[season.Season][gw]
				cutoff, err := gameweekCutoff(target, supplied)
				if err != nil {
					return res, fmt.Errorf("%s GW%d: %w", season.Season, gw, err)
				}
				current := prior(games, gw, cutoff, true)
				older := prior(previous, math.MaxInt, cutoff, false)
				for _, agg := range []*metrics{m, &res.Overall} {
					agg.Gameweeks++
					if supplied.IsZero() {
						agg.ProxyDeadlines++
					}
				}
				// Both legs of a double use the same frozen history.
				for _, g := range target {
					fs, ps := predictFixture(season.Season, g, current, older, seed, draws)
					m.add(fs, ps, g)
					res.Overall.add(fs, ps, g)
					if csvOut != nil {
						if err := writeForecasts(csvOut, season.Season, cutoff, g, fs, ps); err != nil {
							return res, err
						}
					}
				}
			}
			m.finish()
		}
		previous = games
	}
	for _, s := range wanted {
		if res.Seasons[s] == nil {
			return res, fmt.Errorf("missing offline cache for %s (data/historical/%s.json under the chosen data root)", s, s)
		}
	}
	res.Overall.finish()
	if csvOut != nil {
		csvOut.Flush()
		return res, csvOut.Error()
	}
	return res, nil
}

func writeForecasts(w *csv.Writer, season string, cutoff time.Time, g fixture, fs []forecast, ps []profile) error {
	intStr := strconv.Itoa
	flt := func(x float64) string { return strconv.FormatFloat(x, 'f', 6, 64) }
	for i, r := range g.rows {
		f := fs[i]
		bps := ""
		if f.play > 0 {
			bps = flt(f.bps)
		}
		if err := w.Write([]string{season, intStr(g.round), intStr(g.id), cutoff.UTC().Format(time.RFC3339),
			g.kickoff.UTC().Format(time.RFC3339), intStr(r.Element), intStr(r.Team), intStr(r.Position),
			flt(f.play), flt(f.minutes), bps, flt(f.p[0]), flt(f.p[1]), flt(f.p[2]), flt(f.p[3]),
			flt(f.expected()), flt(ps[i].baseline), intStr(r.Minutes), intStr(r.BPS), intStr(r.Bonus)}); err != nil {
			return err
		}
	}
	return nil
}

// Backtest runs the bonus experiment on existing historical caches.
func Backtest(cache []historical.SeasonData, seasons []string, cutoffs map[string]map[int]time.Time, seed int64, draws int, forecasts io.Writer) ([]byte, error) {
	var writer *csv.Writer
	if forecasts != nil {
		writer = csv.NewWriter(forecasts)
	}
	res, err := run(cache, seasons, cutoffs, seed, draws, writer)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(res, "", "  ")
}
