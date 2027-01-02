package dataset

import (
	"bytes"
	"encoding/csv"
	"testing"
	"time"

	"better-fpl/internal/historical"
)

func TestExperimentFreezesBothDoubleFixturesAndWaitsForResults(t *testing.T) {
	first := time.Date(2025, 8, 15, 15, 0, 0, 0, time.UTC)
	deadline := first.Add(7 * 24 * time.Hour)
	rows := []historical.Row{
		historicalTestRow(10, 1, 1, 1, 2, true, first, 75, 5, 1, 0, 0.5),
		historicalTestRow(10, 2, 1, 1, 3, true, deadline.Add(-time.Hour), 0, 0, 0, 1, 0), // still playing at deadline
		historicalTestRow(10, 3, 2, 1, 2, false, deadline.Add(time.Hour), 10, 1, 0, 1, 0.2),
		historicalTestRow(10, 4, 2, 1, 3, false, deadline.Add(3*24*time.Hour), 90, 8, 0, 2, 1),
	}
	var buf bytes.Buffer
	err := ExportExperiment(&buf, []historical.SeasonData{{Season: "2025-26", Rows: rows}}, map[string]map[int]time.Time{"2025-26": {2: deadline}})
	if err != nil {
		t.Fatal(err)
	}
	table, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	idx := map[string]int{}
	for i, col := range table[0] {
		idx[col] = i
	}
	for _, r := range table[3:] {
		if r[idx["minutes_last1"]] != "75" || r[idx["season_apps"]] != "1" || r[idx["team_xgf"]] != "0.5" || r[idx["cutoff"]] != deadline.Format(time.RFC3339) {
			t.Fatalf("unfrozen row: %v", r)
		}
	}
}
