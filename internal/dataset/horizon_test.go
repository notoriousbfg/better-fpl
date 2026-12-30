package dataset

import (
	"testing"

	"better-fpl/internal/fpl"
)

func TestHorizonGameweeks(t *testing.T) {
	events := []fpl.Event{{ID: 17}, {ID: 18}, {ID: 19}, {ID: 20}, {ID: 21}}

	horizon := horizonGameweeks(events, 18, 3)
	if len(horizon) != 3 || horizon[0].ID != 18 || horizon[1].ID != 19 || horizon[2].ID != 20 {
		t.Fatalf("got %v, want GW18 through GW20", horizon)
	}

	horizon = horizonGameweeks(events, 20, 3)
	if len(horizon) != 2 || horizon[0].ID != 20 || horizon[1].ID != 21 {
		t.Fatalf("season-end horizon got %v, want GW20 and GW21", horizon)
	}

	if horizon := horizonGameweeks(events, 18, 0); len(horizon) != 0 {
		t.Fatalf("zero-count horizon got %v, want empty", horizon)
	}
}
