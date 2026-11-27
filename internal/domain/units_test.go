package domain

import (
	"reflect"
	"testing"
)

func TestLookupUnit(t *testing.T) {
	cases := []struct {
		name     string
		cat      Category
		min, gas int
		supply   float64
	}{
		{"Probe", "worker", 50, 0, 1},
		{"Nexus", "townhall", 400, 0, 0},
		{"Stalker", "army", 125, 50, 2},
		{"Larva", "ignored", 0, 0, 0},
	}
	for _, c := range cases {
		u, ok := LookupUnit(c.name)
		if !ok {
			t.Errorf("LookupUnit(%q): not found", c.name)
			continue
		}
		if u.Category != c.cat || u.Minerals != c.min || u.Gas != c.gas || u.Supply != c.supply {
			t.Errorf("LookupUnit(%q) = %+v, want %s %d/%d supply %v", c.name, u, c.cat, c.min, c.gas, c.supply)
		}
	}

	tank, ok := LookupUnit("SiegeTank")
	if !ok {
		t.Fatal("SiegeTank not found")
	}
	sieged, ok := LookupUnit("SiegeTankSieged")
	if !ok || !reflect.DeepEqual(sieged, tank) {
		t.Errorf("SiegeTankSieged = %+v, %v; want SiegeTank's info %+v", sieged, ok, tank)
	}
	if tank.Race != RaceTerran || tank.BuildSeconds <= 0 || len(tank.ProducedBy) == 0 {
		t.Errorf("SiegeTank info incomplete: %+v", tank)
	}

	if _, ok := LookupUnit("NotARealUnit"); ok {
		t.Error("unknown unit found")
	}
	if _, ok := LookupUnit(""); ok {
		t.Error("empty name found")
	}
}

func TestLookupUnit_TableConsistency(t *testing.T) {
	cats := map[Category]bool{CategoryWorker: true, CategoryArmy: true, CategoryStructure: true, CategoryTownhall: true,
		CategoryProduction: true, CategoryTech: true, CategorySupply: true, CategoryIgnored: true}
	for name, u := range unitTable {
		if u.Name != name {
			t.Errorf("%s: Name = %q", name, u.Name)
		}
		if !cats[u.Category] {
			t.Errorf("%s: bad category %q", name, u.Category)
		}
		raceless := u.Category == CategoryIgnored && u.Race == ""
		if !raceless && u.Race != RaceTerran && u.Race != RaceProtoss && u.Race != RaceZerg {
			t.Errorf("%s: bad race %q", name, u.Race)
		}
		if u.Category != CategoryIgnored && (u.BuildSeconds <= 0 || u.Minerals <= 0) {
			t.Errorf("%s: missing cost/time %+v", name, u)
		}
		for _, p := range u.ProducedBy {
			if _, ok := LookupUnit(p); !ok {
				t.Errorf("%s: producer %q not in table", name, p)
			}
		}
	}
	for alias, base := range unitAliases {
		if _, ok := unitTable[alias]; ok {
			t.Errorf("alias %s shadows a table entry", alias)
		}
		if _, ok := unitTable[base]; !ok {
			t.Errorf("alias %s -> %s: base not in table", alias, base)
		}
	}
}

func TestUpgradeResearchSeconds(t *testing.T) {
	if s, ok := UpgradeResearchSeconds("WarpGateResearch"); !ok || s != 100 {
		t.Errorf("WarpGateResearch = %v, %v", s, ok)
	}
	if s, ok := UpgradeResearchSeconds("Stimpack"); !ok || s != 100 {
		t.Errorf("Stimpack = %v, %v", s, ok)
	}
	if _, ok := UpgradeResearchSeconds("RewardDanceStalker"); ok {
		t.Error("cosmetic reward upgrade found")
	}
}

func names(us []UnitState) []string {
	out := make([]string, len(us))
	for i, u := range us {
		out[i] = u.Type
	}
	return out
}

func TestUnitTracker_Lifecycle(t *testing.T) {
	events := []Event{
		UnitInit{Loop: 100, Tag: 1 << 18, Type: "Gateway", Player: 1, X: 10, Y: 20},
		UnitDone{Loop: 1000, Tag: 1 << 18},
		UnitTypeChange{Loop: 3000, Tag: 1 << 18, NewType: "WarpGate"},
		UnitDied{Loop: 5000, Tag: 1 << 18, KillerPlayer: 2},
	}
	tr := NewUnitTracker(events)

	if got := tr.AliveAt(50, 1); len(got) != 0 {
		t.Errorf("AliveAt(50) = %+v, want empty", got)
	}
	got := tr.AliveAt(500, 1)
	if len(got) != 1 || got[0].Type != "Gateway" || !got[0].InProgress {
		t.Fatalf("AliveAt(500) = %+v, want in-progress Gateway", got)
	}
	got = tr.AliveAt(2000, 1)
	if len(got) != 1 || got[0].Type != "Gateway" || got[0].InProgress {
		t.Fatalf("AliveAt(2000) = %+v, want done Gateway", got)
	}
	got = tr.AliveAt(4000, 1)
	if len(got) != 1 || got[0].Type != "WarpGate" || got[0].InProgress {
		t.Fatalf("AliveAt(4000) = %+v, want WarpGate", got)
	}
	if got := tr.AliveAt(6000, 1); len(got) != 0 {
		t.Fatalf("AliveAt(6000) = %+v, want empty", got)
	}
	if got := tr.AliveAt(2000, 2); len(got) != 0 {
		t.Fatalf("AliveAt(2000, player 2) = %+v, want empty", got)
	}

	all := tr.All()
	want := UnitState{Tag: 1 << 18, Type: "WarpGate", Player: 1, Born: 100, Done: 1000, Died: 5000, X: 10, Y: 20}
	if len(all) != 1 || all[0] != want {
		t.Fatalf("All() = %+v, want [%+v]", all, want)
	}
}

func TestUnitTracker_BornUnitsAndOrder(t *testing.T) {
	events := []Event{
		UnitBorn{Loop: 0, Tag: 2 << 18, Type: "Nexus", Player: 1},
		UnitBorn{Loop: 0, Tag: 3 << 18, Type: "Probe", Player: 1},
		UnitBorn{Loop: 300, Tag: 4 << 18, Type: "Zealot", Player: 1},
		UnitBorn{Loop: 200, Tag: 5 << 18, Type: "Drone", Player: 2},
		// Events for unknown tags and a duplicate birth are ignored.
		UnitDone{Loop: 400, Tag: 99 << 18},
		UnitDied{Loop: 400, Tag: 98 << 18},
		UnitTypeChange{Loop: 400, Tag: 97 << 18, NewType: "Lair"},
		UnitBorn{Loop: 500, Tag: 3 << 18, Type: "Zealot", Player: 2},
	}
	tr := NewUnitTracker(events)

	got := tr.AliveAt(0, 1)
	if !reflect.DeepEqual(names(got), []string{"Nexus", "Probe"}) || got[0].InProgress || got[1].InProgress {
		t.Fatalf("AliveAt(0) = %+v, want done Nexus, Probe", got)
	}
	if got := names(tr.AliveAt(1000, 1)); !reflect.DeepEqual(got, []string{"Nexus", "Probe", "Zealot"}) {
		t.Fatalf("AliveAt(1000, 1) = %v", got)
	}
	if got := names(tr.All()); !reflect.DeepEqual(got, []string{"Nexus", "Probe", "Drone", "Zealot"}) {
		t.Fatalf("All() = %v, want born-loop order", got)
	}
	for _, u := range tr.All() {
		if u.InProgress {
			t.Errorf("%s: InProgress for a born unit", u.Type)
		}
	}
}

func TestUnitTracker_NeverFinished(t *testing.T) {
	tr := NewUnitTracker([]Event{
		UnitInit{Loop: 100, Tag: 1 << 18, Type: "Hatchery", Player: 2},
		UnitDied{Loop: 900, Tag: 1 << 18},
	})
	got := tr.AliveAt(500, 2)
	if len(got) != 1 || !got[0].InProgress {
		t.Fatalf("AliveAt(500) = %+v", got)
	}
	all := tr.All()
	if len(all) != 1 || !all[0].InProgress || all[0].Done != 0 || all[0].Died != 900 {
		t.Fatalf("All() = %+v, want cancelled-in-progress hatchery", all)
	}
}

func TestUnitTracker_TagRecycle(t *testing.T) {
	const index = 7
	first, second := int64(index<<18|1), int64(index<<18|2)
	tr := NewUnitTracker([]Event{
		UnitBorn{Loop: 100, Tag: first, Type: "Marine", Player: 1},
		UnitDied{Loop: 500, Tag: first},
		UnitBorn{Loop: 600, Tag: second, Type: "Marauder", Player: 1},
	})
	all := tr.All()
	if len(all) != 2 || all[0].Tag != first || all[1].Tag != second {
		t.Fatalf("All() = %+v, want two distinct units", all)
	}
	if all[0].Died != 500 || all[1].Died != 0 {
		t.Fatalf("deaths applied to wrong unit: %+v", all)
	}
	if got := names(tr.AliveAt(300, 1)); !reflect.DeepEqual(got, []string{"Marine"}) {
		t.Fatalf("AliveAt(300) = %v", got)
	}
	if got := names(tr.AliveAt(700, 1)); !reflect.DeepEqual(got, []string{"Marauder"}) {
		t.Fatalf("AliveAt(700) = %v", got)
	}
}

func TestIsCosmeticUpgrade(t *testing.T) {
	for _, n := range []string{"SprayProtoss", "SprayZerg", "SprayTerran", "RewardDanceStalker", "GameHeartActive"} {
		if !IsCosmeticUpgrade(n) {
			t.Errorf("%s: want cosmetic", n)
		}
	}
	for _, n := range []string{"WarpGateResearch", "Charge", "zerglingmovementspeed", "Stimpack"} {
		if IsCosmeticUpgrade(n) {
			t.Errorf("%s: want not cosmetic", n)
		}
	}
}

func TestUnitData_DisruptorSupplyAndNewUpgrades(t *testing.T) {
	if u, _ := LookupUnit("Disruptor"); u.Supply != 3 {
		t.Errorf("Disruptor supply = %v, want 3", u.Supply)
	}
	for _, n := range []string{"Frenzy", "CycloneLockOnDamageUpgrade"} {
		if _, ok := UpgradeResearchSeconds(n); !ok {
			t.Errorf("%s: no research time", n)
		}
	}
}
