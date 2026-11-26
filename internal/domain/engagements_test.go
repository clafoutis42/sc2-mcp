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
