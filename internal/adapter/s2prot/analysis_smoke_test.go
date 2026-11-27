package s2prot

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// Every 1v1 replay: each player has a non-empty build order starting in the
// first 30s, and timelines sample the whole game.
func TestAnalysis_RealReplays(t *testing.T) {
	p := NewParser()
	for _, f := range testReplays(t) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			r, err := p.Parse(f)
			if err != nil {
				t.Fatal(err)
			}
			if r.Mode != domain.Mode1v1 {
				t.Skipf("mode %s", r.Mode)
			}
			tr := domain.NewUnitTracker(r.Events)
			for _, pl := range r.Players {
				steps := domain.BuildOrder(r, tr, domain.BuildOrderOpts{Player: pl.ID, IncludeUnits: true, IncludeWorkers: true})
				if len(steps) == 0 {
					t.Fatalf("player %d (%s): empty build order", pl.ID, pl.Race)
				}
				if steps[0].Loop.Seconds() > 30 {
					t.Errorf("player %d (%s): first step %+v after 30s", pl.ID, pl.Race, steps[0])
				}
				if pl.Race == domain.RaceZerg {
					drones := 0
					for _, s := range steps {
						if s.Name == "Drone" {
							drones++
						}
					}
					if drones == 0 {
						t.Errorf("zerg player %d: no Drone steps", pl.ID)
					}
				}
				eco := domain.EconomyTimeline(r, tr, pl.ID, 0)
				if want := int(r.Duration/domain.DefaultSampleEvery) + 1; len(eco) != want {
					t.Errorf("eco samples %d want %d", len(eco), want)
				}
				if eco[0].Bases != 1 {
					t.Errorf("player %d start bases = %d", pl.ID, eco[0].Bases)
				}
				army := domain.ArmyTimeline(r, tr, pl.ID, 0)
				if len(army) != len(eco) {
					t.Errorf("army samples %d != eco %d", len(army), len(eco))
				}
			}
		})
	}
}

// Every 1v1 replay longer than 5 minutes has at least one engagement, and
// signals compute without panicking with sane windows.
func TestEngagementsAndSignals_RealReplays(t *testing.T) {
	p := NewParser()
	for _, f := range testReplays(t) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			r, err := p.Parse(f)
			if err != nil {
				t.Fatal(err)
			}
			if r.Mode != domain.Mode1v1 {
				t.Skipf("mode %s", r.Mode)
			}
			tr := domain.NewUnitTracker(r.Events)
			eng := domain.Engagements(r, tr)
			if r.Duration.Seconds() > 300 && len(eng) == 0 {
				t.Errorf("%s game: no engagements", r.Duration.Clock())
			}
			counts := map[domain.SignalKind]int{}
			for _, pl := range r.Players {
				for _, s := range domain.Signals(r, tr, pl.ID, domain.DefaultSignalConfig()) {
					if s.End < s.Start || s.Start < 0 || s.Player != pl.ID || s.Detail == "" {
						t.Errorf("bad signal %+v", s)
					}
					counts[s.Kind]++
				}
			}
			t.Logf("%s: %d engagements, signals %v", r.Duration.Clock(), len(eng), counts)
		})
	}
}

// Every non-cosmetic upgrade completed in testdata has a research time, so
// build orders date it.
func TestUpgradeResearchTimes_RealReplays(t *testing.T) {
	p := NewParser()
	missing := map[string]bool{}
	for _, f := range testReplays(t) {
		r, err := p.Parse(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range r.Events {
			if u, ok := e.(domain.UpgradeDone); ok && !domain.IsCosmeticUpgrade(u.Name) {
				if _, ok := domain.UpgradeResearchSeconds(u.Name); !ok {
					missing[u.Name] = true
				}
			}
		}
	}
	if len(missing) > 0 {
		t.Errorf("upgrades without research time: %v", missing)
	}
}

// Warp-ins (UnitInit + UnitDone of a gateway unit) appear in the build
// order at their warp start: never before WarpGate research could have
// started, and within warp duration (16s, the slow warp) of their arrival.
func TestBuildOrder_WarpIns_RealReplays(t *testing.T) {
	warpable := map[string]bool{"Zealot": true, "Stalker": true, "Sentry": true, "Adept": true, "HighTemplar": true, "DarkTemplar": true}
	wgSecs, _ := domain.UpgradeResearchSeconds("WarpGateResearch")
	p := NewParser()
	seen := 0
	for _, f := range testReplays(t) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			r, err := p.Parse(f)
			if err != nil {
				t.Fatal(err)
			}
			tr := domain.NewUnitTracker(r.Events)
			for _, pl := range r.Players {
				if pl.Race != domain.RaceProtoss {
					continue
				}
				var wgDone domain.Loop
				inits := map[int64]domain.UnitInit{}
				type warp struct {
					name        string
					start, done domain.Loop
				}
				var warps []warp
				for _, e := range r.Events {
					switch e := e.(type) {
					case domain.UpgradeDone:
						if e.Player == pl.ID && e.Name == "WarpGateResearch" {
							wgDone = e.Loop
						}
					case domain.UnitInit:
						if e.Player == pl.ID && warpable[e.Type] {
							inits[e.Tag] = e
						}
					case domain.UnitDone:
						if in, ok := inits[e.Tag]; ok {
							warps = append(warps, warp{in.Type, in.Loop, e.Loop})
						}
					}
				}
				steps := map[string]int{} // name@loop -> count
				for _, s := range domain.BuildOrder(r, tr, domain.BuildOrderOpts{Player: pl.ID, IncludeUnits: true}) {
					if s.Kind == "unit" && warpable[s.Name] {
						steps[fmt.Sprintf("%s@%d", s.Name, s.Loop)]++
					}
				}
				for _, w := range warps {
					seen++
					k := fmt.Sprintf("%s@%d", w.name, w.start)
					if steps[k] == 0 {
						t.Fatalf("player %d: warp-in %s (start %s, done %s) has no build step at its start",
							pl.ID, w.name, w.start.Clock(), w.done.Clock())
					}
					steps[k]--
					if lo := w.done - domain.LoopFromSeconds(16) - domain.LoopFromSeconds(1); w.start < lo || w.start > w.done {
						t.Errorf("player %d: warp-in %s step %s not within [done-17s, done=%s]", pl.ID, w.name, w.start.Clock(), w.done.Clock())
					}
					if wgDone > 0 && w.start < wgDone-domain.LoopFromSeconds(wgSecs) {
						t.Errorf("player %d: warp-in %s at %s precedes WarpGate research start", pl.ID, w.name, w.start.Clock())
					}
				}
			}
		})
	}
	t.Logf("%d warp-ins checked", seen)
}
