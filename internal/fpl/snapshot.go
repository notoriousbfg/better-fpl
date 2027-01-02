package fpl

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PlayerReport contains official observations, not forecasts or model features.
type PlayerReport struct {
	ID        int     `json:"id"`
	Name      string  `json:"web_name"`
	Team      int     `json:"team"`
	Status    string  `json:"status"`
	News      string  `json:"news"`
	NewsAdded *string `json:"news_added"`
	Source    string  `json:"scout_news_link"`
	This      *int    `json:"chance_of_playing_this_round"`
	Next      *int    `json:"chance_of_playing_next_round"`
	Penalties *int    `json:"penalties_order"`
	Direct    *int    `json:"direct_freekicks_order"`
	Corners   *int    `json:"corners_and_indirect_freekicks_order"`
}

type Snapshot struct {
	Captured time.Time            `json:"captured_at"`
	Current  int                  `json:"current_round"`
	Next     int                  `json:"next_round"`
	Target   int                  `json:"upcoming_round"`
	Deadline time.Time            `json:"upcoming_deadline,omitempty"`
	Players  map[int]PlayerReport `json:"players"`
}

// Use season-scoped IDs. FPL seasons start in the second half of the year.
func seasonStart(t time.Time) int {
	if t.Month() < time.July {
		return t.Year() - 1
	}
	return t.Year()
}

const stamp = "20060102T150405.000000000Z"

// Capture always fetches a fresh response. Never manufacture capture times for cached files.
func (c *Client) Capture(dir string) (string, error) {
	body, err := c.get(bootstrapURL)
	if err != nil {
		return "", err
	}
	return saveSnapshot(dir, body, time.Now().UTC())
}

func saveSnapshot(dir string, body []byte, at time.Time) (string, error) {
	var b struct {
		Events  []Event        `json:"events"`
		Players []PlayerReport `json:"elements"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return "", err
	}
	if len(b.Players) == 0 {
		return "", fmt.Errorf("empty player snapshot")
	}
	s := Snapshot{Captured: at.UTC(), Players: map[int]PlayerReport{}}
	year := 0
	for _, e := range b.Events {
		if e.ID == 1 && !e.DeadlineTime.IsZero() {
			year = seasonStart(e.DeadlineTime)
		}
		if e.IsCurrent {
			s.Current = e.ID
		}
		if e.IsNext {
			s.Next = e.ID
		}
		if e.DeadlineTime.After(at) && (s.Target == 0 || e.DeadlineTime.Before(s.Deadline)) {
			s.Target = e.ID
			s.Deadline = e.DeadlineTime
		}
	}
	if year == 0 {
		return "", fmt.Errorf("snapshot missing season opener")
	}
	for _, p := range b.Players {
		if _, ok := s.Players[p.ID]; ok || p.ID <= 0 {
			return "", fmt.Errorf("invalid/duplicate player id %d", p.ID)
		}
		s.Players[p.ID] = p
	}
	folder := filepath.Join(dir, "snapshots", fmt.Sprint(year))
	if err := os.MkdirAll(folder, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(folder, fmt.Sprintf("%s-gw%02d.json.gz", at.UTC().Format(stamp), s.Target))
	tmp, err := os.CreateTemp(folder, ".capture-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	gz := gzip.NewWriter(tmp)
	err = json.NewEncoder(gz).Encode(s)
	if e := gz.Close(); err == nil {
		err = e
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	return path, os.Link(tmp.Name(), path)
}

// Reports selects the latest same-season capture and the last one strictly
// before the requested deadline while that GW was the upcoming round.
type Reports struct {
	Latest *Snapshot `json:"latest"`
	Before *Snapshot `json:"before"`
}

func LoadReports(dir string, gw int, deadline time.Time) (Reports, error) {
	var r Reports
	paths, err := filepath.Glob(filepath.Join(dir, "snapshots", fmt.Sprint(seasonStart(deadline)), "*.json.gz"))
	if err != nil {
		return r, err
	}
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	for _, p := range paths {
		base := filepath.Base(p)
		want := strings.HasSuffix(base, fmt.Sprintf("-gw%02d.json.gz", gw)) && base < deadline.UTC().Format(stamp)
		if r.Latest != nil && !want {
			continue
		}
		s, err := readSnapshot(p)
		if err != nil {
			return r, fmt.Errorf("reading %s: %w", p, err)
		}
		if r.Latest == nil {
			r.Latest = s
		}
		if want && s.Target == gw && s.Captured.Before(deadline) {
			r.Before = s
			break
		}
	}
	return r, nil
}
func readSnapshot(path string) (*Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	var s Snapshot
	err = json.NewDecoder(z).Decode(&s)
	return &s, err
}
