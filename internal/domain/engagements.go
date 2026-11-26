package domain

import (
	"math"
	"sort"
)

// Engagement clustering parameters.
const (
	engagementMaxGap      Loop    = 224 // 10s between consecutive deaths
	engagementMaxDistance float64 = 20  // map units from the cluster centroid
	engagementMinValue    int     = 200 // minerals+gas lost, all players
	nearBaseDistance      float64 = 25  // centroid to townhall

	// Templar merging into an Archon die with no killer; the Archon
	// appears (UnitInit) ~8.6s before. Match it within this window.
	archonBefore Loop = 336 // 15s
	archonAfter  Loop = 45  // 2s
)

// Loss is what one player lost in an engagement. Minerals/Gas/Supply are
// totals over the lost units (morph costs included, see unitdata.go).
type Loss struct {
	Player        int
	Units         map[string]int
	Minerals, Gas int
	Supply        float64
}

// Engagement is a cluster of unit deaths close in time and space.
// X, Y is the centroid of the deaths; NearBaseOf is the owner of the
// nearest townhall within 25 units of it (0 = none). Losses are ordered by
// player.
type Engagement struct {
	Start, End Loop
	X, Y       int
	NearBaseOf int
	Players    []int
	Losses     []Loss
}

type death struct {
	loop   Loop
	x, y   int
	owner  int
	killer int
	name   string
	info   UnitInfo
}

// Engagements clusters the deaths of players' units (ignored units,
// neutral units, buildings that died under construction and templar that
// merged into an Archon excluded): a
// death joins the current cluster when it is within 10s of the cluster's
// last death and within 20 map units of its centroid, otherwise it starts
// a new cluster. Clusters with less than 200 minerals+gas lost are dropped.
// A nil tracker is built from r.Events.
func Engagements(r Replay, t *UnitTracker) []Engagement {
	if t == nil {
		t = NewUnitTracker(r.Events)
	}
	deaths := playerDeaths(r, t)

	var out []Engagement
	var cur []death
	var sx, sy float64
	flush := func() {
		if e, ok := makeEngagement(r, t, cur); ok {
			out = append(out, e)
		}
		cur, sx, sy = nil, 0, 0
	}
	for _, d := range deaths {
		if len(cur) > 0 {
			n := float64(len(cur))
			dist := math.Hypot(float64(d.x)-sx/n, float64(d.y)-sy/n)
			if d.loop-cur[len(cur)-1].loop > engagementMaxGap || dist > engagementMaxDistance {
				flush()
			}
		}
		cur = append(cur, d)
		sx, sy = sx+float64(d.x), sy+float64(d.y)
	}
	flush()
	return out
}

func playerDeaths(r Replay, t *UnitTracker) []death {
	isPlayer := map[int]bool{}
	for _, p := range r.Players {
		isPlayer[p.ID] = true
	}
	states := map[int64]UnitState{}
	for _, s := range t.All() {
		states[s.Tag] = s
	}
	archons := map[int][]archonSlot{} // per player, Born-ordered
	for _, s := range t.All() {
		if s.Type == "Archon" {
			archons[s.Player] = append(archons[s.Player], archonSlot{born: s.Born, left: 2})
		}
	}
	var out []death
	for _, e := range r.Events {
		d, ok := e.(UnitDied)
		if !ok {
			continue
		}
		s, ok := states[d.Tag]
		if !ok || s.Died != d.Loop || !isPlayer[s.Player] {
			continue
		}
		info, known := LookupUnit(s.Type)
		if !known {
			info = UnitInfo{Name: s.Type, Category: CategoryArmy}
		}
		if info.Category == CategoryIgnored || s.InProgress && isBuilding(info) {
			continue
		}
		if d.KillerPlayer == 0 && (info.Name == "HighTemplar" || info.Name == "DarkTemplar") &&
			mergedIntoArchon(archons[s.Player], d.Loop) {
			continue
		}
		out = append(out, death{loop: d.Loop, x: d.X, y: d.Y, owner: s.Player, killer: d.KillerPlayer, name: info.Name, info: info})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].loop < out[j].loop })
	return out
}

type archonSlot struct {
	born Loop
	left int // templar this Archon can still account for
}

// mergedIntoArchon consumes one templar slot of an Archon that appeared
// within [l-archonBefore, l+archonAfter], reporting whether one was found.
func mergedIntoArchon(slots []archonSlot, l Loop) bool {
	for i := range slots {
		a := &slots[i]
		if a.left > 0 && a.born >= l-archonBefore && a.born <= l+archonAfter {
			a.left--
			return true
		}
	}
	return false
}

func makeEngagement(r Replay, t *UnitTracker, ds []death) (Engagement, bool) {
	if len(ds) == 0 {
		return Engagement{}, false
	}
	isPlayer := map[int]bool{}
	for _, p := range r.Players {
		isPlayer[p.ID] = true
	}
	losses := map[int]*Loss{}
	players := map[int]bool{}
	value := 0
	var sx, sy float64
	for _, d := range ds {
		l := losses[d.owner]
		if l == nil {
			l = &Loss{Player: d.owner, Units: map[string]int{}}
			losses[d.owner] = l
		}
		l.Units[d.name]++
		l.Minerals += d.info.Minerals
		l.Gas += d.info.Gas
		l.Supply += d.info.Supply
		value += d.info.Minerals + d.info.Gas
		players[d.owner] = true
		if isPlayer[d.killer] {
			players[d.killer] = true
		}
		sx, sy = sx+float64(d.x), sy+float64(d.y)
	}
	if value < engagementMinValue {
		return Engagement{}, false
	}
	n := float64(len(ds))
	e := Engagement{Start: ds[0].loop, End: ds[len(ds)-1].loop, X: int(math.Round(sx / n)), Y: int(math.Round(sy / n))}
	for p := range players {
		e.Players = append(e.Players, p)
	}
	sort.Ints(e.Players)
	for _, p := range e.Players {
		if l := losses[p]; l != nil {
			e.Losses = append(e.Losses, *l)
		}
	}
	e.NearBaseOf = nearestBase(r, t, e.Start, sx/n, sy/n)
	return e, true
}

// nearestBase returns the owner of the nearest townhall alive just before
// l within nearBaseDistance of (x, y), or 0.
func nearestBase(r Replay, t *UnitTracker, l Loop, x, y float64) int {
	if l > 0 {
		l-- // a townhall dying in the first death of the fight still counts
	}
	owner, best := 0, nearBaseDistance
	for _, p := range r.Players {
		for _, u := range t.AliveAt(l, p.ID) {
			if info, ok := LookupUnit(u.Type); !ok || info.Category != CategoryTownhall {
				continue
			}
			if d := math.Hypot(float64(u.X)-x, float64(u.Y)-y); d <= best {
				owner, best = p.ID, d
			}
		}
	}
	return owner
}
