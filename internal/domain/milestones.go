package domain

import (
	"fmt"
	"sort"
	"strings"
)

// Milestone is a notable timing for a player. Keys: "townhall_2".."townhall_4"
// (loop construction of the 2nd..4th townhall started), "first:<Type>" (first
// non-worker, non-townhall unit or building of that type born, started or
// morphed into after loop 0), "upgrade:<Name>" (loop the upgrade completed)
// and "workers_22/44/66" (first PlayerStats with that many workers).
type Milestone struct {
	Player int
	Key    string
	Loop   Loop
}

var workerMilestones = []int{22, 44, 66}

func isCosmeticUpgrade(name string) bool { return strings.HasPrefix(name, "Reward") }

// Milestones returns every player's milestones ordered by player then loop.
func Milestones(r Replay, t *UnitTracker) []Milestone {
	if t == nil {
		t = NewUnitTracker(r.Events)
	}
	var out []Milestone
	for _, p := range r.Players {
		var ms []Milestone
		add := func(key string, l Loop) { ms = append(ms, Milestone{Player: p.ID, Key: key, Loop: l}) }

		// Townhalls: all() is ordered by Born; loop-0 ones are the starting bases.
		n := 0
		for _, u := range t.All() {
			if u.Player != p.ID {
				continue
			}
			if info, ok := LookupUnit(u.Type); !ok || info.Category != CategoryTownhall {
				continue
			}
			n++
			if n >= 2 && n <= 4 && u.Born > 0 {
				add(fmt.Sprintf("townhall_%d", n), u.Born)
			}
		}

		// First-of-type and upgrades, from the event stream.
		owner := map[int64]int{}
		seen := map[string]bool{}
		first := func(typ string, l Loop) {
			info, ok := LookupUnit(typ)
			if !ok || l == 0 || seen[info.Name] {
				return
			}
			if c := info.Category; c == CategoryIgnored || c == CategoryWorker || c == CategoryTownhall {
				return
			}
			seen[info.Name] = true
			add("first:"+info.Name, l)
		}
		upSeen := map[string]bool{}
		for _, e := range r.Events {
			switch e := e.(type) {
			case UnitInit:
				owner[e.Tag] = e.Player
				if e.Player == p.ID {
					first(e.Type, e.Loop)
				}
			case UnitBorn:
				owner[e.Tag] = e.Player
				if e.Player == p.ID {
					first(e.Type, e.Loop)
				}
			case UnitTypeChange:
				if owner[e.Tag] == p.ID {
					first(e.NewType, e.Loop)
				}
			case UpgradeDone:
				if e.Player == p.ID && !isCosmeticUpgrade(e.Name) && !upSeen[e.Name] {
					upSeen[e.Name] = true
					add("upgrade:"+e.Name, e.Loop)
				}
			}
		}

		// Worker counts.
		stats := statsFor(r, p.ID)
		for _, w := range workerMilestones {
			for _, s := range stats {
				if s.Workers >= w {
					add(fmt.Sprintf("workers_%d", w), s.Loop)
					break
				}
			}
		}
		sort.SliceStable(ms, func(i, j int) bool { return ms[i].Loop < ms[j].Loop })
		out = append(out, ms...)
	}
	return out
}
