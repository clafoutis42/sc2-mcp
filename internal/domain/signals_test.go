package domain

import (
	"math"
	"strings"
	"testing"
)

func ofKind(ss []Signal, k SignalKind) []Signal {
	var out []Signal
	for _, s := range ss {
		if s.Kind == k {
			out = append(out, s)
		}
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestSignals_DefaultConfig(t *testing.T) {
	want := SignalConfig{BankThreshold: 800, BankMinSeconds: 20, WorkerGapSeconds: 12, WorkerCap: 70,
		IdleMinSeconds: 30, BadTradeRatio: 2.5, BadTradeMinValue: 300}
	if got := DefaultSignalConfig(); got != want {
		t.Errorf("DefaultSignalConfig() = %+v, want %+v", got, want)
	}
}

func TestSignals_SupplyBlocked(t *testing.T) {
	ev := []Event{
		PlayerStats{Loop: secs(110), Player: 1, FoodUsed: 90, FoodMade: 100},
		PlayerStats{Loop: secs(120), Player: 1, FoodUsed: 100, FoodMade: 100},
		PlayerStats{Loop: secs(130), Player: 1, FoodUsed: 100, FoodMade: 100},
		PlayerStats{Loop: secs(140), Player: 1, FoodUsed: 100, FoodMade: 108},
		PlayerStats{Loop: secs(150), Player: 1, FoodUsed: 200, FoodMade: 200}, // maxed: not blocked
		PlayerStats{Loop: secs(140), Player: 2, FoodUsed: 10, FoodMade: 10},   // other player
	}
	sortEvents(ev)
	r := Replay{Duration: secs(160), Events: ev, Players: []Player{{ID: 1}, {ID: 2}}}
	got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "supply_blocked")
	if len(got) != 1 {
		t.Fatalf("supply_blocked = %+v, want 1", got)
	}
	s := got[0]
	if s.Player != 1 || s.Start != secs(120) || s.End != secs(140) || !near(s.Magnitude, 20) || s.Detail == "" {
		t.Errorf("signal = %+v, want 2:00-2:20 magnitude 20", s)
	}
}

func TestSignals_BankHigh(t *testing.T) {
	bank := map[float64][2]int{60: {700, 200}, 70: {1200, 300}, 80: {900, 0}, 90: {100, 0}, 120: {1000, 0}, 130: {0, 0}}
	var ev []Event
	for _, at := range []float64{50, 60, 70, 80, 90, 100, 110, 120, 130} {
		b := bank[at]
		ev = append(ev, PlayerStats{Loop: secs(at), Player: 1, FoodUsed: 10, FoodMade: 20, Minerals: b[0], Gas: b[1]})
	}
	r := Replay{Duration: secs(140), Events: ev, Players: []Player{{ID: 1}}}
	got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "bank_high")
	if len(got) != 1 {
		t.Fatalf("bank_high = %+v, want 1 (the 10s run at 2:00 is too short)", got)
	}
	s := got[0]
	if s.Start != secs(60) || s.End != secs(90) || s.Magnitude != 1500 {
		t.Errorf("signal = %+v, want 1:00-1:30 peak 1500", s)
	}
}

func TestSignals_WorkerGap_IgnoresSupplyBlock(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1},
		UnitBorn{Loop: 0, Tag: 2, Type: "Probe", Player: 1},
		UnitBorn{Loop: secs(20), Tag: 3, Type: "Probe", Player: 1},
		UnitBorn{Loop: secs(32), Tag: 4, Type: "Probe", Player: 1},  // back to back: no gap
		UnitBorn{Loop: secs(80), Tag: 5, Type: "Probe", Player: 1},  // idle 32s..68s
		UnitBorn{Loop: secs(150), Tag: 6, Type: "Probe", Player: 1}, // idle 80s..138s, supply blocked
	}
	for at := 0.0; at <= 160; at += 10 {
		used := 10.0
		if at >= 80 && at < 150 {
			used = 20
		}
		ev = append(ev, PlayerStats{Loop: secs(at), Player: 1, FoodUsed: used, FoodMade: 20})
	}
	sortEvents(ev)
	r := Replay{Duration: secs(160), Events: ev, Players: []Player{{ID: 1, Race: RaceProtoss}}}
	got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "worker_gap")
	if len(got) != 1 {
		t.Fatalf("worker_gap = %+v, want 1", got)
	}
	s := got[0]
	if s.Start != secs(32) || s.End != secs(68) || !near(s.Magnitude, (secs(68)-secs(32)).Seconds()) {
		t.Errorf("signal = %+v, want 0:32-1:08 (~36s)", s)
	}
}

func TestSignals_UnitsLostWithoutTrade(t *testing.T) {
	r := fightReplay()
	tr := NewUnitTracker(r.Events)
	got := ofKind(Signals(r, tr, 1, DefaultSignalConfig()), "units_lost_without_trade")
	if len(got) != 1 {
		t.Fatalf("player 1 = %+v, want 1 (lost 350 vs 100)", got)
	}
	if s := got[0]; s.Start != secs(100) || s.End != secs(106) || s.Magnitude != 350 {
		t.Errorf("signal = %+v", s)
	}
	if got := ofKind(Signals(r, tr, 2, DefaultSignalConfig()), "units_lost_without_trade"); len(got) != 0 {
		t.Errorf("player 2 = %+v, want none", got)
	}
}

func TestSignals_ProductionIdle(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Gateway", Player: 1},
		UnitBorn{Loop: 0, Tag: 2, Type: "WarpGate", Player: 1},
		UnitBorn{Loop: 0, Tag: 3, Type: "BarracksReactor", Player: 1},
		UnitBorn{Loop: secs(50), Tag: 10, Type: "Zealot", Player: 1}, // busy 23s..50s
	}
	r := Replay{Duration: secs(120), Events: ev, Players: []Player{{ID: 1, Race: RaceProtoss}}}
	got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "production_idle")
	if len(got) != 2 {
		t.Fatalf("production_idle = %+v, want 2 Gateway minutes", got)
	}
	if s := got[0]; s.Start != 0 || s.End != secs(60) || !near(s.Magnitude, 33) ||
		!strings.Contains(s.Detail, "Gateway") || !strings.Contains(s.Detail, "approximation") {
		t.Errorf("minute 0 = %+v, want idle 33s", s)
	}
	if s := got[1]; s.Start != secs(60) || s.End != secs(120) || !near(s.Magnitude, 60) {
		t.Errorf("minute 1 = %+v, want idle 60s", s)
	}

	r.Players[0].Race = RaceZerg
	if got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "production_idle"); len(got) != 0 {
		t.Errorf("zerg: %+v, want none", got)
	}
}

func TestSignals_Mules(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "OrbitalCommand", Player: 1},
		UnitBorn{Loop: secs(100), Tag: 2, Type: "MULE", Player: 1},
		UnitBorn{Loop: secs(130), Tag: 3, Type: "MULE", Player: 1},
		UnitDied{Loop: secs(164), Tag: 2},
		UnitBorn{Loop: secs(140), Tag: 4, Type: "MULE", Player: 2},
	}
	sortEvents(ev)
	r := Replay{Duration: secs(200), Events: ev, Players: []Player{{ID: 1, Race: RaceTerran}, {ID: 2, Race: RaceTerran}}}
	got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "mules")
	if len(got) != 2 {
		t.Fatalf("mules = %+v, want 2", got)
	}
	if s := got[0]; s.Start != secs(100) || s.End != secs(164) || s.Magnitude != 1 {
		t.Errorf("mule = %+v", s)
	}
}

func TestSignals_NoPanicOnEmpty(t *testing.T) {
	if got := Signals(Replay{}, nil, 1, DefaultSignalConfig()); len(got) != 0 {
		t.Errorf("empty replay: %+v", got)
	}
}

// A 0/0 sample (no supply provider yet, e.g. the first loop or a
// best-effort stream) is not a supply block.
func TestSignals_SupplyBlockedIgnoresZeroCap(t *testing.T) {
	ev := []Event{
		PlayerStats{Loop: 0, Player: 1, FoodUsed: 0, FoodMade: 0},
		PlayerStats{Loop: secs(10), Player: 1, FoodUsed: 12, FoodMade: 15},
	}
	r := Replay{Duration: secs(20), Events: ev, Players: []Player{{ID: 1}}}
	if got := ofKind(Signals(r, NewUnitTracker(ev), 1, DefaultSignalConfig()), "supply_blocked"); len(got) != 0 {
		t.Fatalf("supply_blocked = %+v, want none", got)
	}
}
