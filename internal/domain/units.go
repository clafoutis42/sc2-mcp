package domain

import (
	"sort"
	"strings"
)

// Category groups units for build orders, timelines and signals.
type Category string

const (
	CategoryWorker     Category = "worker"
	CategoryArmy       Category = "army"
	CategoryStructure  Category = "structure"
	CategoryTownhall   Category = "townhall"
	CategoryProduction Category = "production"
	CategoryTech       Category = "tech"
	CategorySupply     Category = "supply"
	// CategoryIgnored marks transient or spawned units (larva, eggs,
	// cocoons, broodlings, interceptors, MULEs, creep tumors, beacons...)
	// that must not count as army, workers or buildings.
	CategoryIgnored Category = "ignored"
)

// UnitInfo is static data about a unit type. See unitdata.go for the
// meaning of costs and BuildSeconds on morphed units.
type UnitInfo struct {
	Name         string
	Race         Race
	Category     Category
	Minerals     int
	Gas          int
	Supply       float64
	BuildSeconds float64
	ProducedBy   []string
}

// LookupUnit returns the static data for a tracker unit type name. Mode
// variants (SiegeTankSieged, *Burrowed, *Flying, ...) resolve to their base
// unit. Unknown types return false; callers treat them as zero-cost army.
func LookupUnit(name string) (UnitInfo, bool) {
	if base, ok := unitAliases[name]; ok {
		name = base
	}
	u, ok := unitTable[name]
	return u, ok
}

// UpgradeResearchSeconds returns the research time of a tracker upgrade
// name in in-game seconds; false for unknown (e.g. cosmetic) upgrades.
func UpgradeResearchSeconds(name string) (float64, bool) {
	s, ok := upgradeSeconds[name]
	return s, ok
}

// cosmeticUpgradePrefixes name the tracker "upgrades" that are cosmetics,
// not research: sprays (SprayProtoss/Terran/Zerg), reward dances
// (RewardDance*) and the GameHeart observer marker (GameHeartActive). These
// are every cosmetic family seen in a 77-replay corpus (2026, builds
// 97425-98310).
var cosmeticUpgradePrefixes = []string{"Spray", "Reward", "GameHeart"}

// IsCosmeticUpgrade reports whether an upgrade name is a cosmetic, not
// research. Milestones, build orders, game state and every output drop them.
func IsCosmeticUpgrade(name string) bool {
	for _, p := range cosmeticUpgradePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// UnitState is a unit's lifecycle. Born is when it appeared (UnitBorn) or
// started construction (UnitInit); Done is when it completed; Died when it
// died. Done and Died are 0 when not (yet) happened; units present at game
// start have Born == Done == 0 with InProgress false, so use InProgress
// rather than Done == 0 to tell unfinished units apart.
type UnitState struct {
	Tag              int64
	Type             string
	Player           int
	Born, Done, Died Loop
	X, Y             int
	InProgress       bool
}

type typeAt struct {
	loop Loop
	typ  string
}

type trackedUnit struct {
	state UnitState
	done  bool     // completed (Done is meaningful even when 0)
	died  bool     // died (Died is meaningful)
	types []typeAt // type history, loop-ordered; types[0] is the initial type
}

// UnitTracker replays unit lifecycle events to answer "what existed when".
type UnitTracker struct {
	units []*trackedUnit // in order of first appearance
}

// NewUnitTracker builds a tracker from loop-ordered tracker events. Events
// for unknown tags and repeated births of a known tag are ignored.
func NewUnitTracker(events []Event) *UnitTracker {
	t := &UnitTracker{}
	byTag := map[int64]*trackedUnit{}
	add := func(tag int64, typ string, player int, l Loop, x, y int, done bool) {
		if _, ok := byTag[tag]; ok {
			return
		}
		tu := &trackedUnit{
			state: UnitState{Tag: tag, Type: typ, Player: player, Born: l, X: x, Y: y},
			done:  done,
			types: []typeAt{{l, typ}},
		}
		if done {
			tu.state.Done = l
		}
		byTag[tag] = tu
		t.units = append(t.units, tu)
	}
	for _, e := range events {
		switch e := e.(type) {
		case UnitBorn:
			add(e.Tag, e.Type, e.Player, e.Loop, e.X, e.Y, true)
		case UnitInit:
			add(e.Tag, e.Type, e.Player, e.Loop, e.X, e.Y, false)
		case UnitDone:
			if tu, ok := byTag[e.Tag]; ok && !tu.done && !tu.died {
				tu.done, tu.state.Done = true, e.Loop
			}
		case UnitTypeChange:
			if tu, ok := byTag[e.Tag]; ok && !tu.died {
				tu.types = append(tu.types, typeAt{e.Loop, e.NewType})
				tu.state.Type = e.NewType
			}
		case UnitDied:
			if tu, ok := byTag[e.Tag]; ok && !tu.died {
				tu.died, tu.state.Died = true, e.Loop
			}
		}
	}
	sort.SliceStable(t.units, func(i, j int) bool { return t.units[i].state.Born < t.units[j].state.Born })
	return t
}

// AliveAt returns the player's units existing at loop l (born at or before
// l, not dead by l), with the type they had at l. Units under construction
// are included with InProgress set.
func (t *UnitTracker) AliveAt(l Loop, player int) []UnitState {
	var out []UnitState
	for _, tu := range t.units {
		s := tu.state
		if s.Player != player || s.Born > l || (tu.died && s.Died <= l) {
			continue
		}
		for _, ta := range tu.types {
			if ta.loop > l {
				break
			}
			s.Type = ta.typ
		}
		s.InProgress = !tu.done || s.Done > l
		out = append(out, s)
	}
	return out
}

// All returns every unit's final state, ordered by Born. InProgress is set
// for units that never completed.
func (t *UnitTracker) All() []UnitState {
	out := make([]UnitState, len(t.units))
	for i, tu := range t.units {
		out[i] = tu.state
		out[i].InProgress = !tu.done
	}
	return out
}
