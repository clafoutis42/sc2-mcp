package domain

import (
	"reflect"
	"testing"
)

func secs(s float64) Loop { return LoopFromSeconds(s) }

// synthReplay: player 1 (Protoss) and player 2; stats every 224 loops.
func synthReplay() Replay {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1},
		UnitBorn{Loop: 0, Tag: 2, Type: "Probe", Player: 1},
		UnitBorn{Loop: 0, Tag: 3, Type: "Nexus", Player: 2},
		UnitInit{Loop: secs(18), Tag: 10, Type: "Pylon", Player: 1},
		UnitDone{Loop: secs(43), Tag: 10},
		UnitBorn{Loop: secs(40), Tag: 11, Type: "Probe", Player: 1},
		UnitInit{Loop: secs(60), Tag: 12, Type: "Gateway", Player: 1},
		UnitInit{Loop: secs(70), Tag: 13, Type: "Pylon", Player: 2},
		UnitBorn{Loop: secs(150), Tag: 20, Type: "Stalker", Player: 1},
		UnitBorn{Loop: secs(151), Tag: 21, Type: "Stalker", Player: 1},
		UnitDied{Loop: secs(200), Tag: 20},
		UpgradeDone{Loop: secs(300), Player: 1, Name: "WarpGateResearch"},
		UpgradeDone{Loop: 0, Player: 1, Name: "RewardDanceProtoss"},
	}
	for l := Loop(0); l <= secs(310); l += 224 {
		ev = append(ev, PlayerStats{Loop: l, Player: 1, FoodUsed: float64(12 + l/224), FoodMade: 15,
			Minerals: int(l), Workers: int(12 + l/224), ArmyMinerals: int(l / 2)})
	}
	// stats are appended after events; keep loop order for sanity
	sortEvents(ev)
	return Replay{Duration: secs(310), Events: ev, Players: []Player{{ID: 1}, {ID: 2}}}
}

func sortEvents(ev []Event) {
	for i := 1; i < len(ev); i++ {
		for j := i; j > 0 && ev[j].At() < ev[j-1].At(); j-- {
			ev[j], ev[j-1] = ev[j-1], ev[j]
		}
	}
}

func TestBuildOrder_StructuresAndUpgrades(t *testing.T) {
	r := synthReplay()
	steps := BuildOrder(r, NewUnitTracker(r.Events), BuildOrderOpts{Player: 1})
	if len(steps) != 3 {
		t.Fatalf("steps = %+v, want pylon, gateway, upgrade", steps)
	}
	pylon := steps[0]
	if pylon.Name != "Pylon" || pylon.Kind != "structure" || pylon.Loop != secs(18) || pylon.Approximate {
		t.Errorf("pylon = %+v", pylon)
	}
	// latest stats at/before 18s (loop 403): loop 224 -> 13 supply used... see below
	wantSupply := int(12 + Loop(224)/224)
	if pylon.Supply != wantSupply {
		t.Errorf("pylon supply = %d, want %d", pylon.Supply, wantSupply)
	}
	up := steps[2]
	if up.Kind != "upgrade" || up.Name != "WarpGateResearch" || !up.Approximate || up.Loop != secs(300)-secs(100) {
		t.Errorf("upgrade = %+v, want at %d", up, secs(200))
	}
	if up.Loop.Clock() != "3:20" {
		t.Errorf("upgrade clock = %s", up.Loop.Clock())
	}
}

func TestBuildOrder_ExcludesWorkersByDefault(t *testing.T) {
	r := synthReplay()
	tr := NewUnitTracker(r.Events)
	for _, s := range BuildOrder(r, tr, BuildOrderOpts{Player: 1, IncludeUnits: true}) {
		if s.Name == "Probe" || s.Kind == "unit" && s.Name != "Stalker" {
			t.Errorf("unexpected step %+v", s)
		}
	}
	var probes, stalkers int
	for _, s := range BuildOrder(r, tr, BuildOrderOpts{Player: 1, IncludeUnits: true, IncludeWorkers: true}) {
		switch s.Name {
		case "Probe":
			probes++
			if !s.Approximate || s.Loop != secs(40)-secs(12) {
				t.Errorf("probe step = %+v", s)
			}
		case "Stalker":
			stalkers++
		}
	}
	if probes != 1 || stalkers != 2 { // start-of-game probe excluded
		t.Errorf("probes=%d stalkers=%d", probes, stalkers)
	}
	for _, s := range BuildOrder(r, tr, BuildOrderOpts{Player: 1}) {
		if s.Kind == "unit" {
			t.Errorf("units included by default: %+v", s)
		}
	}
}

func TestBuildOrder_Until(t *testing.T) {
	r := synthReplay()
	steps := BuildOrder(r, NewUnitTracker(r.Events), BuildOrderOpts{Player: 1, Until: secs(30)})
	if len(steps) != 1 || steps[0].Name != "Pylon" {
		t.Errorf("steps = %+v", steps)
	}
}

func TestBuildOrder_ZergLarvaAndMorph(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Hatchery", Player: 1},
		UnitBorn{Loop: 0, Tag: 2, Type: "Larva", Player: 1},
		UnitTypeChange{Loop: 10, Tag: 2, NewType: "Egg"},
		UnitBorn{Loop: 10 + secs(12), Tag: 3, Type: "Drone", Player: 1},
		UnitTypeChange{Loop: 10 + secs(12), Tag: 2, NewType: "Larva"},
		UnitInit{Loop: 1000, Tag: 4, Type: "SpawningPool", Player: 1},
		UnitTypeChange{Loop: 3000, Tag: 1, NewType: "Lair"},
	}
	r := Replay{Duration: 4000, Events: ev}
	steps := BuildOrder(r, NewUnitTracker(ev), BuildOrderOpts{Player: 1, IncludeWorkers: true})
	want := []BuildStep{
		{Loop: 10, Kind: "unit", Name: "Drone", Approximate: true},
		{Loop: 1000, Kind: "structure", Name: "SpawningPool"},
		{Loop: 3000, Kind: "morph", Name: "Lair"},
	}
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("steps = %+v\nwant %+v", steps, want)
	}
}

func TestEconomyTimeline_Sampling(t *testing.T) {
	r := synthReplay()
	pts := EconomyTimeline(r, NewUnitTracker(r.Events), 1, 672)
	if want := int(r.Duration/672) + 1; len(pts) != want {
		t.Fatalf("samples = %d, want %d", len(pts), want)
	}
	// sample 1 at loop 672: latest stats at loop 672 (3*224)
	p := pts[1]
	if p.Loop != 672 || p.Workers != 15 || p.SupplyUsed != 15 || p.SupplyCap != 15 || p.Minerals != 672 {
		t.Errorf("pts[1] = %+v", p)
	}
	if p.Bases != 1 {
		t.Errorf("bases = %d, want 1", p.Bases)
	}
	// between stats: loop 1344+? use default every with unaligned sample
	pts = EconomyTimeline(r, NewUnitTracker(r.Events), 1, 300)
	if pts[1].Loop != 300 || pts[1].Minerals != 224 {
		t.Errorf("unaligned sample = %+v, want preceding stats (224)", pts[1])
	}
	if got := EconomyTimeline(r, NewUnitTracker(r.Events), 1, 0); len(got) != int(r.Duration/672)+1 {
		t.Errorf("default every: %d samples", len(got))
	}
}

func TestArmyTimeline_Composition(t *testing.T) {
	r := synthReplay()
	pts := ArmyTimeline(r, NewUnitTracker(r.Events), 1, secs(50))
	at := func(l Loop) ArmyPoint {
		for _, p := range pts {
			if p.Loop == l {
				return p
			}
		}
		t.Fatalf("no sample at %d", l)
		return ArmyPoint{}
	}
	if p := at(secs(150)); p.Composition["Stalker"] != 1 { // second stalker born at 151s
		t.Errorf("at 150s: %+v", p)
	}
	if p := at(secs(200)); !reflect.DeepEqual(p.Composition, map[string]int{"Stalker": 1}) || p.ArmySupply != 2 {
		t.Errorf("after death: %+v", p)
	}
	if p := at(0); len(p.Composition) != 0 {
		t.Errorf("start: %+v", p)
	}
}

// Warp-ins arrive as UnitInit (warp start) + UnitDone (warp end), never as
// UnitBorn: they are unit steps at the warp start, exact.
func TestBuildOrder_WarpIns(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1},
		UnitInit{Loop: secs(60), Tag: 2, Type: "Gateway", Player: 1},
		UnitBorn{Loop: secs(150), Tag: 3, Type: "Stalker", Player: 1}, // gateway-trained
		UpgradeDone{Loop: secs(200), Player: 1, Name: "WarpGateResearch"},
		UnitInit{Loop: secs(210), Tag: 4, Type: "Zealot", Player: 1}, // warp-in
		UnitDone{Loop: secs(214), Tag: 4},
		UnitInit{Loop: secs(212), Tag: 5, Type: "Stalker", Player: 2}, // other player
	}
	r := Replay{Duration: secs(300), Events: ev, Players: []Player{{ID: 1}, {ID: 2}}}
	steps := BuildOrder(r, NewUnitTracker(ev), BuildOrderOpts{Player: 1, IncludeUnits: true})
	want := []BuildStep{
		{Loop: secs(60), Kind: "structure", Name: "Gateway"},
		{Loop: secs(120), Kind: "unit", Name: "Stalker", Approximate: true},
		{Loop: secs(100), Kind: "upgrade", Name: "WarpGateResearch", Approximate: true},
		{Loop: secs(210), Kind: "unit", Name: "Zealot"},
	}
	sortSteps := func(s []BuildStep) {
		for i := 1; i < len(s); i++ {
			for j := i; j > 0 && s[j].Loop < s[j-1].Loop; j-- {
				s[j], s[j-1] = s[j-1], s[j]
			}
		}
	}
	sortSteps(want)
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("steps = %+v\nwant %+v", steps, want)
	}
	for _, s := range BuildOrder(r, NewUnitTracker(ev), BuildOrderOpts{Player: 1}) {
		if s.Kind == "unit" {
			t.Errorf("unit step without IncludeUnits: %+v", s)
		}
	}
}
