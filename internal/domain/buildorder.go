package domain

import "sort"

// BuildStep is one entry of a build order.
type BuildStep struct {
	Loop        Loop
	Supply      int
	Kind        string // "structure", "unit", "upgrade", "morph"
	Name        string
	Approximate bool
}

// BuildOrderOpts selects what BuildOrder reports. Until == 0 means to the end.
type BuildOrderOpts struct {
	Player         int
	Until          Loop
	IncludeUnits   bool
	IncludeWorkers bool
}

func isBuildingCategory(c Category) bool {
	switch c {
	case CategoryStructure, CategoryTownhall, CategoryProduction, CategoryTech:
		return true
	}
	return false
}

// isBuilding reports whether the type is a constructible building. Supply
// buildings (Pylon, SupplyDepot) share CategorySupply with Overlords, so they
// are told apart by not being produced by a larva.
func isBuilding(info UnitInfo) bool {
	if isBuildingCategory(info.Category) {
		return true
	}
	if info.Category != CategorySupply {
		return false
	}
	for _, p := range info.ProducedBy {
		if p == "Larva" {
			return false
		}
	}
	return true
}

// BuildOrder lists the player's structures (at construction start), units
// (trained: born minus build time, approximate; warped in: warp start,
// exact), upgrades (done minus research time,
// approximate) and structure/unit morphs, in loop order. Units present at
// loop 0 are excluded. Zerg larva units appear as a new UnitBorn (the larva
// tag only changes Larva->Egg->Larva), so they need no special handling.
func BuildOrder(r Replay, t *UnitTracker, o BuildOrderOpts) []BuildStep {
	stats := statsFor(r, o.Player)
	supplyAt := func(l Loop) int {
		if s, ok := latestStats(stats, l); ok {
			return int(s.FoodUsed)
		}
		return 0
	}
	var steps []BuildStep
	add := func(l Loop, kind, name string, approx bool) {
		if l < 0 {
			l = 0
		}
		if o.Until > 0 && l > o.Until {
			return
		}
		steps = append(steps, BuildStep{Loop: l, Supply: supplyAt(l), Kind: kind, Name: name, Approximate: approx})
	}

	owner := map[int64]int{}
	cur := map[int64]string{} // current base unit name per tag
	for _, e := range r.Events {
		switch e := e.(type) {
		case UnitInit:
			owner[e.Tag] = e.Player
			if e.Player != o.Player {
				continue
			}
			if info, ok := LookupUnit(e.Type); ok {
				cur[e.Tag] = info.Name
				switch {
				case isBuilding(info):
					add(e.Loop, "structure", info.Name, false)
				case info.Category == CategoryArmy && o.IncludeUnits:
					// A warp-in (WarpGate or Nexus warp): the tracker
					// sends UnitInit at the warp start and UnitDone on
					// arrival, never UnitBorn, so the start is exact.
					add(e.Loop, "unit", info.Name, false)
				}
			}
		case UnitBorn:
			owner[e.Tag] = e.Player
			info, ok := LookupUnit(e.Type)
			if e.Player != o.Player || !ok {
				continue
			}
			cur[e.Tag] = info.Name
			if e.Loop == 0 {
				continue
			}
			switch {
			case isBuilding(info):
				add(e.Loop, "structure", info.Name, false)
			case info.Category == CategoryWorker && o.IncludeWorkers,
				(info.Category == CategoryArmy || info.Category == CategorySupply) && o.IncludeUnits:
				add(e.Loop-LoopFromSeconds(info.BuildSeconds), "unit", info.Name, true)
			}
		case UnitTypeChange:
			if owner[e.Tag] != o.Player {
				continue
			}
			prev := cur[e.Tag]
			info, ok := LookupUnit(e.NewType)
			if !ok || info.Category == CategoryIgnored || info.Name == prev {
				continue
			}
			cur[e.Tag] = info.Name
			if prev == "" || e.Loop == 0 {
				continue
			}
			if isBuilding(info) || info.Category == CategoryArmy && o.IncludeUnits {
				add(e.Loop, "morph", info.Name, false)
			}
		case UpgradeDone:
			if e.Player != o.Player || IsCosmeticUpgrade(e.Name) {
				continue
			}
			if secs, ok := UpgradeResearchSeconds(e.Name); ok {
				add(e.Loop-LoopFromSeconds(secs), "upgrade", e.Name, true)
			}
		}
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].Loop < steps[j].Loop })
	return steps
}
