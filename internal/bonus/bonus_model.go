// Offline fixture-level bonus experiment; no production inference wiring.
package bonus

import (
	"math/rand"
	"slices"
	"time"

	"better-fpl/internal/historical"
)

type player struct{ id, position int }
type outcome struct{ minutes, bps, bonus int }
type lineupShape struct{ long, short int }

type history struct {
	recent [3]int // counts in the five latest fixtures, including DNPs
	bands  [3][]outcome
}

type form struct {
	players   map[int]*history
	positions [5][3][]outcome
	shapes    []lineupShape
}

func band(minutes int) int {
	if minutes >= 60 {
		return 2
	}
	if minutes > 0 {
		return 1
	}
	return 0
}

// Input fixtures are sorted newest first. Results exactly at cutoff are not known.
func prior(fixtures []fixture, round int, cutoff time.Time, keepPlayers bool) *form {
	f := &form{players: make(map[int]*history)}
	for _, game := range fixtures {
		if game.round >= round || !game.kickoff.Add(3*time.Hour).Before(cutoff) {
			continue
		}
		var shapes [2]lineupShape
		for _, r := range game.rows {
			b := band(r.Minutes)
			o := outcome{r.Minutes, r.BPS, r.Bonus}
			f.positions[r.Position][b] = append(f.positions[r.Position][b], o)
			if r.Position != 1 {
				s := &shapes[side(r)]
				if b == 2 {
					s.long++
				} else if b == 1 {
					s.short++
				}
			}
			if keepPlayers {
				h := f.players[r.Element]
				if h == nil {
					h = new(history)
					f.players[r.Element] = h
				}
				if h.recent[0]+h.recent[1]+h.recent[2] < 5 {
					h.recent[b]++
				}
				if len(h.bands[b]) < 12 {
					h.bands[b] = append(h.bands[b], o)
				}
			}
		}
		f.shapes = append(f.shapes, shapes[:]...)
	}
	return f
}

func minuteProbs(h *history, pop [3][]outcome) (p [3]float64) {
	n := len(pop[0]) + len(pop[1]) + len(pop[2])
	k := h.recent[0] + h.recent[1] + h.recent[2]
	for b := range p {
		p[b] = (float64(h.recent[b]) + 2*float64(len(pop[b])+1)/float64(n+3)) / float64(k+2)
	}
	return p
}

// Same xp_bonus calculation as the offline component backtest: same-season
// position shrinkage only, including on cold starts.
func componentBonus(h *history, pop [3][]outcome, p [3]float64) (xp float64) {
	for b, league := range pop {
		var total, personal int
		for _, o := range league {
			total += o.bonus
		}
		for _, o := range h.bands[b] {
			personal += o.bonus
		}
		mu := 0.
		if len(league) != 0 {
			mu = float64(total) / float64(len(league))
		}
		xp += p[b] * (float64(personal) + 5*mu) / float64(len(h.bands[b])+5)
	}
	return xp
}

type profile struct {
	player
	baseline float64
	longOdds float64
	cameo    float64
	local    [3][]outcome
	pop      [3][]outcome
}

func makeProfile(p player, f, older *form) profile {
	h := f.players[p.id]
	if h == nil {
		h = new(history)
	}
	pop := f.positions[p.position]
	base := componentBonus(h, pop, minuteProbs(h, pop))
	previous := older.positions[p.position]
	mp := pop
	if len(mp[0])+len(mp[1])+len(mp[2]) == 0 {
		mp = previous
	}
	probs := minuteProbs(h, mp)
	for b := 1; b <= 2; b++ {
		if len(pop[b]) == 0 {
			pop[b] = previous[b]
		}
	}
	return profile{p, base, probs[2] / (probs[0] + probs[1]), probs[1] / probs[0], h.bands, pop}
}

func drawOutcome(rng *rand.Rand, p profile, b int) outcome {
	local, pop := p.local[b], p.pop[b]
	if n := rng.Intn(len(local) + 5); n < len(local) {
		return local[n]
	}
	if len(pop) > 0 {
		return pop[rng.Intn(len(pop))]
	}
	// Used only if neither season has any position/band observations.
	if b == 1 {
		return outcome{5 + rng.Intn(50), -4 + rng.Intn(20), 0}
	}
	return outcome{60 + rng.Intn(31), -5 + rng.Intn(55), 0}
}

func side(r historical.Row) int {
	if r.WasHome {
		return 0
	}
	return 1
}

type roster struct{ keepers, outfield []int }

// Select players without replacement using relative odds, first for the long
// band, then for a cameo among the remaining outfielders.
func selectBand(rng *rand.Rand, pool []int, n, b int, profiles []profile, bands []int) {
	for j := 0; j < n && j < len(pool); j++ {
		odds := func(i int) float64 {
			if b == 2 {
				return profiles[i].longOdds
			}
			return profiles[i].cameo
		}
		total := 0.
		for _, i := range pool {
			if bands[i] == 0 {
				total += odds(i)
			}
		}
		if total == 0 {
			return
		}
		u := rng.Float64() * total
		chosen := -1
		for _, i := range pool {
			if bands[i] == 0 {
				chosen = i
				u -= odds(i)
				if u < 0 {
					break
				}
			}
		}
		bands[chosen] = b
	}
}

// The top three order statistics retain duplicates. This implements
// competition ranks (e.g. 3,3,1 or 3,2,2), including negative BPS scores.
func awardBonus(minutes, bps, points []int) {
	var top [3]int
	n := 0
	for i, score := range bps {
		if minutes[i] <= 0 {
			continue
		}
		for j := 0; j < min(n+1, len(top)); j++ {
			if j >= n || score > top[j] {
				copy(top[j+1:], top[j:])
				top[j] = score
				break
			}
		}
		n = min(n+1, len(top))
	}
	clear(points)
	for i, score := range bps {
		if minutes[i] <= 0 {
			continue
		}
		for j, s := range top[:n] {
			if score == s {
				points[i] = 3 - j
				break
			}
		}
	}
}

type forecast struct {
	p                  [4]float64
	play, minutes, bps float64 // bps is conditional on appearing
}

func (f forecast) expected() float64 { return f.p[1] + 2*f.p[2] + 3*f.p[3] }

func simulate(rng *rand.Rand, profiles []profile, teams [2]roster, shapes []lineupShape, draws int) []forecast {
	if len(shapes) == 0 {
		shapes = []lineupShape{{10, 4}}
	}
	out := make([]forecast, len(profiles))
	bands := make([]int, len(out))
	minutes := slices.Clone(bands)
	bps := slices.Clone(bands)
	points := slices.Clone(bands)
	for range draws {
		clear(bands)
		for _, t := range teams {
			shape := shapes[rng.Intn(len(shapes))]
			selectBand(rng, t.keepers, 1, 2, profiles, bands)
			selectBand(rng, t.outfield, shape.long, 2, profiles, bands)
			selectBand(rng, t.outfield, shape.short, 1, profiles, bands)
		}
		for i, b := range bands {
			minutes[i], bps[i] = 0, 0
			if b > 0 {
				o := drawOutcome(rng, profiles[i], b)
				minutes[i], bps[i] = o.minutes, o.bps
				out[i].play++
				out[i].minutes += float64(o.minutes)
				out[i].bps += float64(o.bps)
			}
		}
		awardBonus(minutes, bps, points)
		for i, p := range points {
			out[i].p[p]++
		}
	}
	for i := range out {
		f := &out[i]
		if f.play > 0 {
			f.bps /= f.play
		}
		f.play /= float64(draws)
		f.minutes /= float64(draws)
		for j := range f.p {
			f.p[j] /= float64(draws)
		}
	}
	return out
}
