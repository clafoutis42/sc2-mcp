package domain

import "testing"

func milestoneMap(ms []Milestone, player int) map[string]Loop {
	out := map[string]Loop{}
	for _, m := range ms {
		if m.Player == player {
			out[m.Key] = m.Loop
		}
	}
	return out
}

func TestMilestones_TownhallsAndWorkers(t *testing.T) {
	ev := []Event{
		UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1},
		UnitInit{Loop: secs(100), Tag: 2, Type: "Nexus", Player: 1},
		UnitInit{Loop: secs(200), Tag: 3, Type: "Nexus", Player: 1},
		UnitInit{Loop: secs(50), Tag: 4, Type: "Gateway", Player: 1},
		UnitBorn{Loop: secs(150), Tag: 5, Type: "Zealot", Player: 1},
		UnitBorn{Loop: secs(160), Tag: 6, Type: "Zealot", Player: 1},
		UnitBorn{Loop: secs(30), Tag: 7, Type: "Probe", Player: 1},
		UpgradeDone{Loop: secs(300), Player: 1, Name: "Charge"},
		UpgradeDone{Loop: 0, Player: 1, Name: "RewardDanceProtoss"},
		UpgradeDone{Loop: 0, Player: 1, Name: "GameHeartActive"},
		UpgradeDone{Loop: 0, Player: 1, Name: "SprayProtoss"},
		PlayerStats{Loop: 0, Player: 1, Workers: 12},
		PlayerStats{Loop: 224, Player: 1, Workers: 21},
		PlayerStats{Loop: 448, Player: 1, Workers: 22},
		PlayerStats{Loop: 672, Player: 1, Workers: 30},
	}
	r := Replay{Duration: secs(400), Events: ev, Players: []Player{{ID: 1}}}
	m := milestoneMap(Milestones(r, NewUnitTracker(ev)), 1)
	want := map[string]Loop{
		"townhall_2": secs(100), "townhall_3": secs(200),
		"first:Gateway": secs(50), "first:Zealot": secs(150),
		"upgrade:Charge": secs(300), "workers_22": 448,
	}
	for k, v := range want {
		if got, ok := m[k]; !ok || got != v {
			t.Errorf("%s = %d (present=%v), want %d", k, got, ok, v)
		}
	}
	for _, k := range []string{"townhall_4", "workers_44", "first:Probe", "first:Nexus", "upgrade:RewardDanceProtoss", "upgrade:GameHeartActive", "upgrade:SprayProtoss"} {
		if _, ok := m[k]; ok {
			t.Errorf("unexpected milestone %s", k)
		}
	}
}
