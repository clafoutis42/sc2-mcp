package domain

import (
	"fmt"
	"sort"
)

// PlayerState is one player's state at a loop. Workers, supply, bank and
// Minerals/Gas come from the latest PlayerStats at or before the loop;
// Bases, Army, Structures, InProgress and UpgradesDone from unit/upgrade
// events. Army and Structures count completed units; InProgress lists
// (sorted, with repeats) buildings still under construction.
type PlayerState struct {
	Player                int
	SupplyUsed, SupplyCap float64
	Workers               int
	Minerals, Gas         int
	Bases                 int
	Army                  map[string]int
	Structures            map[string]int
	InProgress            []string
	UpgradesDone          []string
}

// NotableEvent is a recent happening shown alongside a GameState. Player is
// 0 for engagements that involve several players.
type NotableEvent struct {
	Loop   Loop
	Player int
	Kind   string // "engagement", "expansion", "tech_started", "upgrade_done", "structure_lost"
	Text   string
}

// GameState is the game at a loop. Clamped is set when the requested time
// was outside [0, duration] and Loop is the clamped value.
type GameState struct {
	Loop    Loop
	Clamped bool
	Players []PlayerState
	Recent  []NotableEvent
}

// ClampLoop clamps l to [0, duration] and reports whether it was changed.
func ClampLoop(l, duration Loop) (Loop, bool) {
	switch {
	case l < 0:
		return 0, true
	case l > duration:
		return duration, true
	}
	return l, false
}

// StateAt reconstructs the game at `at` (clamped to [0, duration]). Recent
// lists notable events in [at-window, at]: engagements (from eng, by end
// loop), townhall starts (expansion), tech/production structure starts
// (tech_started), upgrade completions and completed structures lost.
// Cosmetic upgrades are omitted. A nil tracker is built from r.Events.
func StateAt(r Replay, t *UnitTracker, eng []Engagement, at Loop, window Loop) GameState {
	if t == nil {
		t = NewUnitTracker(r.Events)
	}
	at, clamped := ClampLoop(at, r.Duration)
	gs := GameState{Loop: at, Clamped: clamped}
	from := at - window

	for _, p := range r.Players {
		ps := PlayerState{Player: p.ID, Army: map[string]int{}, Structures: map[string]int{}}
		if s, ok := latestStats(statsFor(r, p.ID), at); ok {
			ps.SupplyUsed, ps.SupplyCap = s.FoodUsed, s.FoodMade
			ps.Workers, ps.Minerals, ps.Gas = s.Workers, s.Minerals, s.Gas
		}
		for _, u := range t.AliveAt(at, p.ID) {
			info, ok := LookupUnit(u.Type)
			if !ok {
				continue // unknown types are not reported
			}
			switch {
			case info.Category == CategoryIgnored:
			case isBuilding(info):
				if u.InProgress {
					ps.InProgress = append(ps.InProgress, info.Name)
					continue
				}
				ps.Structures[info.Name]++
				if info.Category == CategoryTownhall {
					ps.Bases++
				}
			case info.Category == CategoryArmy && !u.InProgress:
				ps.Army[info.Name]++
			}
		}
		sort.Strings(ps.InProgress)
		for _, e := range r.Events {
			if e.At() > at {
				break
			}
			if u, ok := e.(UpgradeDone); ok && u.Player == p.ID && !IsCosmeticUpgrade(u.Name) {
				ps.UpgradesDone = append(ps.UpgradesDone, u.Name)
			}
		}
		gs.Players = append(gs.Players, ps)
	}

	in := func(l Loop) bool { return l >= from && l <= at }
	for _, e := range eng {
		if in(e.End) {
			gs.Recent = append(gs.Recent, NotableEvent{
				Loop: e.End, Kind: "engagement",
				Text: fmt.Sprintf("fight at (%d,%d) lasting %ds, players %v", e.X, e.Y, int((e.End - e.Start).Seconds()), e.Players),
			})
		}
	}
	for _, u := range t.All() {
		info, ok := LookupUnit(u.Type)
		if !ok {
			continue
		}
		if u.Born > 0 && in(u.Born) && isBuilding(info) {
			switch info.Category {
			case CategoryTownhall:
				gs.Recent = append(gs.Recent, NotableEvent{Loop: u.Born, Player: u.Player, Kind: "expansion", Text: "started " + info.Name})
			case CategoryTech, CategoryProduction:
				gs.Recent = append(gs.Recent, NotableEvent{Loop: u.Born, Player: u.Player, Kind: "tech_started", Text: "started " + info.Name})
			}
		}
		// Lost: died while complete (done before dying).
		if u.Died > 0 && in(u.Died) && isBuilding(info) && !u.InProgress && u.Done < u.Died {
			gs.Recent = append(gs.Recent, NotableEvent{Loop: u.Died, Player: u.Player, Kind: "structure_lost", Text: "lost " + info.Name})
		}
	}
	for _, e := range r.Events {
		if u, ok := e.(UpgradeDone); ok && in(u.Loop) && !IsCosmeticUpgrade(u.Name) {
			gs.Recent = append(gs.Recent, NotableEvent{Loop: u.Loop, Player: u.Player, Kind: "upgrade_done", Text: u.Name + " finished"})
		}
	}
	sort.SliceStable(gs.Recent, func(i, j int) bool { return gs.Recent[i].Loop < gs.Recent[j].Loop })
	return gs
}

// EventFilter selects tracker events and chat. Kinds are "unit_born",
// "unit_died", "unit_init", "upgrade" and "chat" (empty = all); Players
// matches the owning/sending player; UnitTypes matches unit names and, when
// set, excludes rows without a unit (upgrades, chat). A zero To means "to the
// end". From/To are clamped to [0, duration].
type EventFilter struct {
	From, To  Loop
	Kinds     []string
	Players   []int
	UnitTypes []string
}

// EventRow is one filtered event. Unit is the unit type (empty for upgrades
// and chat); Detail is the chat text, upgrade name or a short description.
type EventRow struct {
	Loop   Loop
	Kind   string
	Player int
	Unit   string
	Detail string
}

// FilterEvents returns the matching rows in loop order.
func FilterEvents(r Replay, t *UnitTracker, f EventFilter) []EventRow {
	if f.To == 0 {
		f.To = r.Duration
	}
	f.From, _ = ClampLoop(f.From, r.Duration)
	f.To, _ = ClampLoop(f.To, r.Duration)

	set := func(ss []string) map[string]bool {
		if len(ss) == 0 {
			return nil
		}
		m := map[string]bool{}
		for _, s := range ss {
			m[s] = true
		}
		return m
	}
	kinds, types := set(f.Kinds), set(f.UnitTypes)
	players := map[int]bool{}
	for _, p := range f.Players {
		players[p] = true
	}
	keep := func(row EventRow) bool {
		return row.Loop >= f.From && row.Loop <= f.To &&
			(kinds == nil || kinds[row.Kind]) &&
			(len(players) == 0 || players[row.Player]) &&
			(types == nil || types[row.Unit])
	}

	type unitRef struct {
		typ    string
		player int
	}
	refs := map[int64]unitRef{}
	var rows []EventRow
	add := func(row EventRow) {
		if keep(row) {
			rows = append(rows, row)
		}
	}
	for _, e := range r.Events {
		switch e := e.(type) {
		case UnitInit:
			refs[e.Tag] = unitRef{e.Type, e.Player}
			add(EventRow{Loop: e.Loop, Kind: "unit_init", Player: e.Player, Unit: e.Type, Detail: fmt.Sprintf("at (%d,%d)", e.X, e.Y)})
		case UnitBorn:
			refs[e.Tag] = unitRef{e.Type, e.Player}
			add(EventRow{Loop: e.Loop, Kind: "unit_born", Player: e.Player, Unit: e.Type, Detail: fmt.Sprintf("at (%d,%d)", e.X, e.Y)})
		case UnitTypeChange:
			if ref, ok := refs[e.Tag]; ok {
				ref.typ = e.NewType
				refs[e.Tag] = ref
			}
		case UnitDied:
			ref := refs[e.Tag]
			d := fmt.Sprintf("at (%d,%d)", e.X, e.Y)
			if e.KillerPlayer != 0 {
				d += fmt.Sprintf(", killed by player %d", e.KillerPlayer)
			}
			add(EventRow{Loop: e.Loop, Kind: "unit_died", Player: ref.player, Unit: ref.typ, Detail: d})
		case UpgradeDone:
			add(EventRow{Loop: e.Loop, Kind: "upgrade", Player: e.Player, Detail: e.Name})
		}
	}
	for _, c := range r.Chat {
		add(EventRow{Loop: c.Loop, Kind: "chat", Player: c.Player, Detail: c.Text})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Loop < rows[j].Loop })
	return rows
}
