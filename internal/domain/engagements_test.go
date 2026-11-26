package domain

import (
	"reflect"
	"testing"
)

// fightReplay: player 1 at (50,50) with a Nexus, player 2 far away. Deaths
// at 0s,3s,6s near (50,50) form one fight; a lone Zergling death at 8s at
// (150,150) is a separate cluster worth 25 and is dropped.
func fightReplay() Replay {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1, X: 45, Y: 45},
		UnitBorn{Loop: 0, Tag: 2, Type: "Hatchery", Player: 2, X: 160, Y: 160},
		UnitBorn{Loop: 0, Tag: 10, Type: "Stalker", Player: 1, X: 50, Y: 50},
		UnitBorn{Loop: 0, Tag: 11, Type: "Stalker", Player: 1, X: 50, Y: 50},
		UnitBorn{Loop: 0, Tag: 20, Type: "Roach", Player: 2, X: 50, Y: 50},
		UnitBorn{Loop: 0, Tag: 21, Type: "Zergling", Player: 2, X: 150, Y: 150},
		UnitBorn{Loop: 0, Tag: 30, Type: "MineralField", Player: 0, X: 52, Y: 52},
		UnitInit{Loop: 0, Tag: 40, Type: "Pylon", Player: 1, X: 51, Y: 51},
		UnitDied{Loop: secs(100), Tag: 10, KillerPlayer: 2, X: 50, Y: 50},
		UnitDied{Loop: secs(103), Tag: 20, KillerPlayer: 1, X: 52, Y: 48},
		UnitDied{Loop: secs(104), Tag: 30, X: 52, Y: 52},                  // neutral: ignored
		UnitDied{Loop: secs(105), Tag: 40, KillerPlayer: 2, X: 51, Y: 51}, // under construction: ignored
		UnitDied{Loop: secs(106), Tag: 11, KillerPlayer: 2, X: 49, Y: 52},
		UnitDied{Loop: secs(108), Tag: 21, KillerPlayer: 1, X: 150, Y: 150},
	}
	return Replay{Duration: secs(200), Events: ev, Players: []Player{{ID: 1, Race: RaceProtoss}, {ID: 2, Race: RaceZerg}}}
}

func TestEngagements_ClustersByTimeAndSpace(t *testing.T) {
	r := fightReplay()
	got := Engagements(r, NewUnitTracker(r.Events))
	if len(got) != 1 {
		t.Fatalf("engagements = %+v, want 1", got)
	}
	e := got[0]
	if e.Start != secs(100) || e.End != secs(106) {
		t.Errorf("window = %d..%d", e.Start, e.End)
	}
	if e.X != 50 || e.Y != 50 {
		t.Errorf("centroid = %d,%d", e.X, e.Y)
	}
	if !reflect.DeepEqual(e.Players, []int{1, 2}) {
		t.Errorf("players = %v", e.Players)
	}
	want := []Loss{
		{Player: 1, Units: map[string]int{"Stalker": 2}, Minerals: 250, Gas: 100, Supply: 4},
		{Player: 2, Units: map[string]int{"Roach": 1}, Minerals: 75, Gas: 25, Supply: 2},
	}
	if !reflect.DeepEqual(e.Losses, want) {
		t.Errorf("losses = %+v, want %+v", e.Losses, want)
	}
}

func TestEngagements_SplitsOnTimeGap(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 10, Type: "Stalker", Player: 1},
		UnitBorn{Loop: 0, Tag: 11, Type: "Stalker", Player: 1},
		UnitDied{Loop: secs(100), Tag: 10, KillerPlayer: 2, X: 50, Y: 50},
		UnitDied{Loop: secs(111), Tag: 11, KillerPlayer: 2, X: 50, Y: 50},
	}
	r := Replay{Events: ev, Players: []Player{{ID: 1}, {ID: 2}}}
	if got := Engagements(r, NewUnitTracker(ev)); len(got) != 0 {
		t.Errorf("11s apart, 175 each: want none, got %+v", got)
	}
}

func TestEngagements_NearBase(t *testing.T) {
	r := fightReplay()
	e := Engagements(r, NewUnitTracker(r.Events))
	if len(e) != 1 || e[0].NearBaseOf != 1 {
		t.Fatalf("near base = %+v, want player 1", e)
	}
	// Move the Nexus out of range: no base nearby.
	r.Events[0] = UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1, X: 10, Y: 10}
	e = Engagements(r, NewUnitTracker(r.Events))
	if len(e) != 1 || e[0].NearBaseOf != 0 {
		t.Fatalf("near base = %+v, want 0", e)
	}
}

func TestEngagements_NilTrackerNoPanic(t *testing.T) {
	r := fightReplay()
	if got := Engagements(r, nil); len(got) != 1 {
		t.Errorf("nil tracker: %+v", got)
	}
	if got := Engagements(Replay{}, nil); len(got) != 0 {
		t.Errorf("empty replay: %+v", got)
	}
}

// Two High Templar merging into an Archon die with no killer: not a loss.
func TestEngagements_ArchonMergeIsNotALoss(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 10, Type: "HighTemplar", Player: 1},
		UnitBorn{Loop: 0, Tag: 11, Type: "HighTemplar", Player: 1},
		UnitBorn{Loop: 0, Tag: 12, Type: "HighTemplar", Player: 1},
		UnitBorn{Loop: 0, Tag: 13, Type: "HighTemplar", Player: 1},
		UnitDied{Loop: secs(100), Tag: 10, X: 50, Y: 50},
		UnitDied{Loop: secs(100), Tag: 11, X: 50, Y: 50},
		UnitBorn{Loop: secs(100), Tag: 20, Type: "Archon", Player: 1, X: 50, Y: 50},
		// Real replays: the Archon is UnitInit'd ~8.6s before the templar die.
		UnitInit{Loop: secs(102) - 192, Tag: 21, Type: "Archon", Player: 1, X: 50, Y: 50},
		UnitDied{Loop: secs(102), Tag: 12, X: 50, Y: 50},
		UnitDied{Loop: secs(102), Tag: 13, X: 50, Y: 50},
	}
	sortEvents(ev)
	r := Replay{Duration: secs(200), Events: ev, Players: []Player{{ID: 1, Race: RaceProtoss}, {ID: 2}}}
	tr := NewUnitTracker(ev)
	if got := Engagements(r, tr); len(got) != 0 {
		t.Errorf("engagements = %+v, want none", got)
	}
	if got := ofKind(Signals(r, tr, 1, DefaultSignalConfig()), SignalUnitsLostWithoutTrade); len(got) != 0 {
		t.Errorf("units_lost_without_trade = %+v, want none", got)
	}
}

// A High Templar killed by the enemy is still a loss even if an Archon is
// born nearby at the same time.
func TestEngagements_KilledTemplarStillCounts(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 10, Type: "HighTemplar", Player: 1},
		UnitBorn{Loop: 0, Tag: 11, Type: "HighTemplar", Player: 1},
		UnitDied{Loop: secs(100), Tag: 10, KillerPlayer: 2, X: 50, Y: 50},
		UnitDied{Loop: secs(101), Tag: 11, KillerPlayer: 2, X: 50, Y: 50},
		UnitBorn{Loop: secs(100), Tag: 20, Type: "Archon", Player: 1, X: 50, Y: 50},
	}
	r := Replay{Duration: secs(200), Events: ev, Players: []Player{{ID: 1}, {ID: 2}}}
	if got := Engagements(r, NewUnitTracker(ev)); len(got) != 1 {
		t.Errorf("engagements = %+v, want 1", got)
	}
}
