// Package historical imports match-level FPL history from the vaastav
// Fantasy-Premier-League mirror. The official API only exposes match rows for
// the live season; this package caches earlier seasons for the Go dataset step.
package historical

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"better-fpl/internal/fpl"
)

// BaseURL is the root of the public vaastav data mirror.
const BaseURL = "https://raw.githubusercontent.com/vaastav/Fantasy-Premier-League/master/data"

// SeasonData is the cached raw data for one historical season. FDR is
// deliberately absent: the mirror only retains later snapshots of those
// ratings, which are not safe point-in-time training inputs.
type SeasonData struct {
	Season             string `json:"season"`
	Source             string `json:"source"`
	Rows               []Row  `json:"rows"`
	DuplicatesSkipped  int    `json:"duplicates_skipped"`
	InvalidRowsSkipped int    `json:"invalid_rows_skipped"`
}

// Row is one player-match row plus the metadata needed to rebuild features
// without relying on the live season's bootstrap IDs.
type Row struct {
	fpl.MatchRow
	Name        string    `json:"name"`
	Team        int       `json:"team"`
	TeamName    string    `json:"team_name"`
	Position    int       `json:"position"`
	KickoffTime time.Time `json:"kickoff_time"`
	TeamHScore  int       `json:"team_h_score"`
	TeamAScore  int       `json:"team_a_score"`
}

// Import downloads and caches one season, for example "2025-26".
func Import(season, dataDir string) error {
	if season == "" {
		return fmt.Errorf("season must not be empty")
	}
	base := fmt.Sprintf("%s/%s", BaseURL, season)
	merged, err := download(base + "/gws/merged_gw.csv")
	if err != nil {
		return err
	}
	teams, err := download(base + "/teams.csv")
	if err != nil {
		return err
	}
	players, err := download(base + "/player_idlist.csv")
	if err != nil {
		return err
	}

	data, err := parseSeason(season, base, merged, teams, players)
	if err != nil {
		return err
	}
	body, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", season, err)
	}
	path := filepath.Join(dataDir, "historical", season+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return err
	}
	fmt.Printf("historical: imported %d rows for %s (%d duplicates, %d invalid skipped) -> %s\n",
		len(data.Rows), season, data.DuplicatesSkipped, data.InvalidRowsSkipped, path)
	return nil
}

// Load reads every cached historical season in season order. A missing cache
// directory is valid and simply means the dataset is current-season-only.
func Load(dataDir string) ([]SeasonData, error) {
	dir := filepath.Join(dataDir, "historical")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seasons := make([]SeasonData, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var season SeasonData
		if err := json.Unmarshal(body, &season); err != nil {
			return nil, fmt.Errorf("decoding %s: %w", path, err)
		}
		if season.Season == "" {
			return nil, fmt.Errorf("decoding %s: missing season", path)
		}
		seasons = append(seasons, season)
	}
	sort.Slice(seasons, func(i, j int) bool { return seasons[i].Season < seasons[j].Season })
	return seasons, nil
}

func download(url string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "better-fpl historical importer")
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", url, err)
	}
	return body, nil
}

func parseSeason(season, source string, mergedBody, teamsBody, playersBody []byte) (SeasonData, error) {
	teamRecords, teamColumns, err := readCSV(teamsBody)
	if err != nil {
		return SeasonData{}, fmt.Errorf("parsing teams.csv: %w", err)
	}
	teamIDByName := make(map[string]int, len(teamRecords))
	teamNameByID := make(map[int]string, len(teamRecords))
	for _, record := range teamRecords {
		id, err := strconv.Atoi(field(record, teamColumns, "id"))
		if err != nil {
			return SeasonData{}, fmt.Errorf("parsing team id: %w", err)
		}
		name := field(record, teamColumns, "name")
		teamIDByName[name] = id
		teamNameByID[id] = name
	}

	playerRecords, playerColumns, err := readCSV(playersBody)
	if err != nil {
		return SeasonData{}, fmt.Errorf("parsing player_idlist.csv: %w", err)
	}
	validPlayers := make(map[int]bool, len(playerRecords))
	for _, record := range playerRecords {
		id, err := strconv.Atoi(field(record, playerColumns, "id"))
		if err != nil {
			return SeasonData{}, fmt.Errorf("parsing player id: %w", err)
		}
		validPlayers[id] = true
	}

	records, columns, err := readCSV(mergedBody)
	if err != nil {
		return SeasonData{}, fmt.Errorf("parsing merged_gw.csv: %w", err)
	}
	data := SeasonData{Season: season, Source: source, Rows: make([]Row, 0, len(records))}
	seen := make(map[[2]int]struct{}, len(records))

	for i, record := range records {
		p := rowParser{record: record, columns: columns, row: i + 2}
		name := p.requiredString("name")
		teamName := p.requiredString("team")
		positionName := p.requiredString("position")
		if p.err != nil {
			return SeasonData{}, p.err
		}
		position, ok := positionID(positionName)
		if !ok {
			// AM rows are FPL manager entries, not players.
			data.InvalidRowsSkipped++
			continue
		}
		element := p.intField("element", true)
		fixture := p.intField("fixture", true)
		if p.err != nil {
			return SeasonData{}, p.err
		}
		if !validPlayers[element] {
			data.InvalidRowsSkipped++
			continue
		}
		key := [2]int{element, fixture}
		if _, ok := seen[key]; ok {
			data.DuplicatesSkipped++
			continue
		}
		seen[key] = struct{}{}

		teamID, ok := teamIDByName[teamName]
		if !ok {
			return SeasonData{}, fmt.Errorf("row %d: unknown team %q", p.row, teamName)
		}
		opponent := p.intField("opponent_team", true)
		if _, ok := teamNameByID[opponent]; !ok && p.err == nil {
			p.err = fmt.Errorf("row %d: unknown opponent team id %d", p.row, opponent)
		}
		round := p.intField("round", false)
		if round == 0 {
			round = p.intField("GW", true)
		}
		wasHome := p.boolField("was_home")
		kickoffText := p.requiredString("kickoff_time")
		var kickoff time.Time
		if p.err == nil {
			kickoff, err = time.Parse(time.RFC3339, kickoffText)
			if err != nil {
				p.err = fmt.Errorf("row %d: parsing kickoff_time: %w", p.row, err)
			}
		}

		row := Row{
			MatchRow: fpl.MatchRow{
				Season:                season,
				Element:               element,
				Fixture:               fixture,
				OpponentTeam:          opponent,
				WasHome:               wasHome,
				Round:                 round,
				Minutes:               p.intField("minutes", true),
				GoalsScored:           p.intField("goals_scored", false),
				Assists:               p.intField("assists", false),
				CleanSheets:           p.intField("clean_sheets", false),
				GoalsConceded:         p.intField("goals_conceded", false),
				OwnGoals:              p.intField("own_goals", false),
				PenSaved:              p.intField("penalties_saved", false),
				PenMissed:             p.intField("penalties_missed", false),
				YellowCards:           p.intField("yellow_cards", false),
				RedCards:              p.intField("red_cards", false),
				Saves:                 p.intField("saves", false),
				DefensiveContribution: p.optionalInt("defensive_contribution"),
				Bonus:                 p.intField("bonus", false),
				BPS:                   p.intField("bps", false),
				Influence:             fpl.FlexFloat(p.floatField("influence")),
				Creativity:            fpl.FlexFloat(p.floatField("creativity")),
				Threat:                fpl.FlexFloat(p.floatField("threat")),
				ICTIndex:              fpl.FlexFloat(p.floatField("ict_index")),
				ExpectedGoals:         fpl.FlexFloat(p.floatField("expected_goals")),
				ExpectedAssists:       fpl.FlexFloat(p.floatField("expected_assists")),
				TotalPoints:           p.intField("total_points", true),
			},
			Name:        name,
			Team:        teamID,
			TeamName:    teamName,
			Position:    position,
			KickoffTime: kickoff,
			TeamHScore:  p.intField("team_h_score", true),
			TeamAScore:  p.intField("team_a_score", true),
		}
		if p.err != nil {
			return SeasonData{}, p.err
		}
		data.Rows = append(data.Rows, row)
	}

	sort.Slice(data.Rows, func(i, j int) bool {
		a, b := data.Rows[i], data.Rows[j]
		if !a.KickoffTime.Equal(b.KickoffTime) {
			return a.KickoffTime.Before(b.KickoffTime)
		}
		if a.Round != b.Round {
			return a.Round < b.Round
		}
		if a.Element != b.Element {
			return a.Element < b.Element
		}
		return a.Fixture < b.Fixture
	})
	return data, nil
}

func readCSV(body []byte) ([][]string, map[string]int, error) {
	reader := csv.NewReader(bytes.NewReader(body))
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	if len(records) == 0 {
		return nil, nil, fmt.Errorf("empty CSV")
	}
	columns := make(map[string]int, len(records[0]))
	for i, name := range records[0] {
		columns[strings.TrimSpace(name)] = i
	}
	return records[1:], columns, nil
}

func field(record []string, columns map[string]int, name string) string {
	i, ok := columns[name]
	if !ok || i >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[i])
}

func positionID(position string) (int, bool) {
	switch strings.ToUpper(position) {
	case "GK", "GKP":
		return 1, true
	case "DEF":
		return 2, true
	case "MID":
		return 3, true
	case "FWD":
		return 4, true
	default:
		return 0, false
	}
}

type rowParser struct {
	record  []string
	columns map[string]int
	row     int
	err     error
}

func (p *rowParser) stringField(name string) string {
	return field(p.record, p.columns, name)
}

func (p *rowParser) requiredString(name string) string {
	value := p.stringField(name)
	if value == "" && p.err == nil {
		p.err = fmt.Errorf("row %d: missing %s", p.row, name)
	}
	return value
}

func (p *rowParser) intField(name string, required bool) int {
	if p.err != nil {
		return 0
	}
	value := p.stringField(name)
	if value == "" {
		if required {
			p.err = fmt.Errorf("row %d: missing %s", p.row, name)
		}
		return 0
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		p.err = fmt.Errorf("row %d: parsing %s %q: %w", p.row, name, value, err)
	}
	return parsed
}

func (p *rowParser) optionalInt(name string) *int {
	if p.stringField(name) == "" {
		return nil
	}
	n := p.intField(name, true)
	return &n
}

func (p *rowParser) floatField(name string) float64 {
	if p.err != nil {
		return 0
	}
	value := p.stringField(name)
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		p.err = fmt.Errorf("row %d: parsing %s %q: %w", p.row, name, value, err)
	}
	return parsed
}

func (p *rowParser) boolField(name string) bool {
	if p.err != nil {
		return false
	}
	value := p.stringField(name)
	if value == "" {
		p.err = fmt.Errorf("row %d: missing %s", p.row, name)
		return false
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		p.err = fmt.Errorf("row %d: parsing %s %q: %w", p.row, name, value, err)
	}
	return parsed
}
