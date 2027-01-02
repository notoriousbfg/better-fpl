package fpl

import (
	"testing"
	"time"
)

func TestSnapshotSelection(t *testing.T) {
	dir := t.TempDir()
	deadline := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	payload := []byte(`{"events":[{"id":1,"deadline_time":"2026-08-10T12:00:00Z","is_current":true},{"id":2,"deadline_time":"2026-08-20T12:00:00Z","is_next":true}],"elements":[{"id":4,"penalties_order":2,"chance_of_playing_next_round":0}]}`)
	read := func() Reports {
		r, e := LoadReports(dir, 2, deadline)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	save := func(at time.Time) {
		if _, e := saveSnapshot(dir, payload, at); e != nil {
			t.Fatal(e)
		}
	}
	save(deadline)
	if r := read(); r.Latest == nil || r.Before != nil {
		t.Fatal("deadline capture is not before deadline")
	}
	save(deadline.Add(-2 * time.Hour))
	at := deadline.Add(-time.Hour)
	save(at)
	r := read()
	if r.Before == nil || !r.Before.Captured.Equal(at) || !r.Latest.Captured.Equal(deadline) {
		t.Fatal("wrong captures")
	}
	p := r.Before.Players[4]
	if p.Next == nil || *p.Next != 0 || p.This != nil || p.Direct != nil || *p.Penalties != 2 {
		t.Fatal("missing/zero fields not preserved")
	}
	if _, err := saveSnapshot(dir, payload, at); err == nil {
		t.Fatal("overwrote capture")
	}
	other, e := LoadReports(dir, 2, deadline.AddDate(1, 0, 0))
	if e != nil || other.Latest != nil {
		t.Fatal("cross-season match")
	}
}
