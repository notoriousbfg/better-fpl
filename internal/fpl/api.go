// Package fpl fetches raw data from the Fantasy Premier League API.
package fpl

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	bootstrapURL = "https://fantasy.premierleague.com/api/bootstrap-static/"
	fixturesURL  = "https://fantasy.premierleague.com/api/fixtures/"
	summaryURL   = "https://fantasy.premierleague.com/api/element-summary/"
	userAgent    = "Mozilla/5.0 (better-fpl; personal FPL analysis tool)"
)

// FlexFloat parses JSON numbers that the FPL API sometimes returns as strings.
type FlexFloat float64

func (f *FlexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("parsing float %q: %w", s, err)
	}
	*f = FlexFloat(v)
	return nil
}

func (f FlexFloat) Float64() float64 { return float64(f) }

type Event struct {
	ID           int       `json:"id"`
	Name         string    `json:"name"`
	DeadlineTime time.Time `json:"deadline_time"`
	IsCurrent    bool      `json:"is_current"`
	IsNext       bool      `json:"is_next"`
	Finished     bool      `json:"finished"`
}

type Team struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	Strength  int    `json:"strength"`
}

type ElementType struct {
	ID           int    `json:"id"`
	SingularName string `json:"singular_name"`
	ShortName    string `json:"singular_name_short"`
}

type Element struct {
	ID                       int       `json:"id"`
	WebName                  string    `json:"web_name"`
	FirstName                string    `json:"first_name"`
	SecondName               string    `json:"second_name"`
	ElementType              int       `json:"element_type"`
	Team                     int       `json:"team"`
	NowCost                  int       `json:"now_cost"`
	SelectedByPercent        FlexFloat `json:"selected_by_percent"`
	Status                   string    `json:"status"`
	News                     string    `json:"news"`
	NewsAdded                *string   `json:"news_added"`
	ChanceOfPlayingThisRound *int      `json:"chance_of_playing_this_round"`
	ChanceOfPlayingNextRound *int      `json:"chance_of_playing_next_round"`
	TotalPoints              int       `json:"total_points"`
	Minutes                  int       `json:"minutes"`
	EpThis                   FlexFloat `json:"ep_this"`
	EpNext                   FlexFloat `json:"ep_next"`
}

type Bootstrap struct {
	Events       []Event       `json:"events"`
	Teams        []Team        `json:"teams"`
	Elements     []Element     `json:"elements"`
	ElementTypes []ElementType `json:"element_types"`
}

type Fixture struct {
	ID                  int        `json:"id"`
	Event               *int       `json:"event"`
	TeamH               int        `json:"team_h"`
	TeamA               int        `json:"team_a"`
	TeamHScore          *int       `json:"team_h_score"`
	TeamAScore          *int       `json:"team_a_score"`
	TeamHDifficulty     int        `json:"team_h_difficulty"`
	TeamADifficulty     int        `json:"team_a_difficulty"`
	KickoffTime         *time.Time `json:"kickoff_time"`
	Finished            bool       `json:"finished"`
	FinishedProvisional bool       `json:"finished_provisional"`
}

// MatchRow is one played match for one player. Season is empty for rows from
// the current-season "history" block (history_past rows carry their season).
type MatchRow struct {
	Season                string    `json:"season"`
	Element               int       `json:"element"`
	Fixture               int       `json:"fixture"`
	OpponentTeam          int       `json:"opponent_team"`
	WasHome               bool      `json:"was_home"`
	Round                 int       `json:"round"`
	Minutes               int       `json:"minutes"`
	GoalsScored           int       `json:"goals_scored"`
	Assists               int       `json:"assists"`
	CleanSheets           int       `json:"clean_sheets"`
	GoalsConceded         int       `json:"goals_conceded"`
	OwnGoals              int       `json:"own_goals"`
	PenSaved              int       `json:"penalties_saved"`
	PenMissed             int       `json:"penalties_missed"`
	YellowCards           int       `json:"yellow_cards"`
	RedCards              int       `json:"red_cards"`
	Saves                 int       `json:"saves"`
	DefensiveContribution *int      `json:"defensive_contribution,omitempty"`
	Bonus                 int       `json:"bonus"`
	BPS                   int       `json:"bps"`
	Influence             FlexFloat `json:"influence"`
	Creativity            FlexFloat `json:"creativity"`
	Threat                FlexFloat `json:"threat"`
	ICTIndex              FlexFloat `json:"ict_index"`
	ExpectedGoals         FlexFloat `json:"expected_goals"`
	ExpectedAssists       FlexFloat `json:"expected_assists"`
	TotalPoints           int       `json:"total_points"`
}

type Summary struct {
	Fixtures    []json.RawMessage `json:"fixtures"`
	History     []MatchRow        `json:"history"`
	HistoryPast []MatchRow        `json:"history_past"`
}

type Client struct {
	http *http.Client
}

func NewClient() *Client {
	return &Client{http: &http.Client{Timeout: 60 * time.Second}}
}

func (c *Client) get(url string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// RawDir returns the directory where scraped payloads are cached.
func RawDir(dataDir string) string { return filepath.Join(dataDir, "raw") }

func writeRaw(dataDir, name string, body []byte) error {
	path := filepath.Join(RawDir(dataDir), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

func readRaw(dataDir, name string) ([]byte, error) {
	body, err := os.ReadFile(filepath.Join(RawDir(dataDir), name))
	if err != nil {
		return nil, fmt.Errorf("missing scraped data %q (run the scrape command first): %w", name, err)
	}
	return body, nil
}

// Scrape downloads bootstrap-static, fixtures and an element-summary for every
// player, caching raw JSON under dataDir/raw.
func (c *Client) Scrape(dataDir string) error {
	bootstrapBody, err := c.get(bootstrapURL)
	if err != nil {
		return err
	}
	var bs Bootstrap
	if err := json.Unmarshal(bootstrapBody, &bs); err != nil {
		return fmt.Errorf("decoding bootstrap: %w", err)
	}
	if _, err := saveSnapshot(dataDir, bootstrapBody, time.Now().UTC()); err != nil {
		return fmt.Errorf("archiving bootstrap context: %w", err)
	}
	if err := writeRaw(dataDir, "bootstrap.json", bootstrapBody); err != nil {
		return err
	}
	fmt.Printf("scraped bootstrap-static (%d elements, %d events)\n", len(bs.Elements), len(bs.Events))

	fixturesBody, err := c.get(fixturesURL)
	if err != nil {
		return err
	}
	if err := writeRaw(dataDir, "fixtures.json", fixturesBody); err != nil {
		return err
	}
	var fixtures []Fixture
	if err := json.Unmarshal(fixturesBody, &fixtures); err != nil {
		return fmt.Errorf("decoding fixtures: %w", err)
	}
	fmt.Printf("scraped fixtures (%d)\n", len(fixtures))

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
		done     int
	)
	sem := make(chan struct{}, 6)
	for _, el := range bs.Elements {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			name := fmt.Sprintf("summary/%d.json", id)
			body, err := c.get(summaryURL + strconv.Itoa(id))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			if err := writeRaw(dataDir, name, body); err != nil && firstErr == nil {
				firstErr = err
			}
			done++
			if done%100 == 0 {
				fmt.Printf("  scraped %d/%d player summaries\n", done, len(bs.Elements))
			}
		}(el.ID)
		time.Sleep(20 * time.Millisecond)
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	fmt.Printf("scraped %d player summaries\n", done)
	return nil
}

// Load reads the cached raw payloads from a previous Scrape.
func Load(dataDir string) (*Bootstrap, []Fixture, map[int]*Summary, error) {
	bootstrapBody, err := readRaw(dataDir, "bootstrap.json")
	if err != nil {
		return nil, nil, nil, err
	}
	var bs Bootstrap
	if err := json.Unmarshal(bootstrapBody, &bs); err != nil {
		return nil, nil, nil, fmt.Errorf("decoding bootstrap: %w", err)
	}

	fixturesBody, err := readRaw(dataDir, "fixtures.json")
	if err != nil {
		return nil, nil, nil, err
	}
	var fixtures []Fixture
	if err := json.Unmarshal(fixturesBody, &fixtures); err != nil {
		return nil, nil, nil, fmt.Errorf("decoding fixtures: %w", err)
	}

	summaries := make(map[int]*Summary, len(bs.Elements))
	for _, el := range bs.Elements {
		body, err := readRaw(dataDir, fmt.Sprintf("summary/%d.json", el.ID))
		if err != nil {
			return nil, nil, nil, err
		}
		var s Summary
		if err := json.Unmarshal(body, &s); err != nil {
			return nil, nil, nil, fmt.Errorf("decoding summary for element %d: %w", el.ID, err)
		}
		summaries[el.ID] = &s
	}
	return &bs, fixtures, summaries, nil
}
