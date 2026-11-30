package main

import (
	"math"
	"testing"
)

func TestExitLanderLooksAtEyeLevelAndRetriesInChamber(t *testing.T) {
	w := &explorerHubWorld{}
	g := explorerHubGame(w)
	inner := g.hook
	walks := 0
	g.hook = func(name string, args map[string]any) (any, bool) {
		switch name {
		case "player_state":
			return map[string]any{"loc": map[string]any{"x": g.x * 100, "y": g.y * 100, "z": 200}}, true
		case "move":
			walks++
			if walks == 2 {
				g.x = 25
			}
			return map[string]any{}, true
		}
		return inner(name, args)
	}
	e := explorerHarness(t, g)
	r := e.exitLanderStages(explorerTestContext(t))
	if !r.OK || r.Reason != "left lander" || walks != 2 {
		t.Fatalf("result=%+v walks=%d", r, walks)
	}
	looks := g.calls("look_at")
	if len(looks) != 5 {
		t.Fatalf("looks=%v", looks)
	}
	for _, look := range looks {
		if z := look["z"].(float64); math.Abs(z-2.1) > 1e-9 {
			t.Fatalf("look target z=%v, want 2.1 m", z)
		}
	}
	if got := g.sequence("look_at", "move_to", "key", "pause", "move"); got != "look_at,move_to,key e/150,pause 3s,move_to,pause 1s,look_at,key e/150,pause 3s,look_at,move,look_at,key e/150,pause 3s,look_at,move" {
		t.Fatalf("sequence=%s", got)
	}
}
