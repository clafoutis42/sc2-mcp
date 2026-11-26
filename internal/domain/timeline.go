package domain

import "sort"

// DefaultSampleEvery is the default timeline sampling interval (30s).
const DefaultSampleEvery Loop = 672

// EconomyPoint is an economy sample.
type EconomyPoint struct {
	Loop                  Loop
	Workers               int
	SupplyUsed, SupplyCap float64
	Minerals, Gas         int
	MineralRate, GasRate  int
	Bases                 int
}

// ArmyPoint is an army sample. ArmyMinerals/ArmyGas come from the latest
// PlayerStats; ArmySupply and Composition from the alive army units.
type ArmyPoint struct {
	Loop         Loop
	ArmySupply   float64
	ArmyMinerals int
	ArmyGas      int
	Composition  map[string]int
}

// statsIndex returns a player's PlayerStats in loop order.
func statsFor(r Replay, player int) []PlayerStats {
	var out []PlayerStats
	for _, e := range r.Events {
		if s, ok := e.(PlayerStats); ok && s.Player == player {
			out = append(out, s)
		}
	}
	return out
}

// latestStats returns the last stats at or before l.
func latestStats(stats []PlayerStats, l Loop) (PlayerStats, bool) {
	i := sort.Search(len(stats), func(i int) bool { return stats[i].Loop > l })
	if i == 0 {
		return PlayerStats{}, false
	}
	return stats[i-1], true
}

func sampleLoops(r Replay, every Loop) []Loop {
	if every <= 0 {
		every = DefaultSampleEvery
	}
	var out []Loop
	for l := Loop(0); l <= r.Duration; l += every {
		out = append(out, l)
	}
	return out
}

// EconomyTimeline samples the player's economy every `every` loops
// (default 30s) from loop 0 through the replay duration.
func EconomyTimeline(r Replay, t *UnitTracker, player int, every Loop) []EconomyPoint {
	stats := statsFor(r, player)
	var out []EconomyPoint
	for _, l := range sampleLoops(r, every) {
		p := EconomyPoint{Loop: l}
		if s, ok := latestStats(stats, l); ok {
			p.Workers, p.SupplyUsed, p.SupplyCap = s.Workers, s.FoodUsed, s.FoodMade
			p.Minerals, p.Gas, p.MineralRate, p.GasRate = s.Minerals, s.Gas, s.MineralRate, s.GasRate
		}
		if t != nil {
			for _, u := range t.AliveAt(l, player) {
				if info, ok := LookupUnit(u.Type); ok && info.Category == CategoryTownhall && !u.InProgress {
					p.Bases++
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// ArmyTimeline samples the player's army every `every` loops (default 30s).
func ArmyTimeline(r Replay, t *UnitTracker, player int, every Loop) []ArmyPoint {
	stats := statsFor(r, player)
	var out []ArmyPoint
	for _, l := range sampleLoops(r, every) {
		p := ArmyPoint{Loop: l, Composition: map[string]int{}}
		if s, ok := latestStats(stats, l); ok {
			p.ArmyMinerals, p.ArmyGas = s.ArmyMinerals, s.ArmyGas
		}
		if t != nil {
			for _, u := range t.AliveAt(l, player) {
				info, ok := LookupUnit(u.Type)
				if !ok || info.Category != CategoryArmy || u.InProgress {
					continue
				}
				p.Composition[info.Name]++
				p.ArmySupply += info.Supply
			}
		}
		out = append(out, p)
	}
	return out
}
