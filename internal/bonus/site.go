package bonus

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"better-fpl/internal/dataset"
	"better-fpl/internal/fpl"
	"better-fpl/internal/historical"
)

// SitePlayer reads the roster and scheduled matchups from the prediction payload,
// rather than guessing a historical roster from the latest bootstrap.
type SitePlayer struct {
	ID         int           `json:"id"`
	TeamID     int           `json:"team_id"`
	PositionID int           `json:"position_id"`
	Fixtures   []SiteFixture `json:"fixtures"`
}

type SiteFixture struct {
	Fixture *dataset.FixtureInfo `json:"fixture"`
}

// SiteForecast is an unconditional distribution for one fixture, not a
// gameweek aggregate. Outcome zero includes simulations without an appearance.
type SiteForecast struct {
	Fixture     *dataset.FixtureInfo `json:"fixture"`
	Probability [4]float64           `json:"probability"`
	Expected    float64              `json:"expected_bonus"`
}

type matchup struct {
	home, away int
	kickoff    int64
}

// ForecastSite augments the site using only existing raw files. No ranking or
// inference inputs are modified. If there is no eligible history, it emits no forecast.
func ForecastSite(dataDir string, round int, deadline, asOf time.Time, players []SitePlayer) (map[int][]SiteForecast, error) {
	if round <= 0 || asOf.IsZero() || !asOf.Before(deadline) || len(players) == 0 {
		return nil, nil
	}
	bs, fixtures, summaries, err := fpl.Load(dataDir)
	if err != nil {
		return nil, err
	}
	for _, e := range bs.Events {
		if e.ID == round && e.DeadlineTime.Equal(deadline) {
			return upcoming(round, deadline, asOf, fixtures, summaries, players), nil
		}
	}
	return nil, nil // The raw cache is for a different schedule or season.
}

func upcoming(round int, deadline, asOf time.Time, fixtures []fpl.Fixture, summaries map[int]*fpl.Summary, players []SitePlayer) map[int][]SiteForecast {
	known := make(map[int]*fixture)
	targets := make(map[matchup]*fixture)
	for _, f := range fixtures {
		if f.Event == nil || f.KickoffTime == nil {
			continue
		}
		g := fixture{id: f.ID, round: *f.Event, kickoff: *f.KickoffTime}
		switch {
		case g.round < round && g.kickoff.Add(3*time.Hour).Before(asOf) && (f.Finished || f.FinishedProvisional):
			known[g.id] = &g
		case g.round == round && g.kickoff.After(deadline):
			targets[matchup{f.TeamH, f.TeamA, g.kickoff.Unix()}] = &g
		}
	}
	labels := make(map[int]map[int]*dataset.FixtureInfo)
	ordered := slices.Clone(players)
	slices.SortFunc(ordered, func(a, b SitePlayer) int { return cmp.Compare(a.ID, b.ID) })
	for _, p := range ordered {
		if p.PositionID < 1 || p.PositionID > 4 {
			continue
		}
		if summary := summaries[p.ID]; summary != nil {
			for _, m := range summary.History {
				if g := known[m.Fixture]; g != nil {
					m.Element = p.ID
					g.rows = append(g.rows, historical.Row{MatchRow: m, Position: p.PositionID})
				}
			}
		}
		for _, entry := range p.Fixtures {
			f := entry.Fixture
			if f == nil || f.IsBlank {
				continue
			}
			kickoff, err := time.Parse(time.RFC3339, f.Kickoff)
			if err != nil {
				continue
			}
			home, away := p.TeamID, f.OpponentID
			if !f.IsHome {
				home, away = away, home
			}
			g := targets[matchup{home, away, kickoff.Unix()}]
			if g == nil {
				continue
			}
			if labels[g.id] == nil {
				labels[g.id] = make(map[int]*dataset.FixtureInfo)
			}
			if labels[g.id][p.ID] == nil {
				labels[g.id][p.ID] = f
				m := fpl.MatchRow{Element: p.ID, WasHome: f.IsHome}
				g.rows = append(g.rows, historical.Row{MatchRow: m, Position: p.PositionID})
			}
		}
	}
	var history, target []fixture
	for _, g := range known {
		if len(g.rows) > 0 {
			history = append(history, *g)
		}
	}
	if len(history) == 0 {
		return nil
	}
	for _, g := range targets {
		var sides [2]bool
		for _, r := range g.rows {
			sides[side(r)] = true
		}
		if sides[0] && sides[1] {
			target = append(target, *g)
		}
	}
	slices.SortFunc(history, func(a, b fixture) int {
		if n := b.kickoff.Compare(a.kickoff); n != 0 {
			return n
		}
		return cmp.Compare(b.id, a.id)
	})
	slices.SortFunc(target, func(a, b fixture) int {
		if n := a.kickoff.Compare(b.kickoff); n != 0 {
			return n
		}
		return cmp.Compare(a.id, b.id)
	})
	current := prior(history, round, asOf, true)
	older := new(form) // The site uses current-season form only.
	start := deadline.UTC().Year()
	if deadline.UTC().Month() < time.July {
		start--
	}
	season := fmt.Sprintf("%d-%02d", start, (start+1)%100)
	out := make(map[int][]SiteForecast)
	for _, g := range target {
		forecasts, _ := predictFixture(season, g, current, older, 7, 512)
		for i, r := range g.rows {
			f := forecasts[i]
			out[r.Element] = append(out[r.Element], SiteForecast{labels[g.id][r.Element], f.p, f.expected()})
		}
	}
	return out
}
