package domain

import (
	"fmt"
	"math"
	"sort"
)

// SignalKind names a factual observation about a player's game.
type SignalKind string

const (
	SignalSupplyBlocked         SignalKind = "supply_blocked"
	SignalBankHigh              SignalKind = "bank_high"
	SignalWorkerGap             SignalKind = "worker_gap"
	SignalProductionIdle        SignalKind = "production_idle"
	SignalUnitsLostWithoutTrade SignalKind = "units_lost_without_trade"
	SignalMules                 SignalKind = "mules"
)

// Signal is a fact (a time window and a magnitude), never advice.
// Magnitude units depend on Kind: seconds (supply_blocked, worker_gap,
// production_idle), peak bank (bank_high), lost minerals+gas
// (units_lost_without_trade), 1 per MULE (mules).
type Signal struct {
	Kind       SignalKind
	Player     int
	Start, End Loop
	Magnitude  float64
	Detail     string
}

// SignalConfig holds the signal thresholds.
type SignalConfig struct {
	BankThreshold    int     // minerals+gas above which the bank is "high"
	BankMinSeconds   float64 // minimum duration of a high bank
	WorkerGapSeconds float64 // minimum time with no worker in production
	WorkerCap        int     // no worker gaps reported at or above this many workers
	IdleMinSeconds   float64 // minimum idle production time per minute
	BadTradeRatio    float64 // own loss >= ratio x opponents' loss
	BadTradeMinValue int     // minimum own loss (minerals+gas)
}

// DefaultSignalConfig returns the default thresholds.
func DefaultSignalConfig() SignalConfig {
	return SignalConfig{BankThreshold: 800, BankMinSeconds: 20, WorkerGapSeconds: 12, WorkerCap: 70,
		IdleMinSeconds: 30, BadTradeRatio: 2.5, BadTradeMinValue: 300}
}

// Signals computes the player's signals, ordered by Start. Chrono boost and
// larva injects are not in tracker events and are never produced. A nil
// tracker is built from r.Events.
func Signals(r Replay, t *UnitTracker, player int, c SignalConfig) []Signal {
	if t == nil {
		t = NewUnitTracker(r.Events)
	}
	stats := statsFor(r, player)
	var out []Signal
	blocked := supplyBlocks(r, stats, player)
	out = append(out, blocked...)
	out = append(out, bankHigh(r, stats, player, c)...)
	out = append(out, workerGaps(t, player, blocked, c)...)
	out = append(out, productionIdle(r, t, player, c)...)
	out = append(out, badTrades(r, t, player, c)...)
	out = append(out, mules(t, player)...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// statRuns returns [start, end) index ranges of consecutive stats matching f.
func statRuns(stats []PlayerStats, f func(PlayerStats) bool) [][2]int {
	var runs [][2]int
	for i := 0; i < len(stats); i++ {
		if !f(stats[i]) {
			continue
		}
		j := i
		for j < len(stats) && f(stats[j]) {
			j++
		}
		runs = append(runs, [2]int{i, j})
		i = j
	}
	return runs
}

// runEnd is the loop of the first sample after a run, or the game end.
func runEnd(r Replay, stats []PlayerStats, end int) Loop {
	if end < len(stats) {
		return stats[end].Loop
	}
	last := stats[len(stats)-1].Loop
	if r.Duration > last {
		return r.Duration
	}
	return last
}

func supplyBlocks(r Replay, stats []PlayerStats, player int) []Signal {
	var out []Signal
	for _, run := range statRuns(stats, func(s PlayerStats) bool { return s.FoodMade > 0 && s.FoodUsed >= s.FoodMade && s.FoodMade < 200 }) {
		s := stats[run[0]]
		end := runEnd(r, stats, run[1])
		out = append(out, Signal{Kind: SignalSupplyBlocked, Player: player, Start: s.Loop, End: end,
			Magnitude: (end - s.Loop).Seconds(),
			Detail:    fmt.Sprintf("supply %g/%g from %s to %s", s.FoodUsed, s.FoodMade, s.Loop.Clock(), end.Clock())})
	}
	return out
}

func bankHigh(r Replay, stats []PlayerStats, player int, c SignalConfig) []Signal {
	var out []Signal
	for _, run := range statRuns(stats, func(s PlayerStats) bool { return s.Minerals+s.Gas > c.BankThreshold }) {
		start, end := stats[run[0]].Loop, runEnd(r, stats, run[1])
		if (end - start).Seconds() < c.BankMinSeconds {
			continue
		}
		peak := stats[run[0]]
		for _, s := range stats[run[0]:run[1]] {
			if s.Minerals+s.Gas > peak.Minerals+peak.Gas {
				peak = s
			}
		}
		out = append(out, Signal{Kind: SignalBankHigh, Player: player, Start: start, End: end,
			Magnitude: float64(peak.Minerals + peak.Gas),
			Detail: fmt.Sprintf("bank above %d for %.0fs, peak %d (%d minerals, %d gas) at %s",
				c.BankThreshold, (end - start).Seconds(), peak.Minerals+peak.Gas, peak.Minerals, peak.Gas, peak.Loop.Clock())})
	}
	return out
}

// workerGaps reports windows with no worker in production: from a worker's
// birth to the start of the next worker's production (its birth minus build
// time), starting at the first worker born after loop 0. Supply-blocked
// time is subtracted; the rest must reach WorkerGapSeconds, with fewer than
// WorkerCap workers alive at the window start.
func workerGaps(t *UnitTracker, player int, blocked []Signal, c SignalConfig) []Signal {
	var births []UnitState
	for _, u := range t.All() {
		if info, ok := LookupUnit(u.Type); ok && u.Player == player && u.Born > 0 && !u.InProgress && info.Category == CategoryWorker {
			births = append(births, u)
		}
	}
	var out []Signal
	for i := 1; i < len(births); i++ {
		info, _ := LookupUnit(births[i].Type)
		start, end := births[i-1].Born, births[i].Born-LoopFromSeconds(info.BuildSeconds)
		if end <= start {
			continue
		}
		secs := (end - start).Seconds()
		for _, b := range blocked {
			if lo, hi := max(start, b.Start), min(end, b.End); hi > lo {
				secs -= (hi - lo).Seconds()
			}
		}
		if secs < c.WorkerGapSeconds {
			continue
		}
		workers := 0
		for _, u := range t.AliveAt(start, player) {
			if wi, ok := LookupUnit(u.Type); ok && wi.Category == CategoryWorker && !u.InProgress {
				workers++
			}
		}
		if workers >= c.WorkerCap {
			continue
		}
		out = append(out, Signal{Kind: SignalWorkerGap, Player: player, Start: start, End: end, Magnitude: secs,
			Detail: fmt.Sprintf("no worker in production from %s to %s (%.0fs not supply blocked), %d workers alive",
				start.Clock(), end.Clock(), secs, workers)})
	}
	return out
}

// producerTypes are the production structures that train units, i.e. those
// some unit lists in ProducedBy (so add-ons are excluded). WarpGate is
// excluded: warp-ins are not attributable to a gate.
var producerTypes = func() map[string]bool {
	out := map[string]bool{}
	for _, u := range unitTable {
		if u.Category == CategoryIgnored {
			continue
		}
		for _, p := range u.ProducedBy {
			if pi, ok := unitTable[p]; ok && pi.Category == CategoryProduction && p != "WarpGate" && pi.Race != RaceZerg {
				out[p] = true
			}
		}
	}
	return out
}()

// productionIdle compares, per production structure type and game minute,
// the completed structures' capacity (structure-seconds, sampled every
// second) with busy time (build time of the units they can produce,
// placed before each unit's birth). Approximation: add-ons, chrono boost,
// queueing and warp-ins are not modeled. Zerg is skipped (larva-based).
func productionIdle(r Replay, t *UnitTracker, player int, c SignalConfig) []Signal {
	for _, p := range r.Players {
		if p.ID == player && p.Race == RaceZerg {
			return nil
		}
	}
	type interval struct{ lo, hi float64 }
	busy := map[string][]interval{}
	for _, u := range t.All() {
		info, ok := LookupUnit(u.Type)
		if !ok || u.Player != player || u.Born == 0 || u.InProgress || isBuilding(info) || info.Category == CategoryIgnored {
			continue
		}
		for _, p := range info.ProducedBy {
			if producerTypes[p] {
				b := u.Born.Seconds()
				busy[p] = append(busy[p], interval{b - info.BuildSeconds, b})
			}
		}
	}

	dur := r.Duration.Seconds()
	minutes := int(math.Ceil(dur / 60))
	capacity := make([]map[string]float64, minutes)
	for m := range capacity {
		capacity[m] = map[string]float64{}
	}
	for s := 0; float64(s) < dur; s++ {
		for _, u := range t.AliveAt(LoopFromSeconds(float64(s)), player) {
			if info, ok := LookupUnit(u.Type); ok && producerTypes[info.Name] && !u.InProgress {
				capacity[s/60][info.Name]++
			}
		}
	}

	var out []Signal
	for m, caps := range capacity {
		lo, hi := float64(m*60), math.Min(float64(m*60+60), dur)
		names := make([]string, 0, len(caps))
		for n := range caps {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			used := 0.0
			for _, iv := range busy[name] {
				if a, b := math.Max(lo, iv.lo), math.Min(hi, iv.hi); b > a {
					used += b - a
				}
			}
			idle := caps[name] - used
			if idle < c.IdleMinSeconds {
				continue
			}
			start, end := LoopFromSeconds(lo), min(LoopFromSeconds(hi), r.Duration)
			out = append(out, Signal{Kind: SignalProductionIdle, Player: player, Start: start, End: end, Magnitude: idle,
				Detail: fmt.Sprintf("%s: %.0f structure-seconds available, %.0fs busy, %.0fs idle from %s to %s (approximation from unit birth times)",
					name, caps[name], used, idle, start.Clock(), end.Clock())})
		}
	}
	return out
}

func badTrades(r Replay, t *UnitTracker, player int, c SignalConfig) []Signal {
	team := map[int]int{}
	for _, p := range r.Players {
		team[p.ID] = p.Team
	}
	ally := func(p int) bool { return p == player || team[p] != 0 && team[p] == team[player] }
	var out []Signal
	for _, e := range Engagements(r, t) {
		var mine *Loss
		theirs := 0
		for i, l := range e.Losses {
			switch {
			case l.Player == player:
				mine = &e.Losses[i]
			case !ally(l.Player):
				theirs += l.Minerals + l.Gas
			}
		}
		if mine == nil {
			continue
		}
		lost := mine.Minerals + mine.Gas
		if lost < c.BadTradeMinValue || float64(lost) < c.BadTradeRatio*float64(theirs) {
			continue
		}
		out = append(out, Signal{Kind: SignalUnitsLostWithoutTrade, Player: player, Start: e.Start, End: e.End,
			Magnitude: float64(lost),
			Detail: fmt.Sprintf("lost %d (%d minerals, %d gas, %g supply) vs %d lost by opponents at (%d,%d) from %s to %s",
				lost, mine.Minerals, mine.Gas, mine.Supply, theirs, e.X, e.Y, e.Start.Clock(), e.End.Clock())})
	}
	return out
}

func mules(t *UnitTracker, player int) []Signal {
	var out []Signal
	for _, u := range t.All() {
		if u.Player != player || u.Type != "MULE" {
			continue
		}
		end := u.Born
		if u.Died > u.Born {
			end = u.Died
		}
		out = append(out, Signal{Kind: SignalMules, Player: player, Start: u.Born, End: end, Magnitude: 1,
			Detail: fmt.Sprintf("MULE called down at %s", u.Born.Clock())})
	}
	return out
}
