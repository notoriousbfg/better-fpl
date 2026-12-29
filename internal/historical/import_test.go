package historical

import (
	"testing"
)

func TestParseSeasonFiltersAndSortsRows(t *testing.T) {
	teamsCSV := `id,name,short_name
1,Arsenal,ARS
2,Chelsea,CHE
`
	playersCSV := `first_name,second_name,id
Bukayo,Saka,10
`
	mergedCSV := `name,position,team,element,fixture,opponent_team,round,was_home,kickoff_time,minutes,total_points,team_h_score,team_a_score,goals_scored,assists,expected_goals,expected_assists,bps,influence,creativity,threat,ict_index
Bukayo Saka,MID,Arsenal,10,101,2,2,False,2025-08-23T15:00:00Z,80,5,0,2,0,1,0.2,0.1,40,50,10,30,60.5
Bukayo Saka,MID,Arsenal,10,100,2,1,True,2025-08-16T14:00:00Z,90,10,2,1,1,1,0.8,0.4,50,60,20,70,80.5
Bukayo Saka,MID,Arsenal,10,100,2,1,True,2025-08-16T14:00:00Z,90,10,2,1,1,1,0.8,0.4,50,60,20,70,80.5
Test Manager,AM,Arsenal,10,102,2,3,True,2025-08-30T14:00:00Z,0,0,1,0,0,0,0.0,0.0,0,0,0,0,0.0
Ghost Player,DEF,Arsenal,999,103,2,4,True,2025-09-13T14:00:00Z,0,0,1,0,0,0,0.0,0.0,0,0,0,0,0.0
`

	data, err := parseSeason("2025-26", "test-source", []byte(mergedCSV), []byte(teamsCSV), []byte(playersCSV))
	if err != nil {
		t.Fatalf("parseSeason returned error: %v", err)
	}
	if len(data.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(data.Rows))
	}
	if data.DuplicatesSkipped != 1 || data.InvalidRowsSkipped != 2 {
		t.Fatalf("got duplicates=%d invalid=%d, want 1 and 2", data.DuplicatesSkipped, data.InvalidRowsSkipped)
	}
	first := data.Rows[0]
	if first.Round != 1 || !first.WasHome || first.Team != 1 || first.OpponentTeam != 2 || first.Position != 3 {
		t.Fatalf("unexpected first row metadata: %+v", first)
	}
	if first.ExpectedGoals.Float64() != 0.8 || first.ExpectedAssists.Float64() != 0.4 || first.TotalPoints != 10 {
		t.Fatalf("unexpected first row stats: %+v", first.MatchRow)
	}
	if first.TeamHScore != 2 || first.TeamAScore != 1 {
		t.Fatalf("unexpected first row scores: %+v", first)
	}
	if data.Rows[1].Round != 2 || data.Rows[1].WasHome {
		t.Fatalf("rows were not sorted chronologically: %+v", data.Rows[1])
	}
}

func TestLoadMissingCache(t *testing.T) {
	seasons, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if len(seasons) != 0 {
		t.Fatalf("got %d seasons, want none", len(seasons))
	}
}
