package bonus

import (
	"bytes"
	"encoding/csv"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"

	"better-fpl/internal/fpl"
	"better-fpl/internal/historical"
)

func TestAwardBonusCompetitionRanks(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		minutes, bps, points []int
	}{
		{"distinct and absent", []int{0, 90, 45, 90, 90}, []int{99, 20, 40, 10, 30}, []int{0, 1, 3, 0, 2}},
		{"first tie", []int{90, 90, 60, 90}, []int{50, 50, 10, 5}, []int{3, 3, 1, 0}},
		{"second tie", []int{90, 90, 60, 10, 90}, []int{50, 10, 10, 10, 2}, []int{3, 2, 2, 2, 0}},
		{"third tie", []int{90, 90, 60, 90, 10}, []int{50, 20, 10, 10, 9}, []int{3, 2, 1, 1, 0}},
		{"three way first", []int{90, 90, 60, 90}, []int{50, 50, 50, 10}, []int{3, 3, 3, 0}},
		{"negative and few", []int{90, 0, 60}, []int{-2, 0, -3}, []int{3, 0, 2}},
		{"no participants", []int{0, 0}, []int{2, 0}, []int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := slices.Clone(tc.bps) // ensures old values are cleared
			awardBonus(tc.minutes, tc.bps, got)
			if !slices.Equal(got, tc.points) {
				t.Fatalf("got %v, want %v", got, tc.points)
			}
		})
	}
}

func TestJointSimDeterministic(t *testing.T) {
	ps := make([]profile, 5)
	for i, score := range []int{5, 4, 50, 11, 50} {
		minutes := 90
		if i == 4 {
			minutes = 14
		}
		ps[i] = profile{longOdds: 1., cameo: 1.}
		ps[i].pop[band(minutes)] = []outcome{{minutes, score, 0}}
	}
	teams := [2]roster{{[]int{0}, []int{2}}, {[]int{1}, []int{3}}}
	get := func() []forecast {
		return simulate(rand.New(rand.NewSource(7)), ps, teams, []lineupShape{{1, 1}}, 64)
	}
	fs := get()
	if !reflect.DeepEqual(fs, get()) {
		t.Fatal("same seed gave different predictions")
	}
	for i, want := range []float64{1, 0, 3, 2, 0} {
		if f := fs[i]; f.expected() != want || f.p[int(want)] != 1 {
			t.Fatalf("player %d: got %+v, want %v", i, f, want)
		}
	}
	if fs[4].play != 0 {
		t.Fatalf("player outside both rosters appeared: %+v", fs[4])
	}
}

func TestComponentBonus(t *testing.T) {
	h := &history{recent: [3]int{1, 0, 4}}
	h.bands[2] = []outcome{{60, 20, 3}}
	pop := [3][]outcome{{{}}, {{12, 10, 1}}, {{80, 32, 2}, {90, 24, 0}}}
	// n=4, k=5: p(short)= (2*2/7)/7, p(long)= (4+2*3/7)/7.
	want := (4./49.)*1 + (34./49.)*(8./6.)
	got := componentBonus(h, pop, minuteProbs(h, pop))
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRunFreezesBothLegsAndAsOfHistory(t *testing.T) {
	utc := func(day, hour int) time.Time { return time.Date(2026, 1, day, hour, 0, 0, 0, time.UTC) }
	add := func(rows []historical.Row, id, gw int, kick time.Time) []historical.Row {
		for i := 1; i <= 4; i++ {
			team := 1 + (i-1)/2
			rows = append(rows, historical.Row{
				MatchRow: fpl.MatchRow{Fixture: id, Round: gw, Element: i, WasHome: team == 1,
					OpponentTeam: 3 - team, Minutes: 90, BPS: 32 - i, Bonus: 4 - i},
				KickoffTime: kick, Team: team, Position: 1 + (i-1)%2,
			})
		}
		return rows
	}
	var rows []historical.Row
	rows = add(rows, 1, 1, utc(1, 12)) // eligible
	rows = add(rows, 2, 1, utc(9, 9))  // availability exactly at round 2 proxy cutoff
	rows = add(rows, 3, 2, utc(10, 12))
	rows = add(rows, 4, 2, utc(13, 12))
	rows = add(rows, 5, 3, utc(9, 7)) // higher round, despite an earlier result
	result := func(rows []historical.Row) ([][]string, report) {
		var out bytes.Buffer
		r, err := run([]historical.SeasonData{{Season: "test", Rows: rows}}, []string{"test"}, nil, 7, 30, csv.NewWriter(&out))
		if err != nil {
			t.Fatal(err)
		}
		lines, err := csv.NewReader(&out).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return lines, r
	}
	before, result1 := result(rows)
	after, result2 := result(rows)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(result1, result2) {
		t.Fatal("backtest is not deterministic")
	}
	if result1.Overall.BPSAwardMismatchRows != 0 || result1.Overall.Fixtures != 5 || result1.Overall.Simulation.N != 20 {
		t.Fatalf("unexpected fixture coverage or audit: %+v", result1.Overall)
	}
	for i := range rows {
		if rows[i].Fixture != 1 {
			rows[i].Minutes, rows[i].BPS, rows[i].Bonus = 0, -99, 0
		}
	}
	changed, _ := result(rows)
	seen := map[string]bool{}
	for i, r := range before {
		if r[1] == "2" {
			if r[3] != utc(9, 12).Format(time.RFC3339) || !slices.Equal(r[:17], changed[i][:17]) {
				t.Fatalf("forecast fields changed or wrong cutoff in double: %v vs %v", r, changed[i])
			}
			seen[r[2]] = true
		}
	}
	if !seen["3"] || !seen["4"] {
		t.Fatalf("missing fixtures in double: %v", seen)
	}
}
