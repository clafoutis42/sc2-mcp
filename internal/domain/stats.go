package domain

import (
	"math"
	"sort"
)

// Snapshot is a player's economy/army state at a whole game minute.
// Bank is minerals+gas; ArmyValue is the minerals+gas of the active army.
type Snapshot struct {
	Player                int
	Minute                int
	Workers               int
	SupplyUsed, SupplyCap float64
	Bank                  float64
	MineralRate, GasRate  float64
	ArmySupply            float64
	ArmyValue             int
}

const snapshotEvery Loop = 1344 // 60s

// Snapshots samples every player at minutes 0..floor(duration), built on
// EconomyTimeline and ArmyTimeline. Rows are ordered by player, then minute.
func Snapshots(r Replay, t *UnitTracker) []Snapshot {
	if t == nil {
		t = NewUnitTracker(r.Events)
	}
	var out []Snapshot
	for _, p := range r.Players {
		eco := EconomyTimeline(r, t, p.ID, snapshotEvery)
		army := ArmyTimeline(r, t, p.ID, snapshotEvery)
		for i, e := range eco {
			s := Snapshot{
				Player: p.ID, Minute: i, Workers: e.Workers,
				SupplyUsed: e.SupplyUsed, SupplyCap: e.SupplyCap,
				Bank:        float64(e.Minerals + e.Gas),
				MineralRate: float64(e.MineralRate), GasRate: float64(e.GasRate),
			}
			if i < len(army) {
				s.ArmySupply = army[i].ArmySupply
				s.ArmyValue = army[i].ArmyMinerals + army[i].ArmyGas
			}
			out = append(out, s)
		}
	}
	return out
}

// Summary is a descriptive statistics summary of a sample.
type Summary struct {
	Count                            int
	Mean, Median, P25, P75, Min, Max float64
}

// Describe summarizes vals using linearly interpolated percentiles. An
// empty input yields the zero Summary.
func Describe(vals []float64) Summary {
	if len(vals) == 0 {
		return Summary{}
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	sum := 0.0
	for _, v := range s {
		sum += v
	}
	return Summary{
		Count: len(s), Mean: sum / float64(len(s)),
		Median: percentile(s, 0.5), P25: percentile(s, 0.25), P75: percentile(s, 0.75),
		Min: s[0], Max: s[len(s)-1],
	}
}

// percentile of an ascending, non-empty slice (linear interpolation).
func percentile(s []float64, p float64) float64 {
	pos := p * float64(len(s)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}
