package s2prot

import (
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
