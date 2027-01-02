package dataset

// Isolated historical export: reuses the production feature definitions without
// overwriting train.csv, feature order or model files. All fixtures of a GW
// share a snapshot; kickoff + 3h is a conservative result-availability proxy.
import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"time"

	"better-fpl/internal/fpl"
	"better-fpl/internal/historical"
)

func ExportExperiment(w io.Writer, seasons []historical.SeasonData, deadlines map[string]map[int]time.Time) error {
	csvw := csv.NewWriter(w)
	header := []string{"season", "round", "element", "fixture", "cutoff", "team_xgf", "team_xga"}
	if err := csvw.Write(append(header, FeatureNames...)); err != nil {
		return err
	}
	for _, s := range seasons {
		rounds := map[int][]historical.Row{}
		rows := append([]historical.Row(nil), s.Rows...)
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].KickoffTime.Before(rows[j].KickoffTime) })
		for _, r := range rows {
			rounds[r.Round] = append(rounds[r.Round], r)
		}
		var keys []int
		for gw := range rounds {
			keys = append(keys, gw)
		}
		sort.Ints(keys)
		for _, gw := range keys {
			target := rounds[gw]
			cutoff := deadlines[s.Season][gw]
			if cutoff.IsZero() {
				cutoff = target[0].KickoffTime.Add(-24 * time.Hour)
			}
			if cutoff.After(target[0].KickoffTime) {
				return fmt.Errorf("%s GW%d: deadline after kickoff", s.Season, gw)
			}
			prior := map[int][]fpl.MatchRow{}
			var known []historical.Row
			for _, r := range rows {
				if r.Round < gw && r.KickoffTime.Add(3*time.Hour).Before(cutoff) {
					known = append(known, r)
					prior[r.Element] = append(prior[r.Element], r.MatchRow)
				}
			}
			timelines := buildHistoricalTeamTimelines(known)
			for _, r := range target {
				ctx := nanContext()
				ctx.isHome = boolToFloat(r.WasHome)
				ctx.oppXGFor5, ctx.oppXGAgainst5 = oppFormBefore(timelines[r.OpponentTeam], cutoff)
				ctx.revGoalDiff, ctx.revXGDiff = reverseFixtureBefore(timelines[r.Team], r.OpponentTeam, cutoff)
				tf, ta := oppFormBefore(timelines[r.Team], cutoff)
				rec := []string{s.Season, strconv.Itoa(gw), strconv.Itoa(r.Element), strconv.Itoa(r.Fixture), cutoff.UTC().Format(time.RFC3339)}
				for _, v := range append([]float64{tf, ta}, computeFeatures(r.Position, prior[r.Element], ctx)...) {
					if math.IsNaN(v) {
						rec = append(rec, "")
					} else {
						rec = append(rec, strconv.FormatFloat(v, 'g', -1, 64))
					}
				}
				if err := csvw.Write(rec); err != nil {
					return err
				}
			}
		}
	}
	csvw.Flush()
	return csvw.Error()
}
