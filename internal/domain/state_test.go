package domain

import "testing"

func TestStateAt_ClampsTime(t *testing.T) {
	r := synthReplay()
	tr := NewUnitTracker(r.Events)
	gs := StateAt(r, tr, nil, r.Duration+1000, secs(60))
	if gs.Loop != r.Duration || !gs.Clamped {
		t.Errorf("late: loop=%d clamped=%v", gs.Loop, gs.Clamped)
	}
	gs = StateAt(r, tr, nil, -5, secs(60))
	if gs.Loop != 0 || !gs.Clamped {
		t.Errorf("negative: loop=%d clamped=%v", gs.Loop, gs.Clamped)
	}
	gs = StateAt(r, tr, nil, secs(100), secs(60))
	if gs.Clamped || gs.Loop != secs(100) {
		t.Errorf("in range: loop=%d clamped=%v", gs.Loop, gs.Clamped)
	}
}

func TestStateAt_PlayerState(t *testing.T) {
	r := synthReplay()
	tr := NewUnitTracker(r.Events)
	gs := StateAt(r, tr, nil, secs(65), secs(60))
	if len(gs.Players) != 2 {
		t.Fatalf("players = %d", len(gs.Players))
	}
	p := gs.Players[0]
	if p.Player != 1 || p.Bases != 1 || p.Structures["Pylon"] != 1 || p.Structures["Nexus"] != 1 {
		t.Errorf("p1 = %+v", p)
	}
	if len(p.InProgress) != 1 || p.InProgress[0] != "Gateway" {
		t.Errorf("in progress = %v", p.InProgress)
	}
	if len(p.UpgradesDone) != 0 {
		t.Errorf("cosmetic upgrade leaked: %v", p.UpgradesDone)
	}
	if p.Workers == 0 || p.SupplyCap != 15 {
		t.Errorf("stats not applied: %+v", p)
	}
	late := StateAt(r, tr, nil, secs(305), secs(60)).Players[0]
	if late.Army["Stalker"] != 1 || len(late.UpgradesDone) != 1 || late.UpgradesDone[0] != "WarpGateResearch" {
		t.Errorf("late = %+v", late)
	}
}

func TestStateAt_RecentWindow(t *testing.T) {
	r := synthReplay()
	tr := NewUnitTracker(r.Events)
	eng := []Engagement{
		{Start: secs(110), End: secs(112), X: 10, Y: 10, Players: []int{1, 2}},
		{Start: secs(30), End: secs(32), X: 10, Y: 10, Players: []int{1, 2}},
	}
	gs := StateAt(r, tr, eng, secs(140), secs(60))
	var fights int
	for _, n := range gs.Recent {
		if n.Kind == "engagement" {
			fights++
			if n.Loop != secs(112) && n.Loop != secs(110) {
				t.Errorf("wrong engagement in window: %+v", n)
			}
		}
	}
	if fights != 1 {
		t.Errorf("engagements in recent = %d, want 1 (%+v)", fights, gs.Recent)
	}
}

func TestStateAt_RecentNotableKinds(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1},
		UnitInit{Loop: secs(100), Tag: 2, Type: "Nexus", Player: 1},
		UnitInit{Loop: secs(110), Tag: 3, Type: "CyberneticsCore", Player: 1},
		UnitInit{Loop: secs(112), Tag: 4, Type: "Pylon", Player: 1},
		UnitDone{Loop: secs(118), Tag: 4},
		UnitDied{Loop: secs(120), Tag: 4, KillerPlayer: 2},
		UpgradeDone{Loop: secs(125), Player: 1, Name: "WarpGateResearch"},
	}
	r := Replay{Duration: secs(200), Events: ev, Players: []Player{{ID: 1}}}
	gs := StateAt(r, NewUnitTracker(ev), nil, secs(130), secs(60))
	got := map[string]int{}
	for _, n := range gs.Recent {
		got[n.Kind]++
	}
	want := map[string]int{"expansion": 1, "tech_started": 1, "structure_lost": 1, "upgrade_done": 1}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("kind %s = %d, want %d (%+v)", k, got[k], v, gs.Recent)
		}
	}
	for i := 1; i < len(gs.Recent); i++ {
		if gs.Recent[i].Loop < gs.Recent[i-1].Loop {
			t.Errorf("recent not sorted: %+v", gs.Recent)
		}
	}
}

func TestFilterEvents_KindsPlayersTypes(t *testing.T) {
	r := synthReplay()
	r.Chat = []ChatMessage{{Loop: secs(10), Player: 1, Text: "gl hf"}}
	tr := NewUnitTracker(r.Events)

	rows := FilterEvents(r, tr, EventFilter{Kinds: []string{"unit_born"}, Players: []int{1}, UnitTypes: []string{"Stalker"}})
	if len(rows) != 2 || rows[0].Unit != "Stalker" || rows[0].Player != 1 {
		t.Errorf("born stalkers = %+v", rows)
	}
	rows = FilterEvents(r, tr, EventFilter{Kinds: []string{"unit_died"}})
	if len(rows) != 1 || rows[0].Unit != "Stalker" || rows[0].Player != 1 || rows[0].Loop != secs(200) {
		t.Errorf("died = %+v", rows)
	}
	rows = FilterEvents(r, tr, EventFilter{Kinds: []string{"chat"}})
	if len(rows) != 1 || rows[0].Detail != "gl hf" || rows[0].Player != 1 {
		t.Errorf("chat = %+v", rows)
	}
	rows = FilterEvents(r, tr, EventFilter{Kinds: []string{"upgrade"}})
	if len(rows) != 2 {
		t.Errorf("upgrades = %+v", rows)
	}
	rows = FilterEvents(r, tr, EventFilter{Kinds: []string{"unit_init"}, From: secs(50), To: secs(65)})
	if len(rows) != 1 || rows[0].Unit != "Gateway" {
		t.Errorf("init window = %+v", rows)
	}
	// Out-of-range windows clamp silently.
	rows = FilterEvents(r, tr, EventFilter{Kinds: []string{"unit_died"}, From: -100, To: r.Duration + 99999})
	if len(rows) != 1 {
		t.Errorf("clamped window = %+v", rows)
	}
	rows = FilterEvents(r, tr, EventFilter{})
	if len(rows) == 0 {
		t.Error("empty filter returned nothing")
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Loop < rows[i-1].Loop {
			t.Fatalf("rows not loop-sorted")
		}
	}
}
