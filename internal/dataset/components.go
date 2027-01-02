package dataset

import (
	"math"
	"sort"
	"time"

	"better-fpl/internal/fpl"
)

// ComponentEstimate is the standalone, signed forecast, not an attribution
// of the boosted trees. The six groups sum to Total across all GW fixtures.
type ComponentEstimate struct {
	Appearance float64 `json:"appearance"`
	Attack     float64 `json:"attack"`
	Defence    float64 `json:"defence"`
	Saves      float64 `json:"saves"`
	Bonus      float64 `json:"bonus"`
	Deductions float64 `json:"deductions"`
	Total      float64 `json:"total"`
}

// Current-season ledger, grouped only where projections receive the same
// matchup adjustment in training/component_backtest.py.
const (
	attack = iota
	cleanSheet
	conceded
	contribution
	saves
	bonus
	deductions
	nParts
)

type bandStats struct {
	n      int
	points [nParts]float64
}
type componentHistory struct {
	bands  [3]bandStats
	recent [3]int
}
type componentModel struct {
	players   map[int]*componentHistory
	positions [5]componentHistory
	teams     map[int][]teamMatch
	cutoff    time.Time
}

func minuteBand(minutes int) int {
	if minutes >= 60 {
		return 2
	}
	if minutes > 0 {
		return 1
	}
	return 0
}
func (s *bandStats) add(points [nParts]float64) {
	s.n++
	for i, v := range points {
		s.points[i] += v
	}
}

func pointsLedger(m fpl.MatchRow, pos int) (p [nParts]float64) {
	p[attack] = float64(m.GoalsScored*[5]int{0, 10, 6, 5, 4}[pos] + 3*m.Assists)
	p[cleanSheet] = float64(m.CleanSheets * [5]int{0, 4, 4, 1, 0}[pos])
	if pos <= 2 {
		p[conceded] = -float64(m.GoalsConceded / 2)
	}
	threshold := 12
	if pos == 2 {
		threshold = 10
	}
	if pos != 1 && m.DefensiveContribution != nil && *m.DefensiveContribution >= threshold {
		p[contribution] = 2
	}
	p[saves] = float64(5 * m.PenSaved)
	if pos == 1 {
		p[saves] += float64(m.Saves / 3)
	}
	p[bonus] = float64(m.Bonus)
	p[deductions] = -float64(m.YellowCards + 3*m.RedCards + 2*(m.OwnGoals+m.PenMissed))
	return
}

func newComponentModel(bs *fpl.Bootstrap, fixtures []fpl.Fixture, summaries map[int]*fpl.Summary, gw *fpl.Event) *componentModel {
	var known []fpl.Fixture
	times := map[int]time.Time{}
	for _, f := range fixtures {
		if f.Event != nil && *f.Event < gw.ID && fixtureCompleted(f) && f.KickoffTime != nil && f.KickoffTime.Add(3*time.Hour).Before(gw.DeadlineTime) {
			known = append(known, f)
			times[f.ID] = *f.KickoffTime
		}
	}
	c := &componentModel{players: map[int]*componentHistory{}, teams: buildTeamTimelines(bs, known, summaries), cutoff: gw.DeadlineTime}
	for _, e := range bs.Elements {
		p := e.ElementType
		s := summaries[e.ID]
		if s == nil || p < 1 || p > 4 {
			continue
		}
		var rows []fpl.MatchRow
		for _, m := range s.History {
			if _, ok := times[m.Fixture]; ok {
				rows = append(rows, m)
			}
		}
		sort.SliceStable(rows, func(i, j int) bool { return times[rows[i].Fixture].After(times[rows[j].Fixture]) })
		h := &componentHistory{}
		c.players[e.ID] = h
		for i, m := range rows {
			b := minuteBand(m.Minutes)
			x := pointsLedger(m, p)
			c.positions[p].bands[b].add(x)
			if h.bands[b].n < 12 {
				h.bands[b].add(x)
			}
			if i < 5 {
				h.recent[b]++
			}
		}
	}
	return c
}

func neutralXG(x float64) float64 {
	if math.IsNaN(x) {
		return 1.5
	}
	return x
}
func (c *componentModel) estimate(e fpl.Element, fixtures []PredictFixture) *ComponentEstimate {
	h := c.players[e.ID]
	if h == nil {
		return nil
	}
	pop := c.positions[e.ElementType]
	var n, k int
	for b := range pop.bands {
		n += pop.bands[b].n
		k += h.recent[b]
	}
	var rates [nParts]float64
	var probs [3]float64
	for b, g := range pop.bands {
		prob := (float64(h.recent[b]) + 2*(float64(g.n)+1)/float64(n+3)) / float64(k+2)
		probs[b] = prob
		l := h.bands[b]
		for i := range rates {
			prior := 0.
			if g.n > 0 {
				prior = g.points[i] / float64(g.n)
			}
			rates[i] += prob * (l.points[i] + 5*prior) / float64(l.n+5)
		}
	}
	out := new(ComponentEstimate)
	tf, ta := oppFormBefore(c.teams[e.Team], c.cutoff)
	for _, in := range fixtures {
		f := in.Fixture
		if f == nil || f.IsBlank {
			continue
		}
		of, oa := oppFormBefore(c.teams[f.OpponentID], c.cutoff)
		venue := -0.1
		if f.IsHome {
			venue = 0.1
		}
		forXG := (neutralXG(tf)+neutralXG(oa)+3)/4 + venue
		againstXG := (neutralXG(ta)+neutralXG(of)+3)/4 - venue
		out.Appearance += probs[1] + 2*probs[2]
		out.Attack += rates[attack] * forXG / 1.5
		out.Defence += math.Min([5]float64{0, 4, 4, 1, 0}[e.ElementType]*probs[2], rates[cleanSheet]*math.Exp(1.5-againstXG)) + rates[conceded]*againstXG/1.5 + rates[contribution]
		out.Saves += rates[saves]
		out.Bonus += rates[bonus]
		out.Deductions += rates[deductions]
	}
	out.Total = out.Appearance + out.Attack + out.Defence + out.Saves + out.Bonus + out.Deductions
	return out
}
