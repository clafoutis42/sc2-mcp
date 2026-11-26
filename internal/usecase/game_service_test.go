package usecase

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

type fakeParser struct {
	mu     sync.Mutex
	calls  int
	replay domain.Replay
}

func (p *fakeParser) Parse(string) (domain.Replay, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.replay, nil
}

type fakeSource struct{ hashes map[string]string }

func (s fakeSource) List() ([]ReplayFile, error)                { return nil, nil }
func (s fakeSource) ListDir(string, bool) ([]ReplayFile, error) { return nil, nil }
func (s fakeSource) Hash(path string) (string, error) {
	h, ok := s.hashes[path]
	if !ok {
		return "", os.ErrNotExist
	}
	return h, nil
}

type fakeIndex struct {
	GameIndex // unimplemented methods panic if called
	games     map[string]GameRecord
}

func (f fakeIndex) Get(_ context.Context, id string) (GameRecord, error) {
	g, ok := f.games[id]
	if !ok {
		return GameRecord{}, ErrNotFound
	}
	return g, nil
}

func ladderReplay() domain.Replay {
	return domain.Replay{
		Map: "Oceanborn LE", Duration: 2240, IsBlizzardMap: true, Mode: domain.Mode1v1, Status: domain.StatusOK,
		Players: []domain.Player{
			{ID: 1, Slot: 0, Name: "<DeVoid>ClapYouToss", Race: domain.RaceProtoss},
			{ID: 2, Slot: 1, Name: "<G3STRL>clafoutoss", Race: domain.RaceProtoss},
		},
		Events: []domain.Event{
			domain.UnitBorn{Loop: 0, Tag: 1, Type: "Nexus", Player: 1},
			domain.UnitBorn{Loop: 0, Tag: 2, Type: "Nexus", Player: 2},
			domain.UnitInit{Loop: 400, Tag: 3, Type: "Pylon", Player: 2},
		},
		Chat: []domain.ChatMessage{{Loop: 100, Player: 1, Text: "glhf"}},
	}
}

func TestResolvePlayer(t *testing.T) {
	r := ladderReplay()
	mine := []string{"someAlt", "clafoutoss"}

	p, err := ResolvePlayer(r, "me", mine)
	if err != nil || p.ID != 2 {
		t.Fatalf(`"me" = %+v, %v; want player 2`, p, err)
	}

	_, err = ResolvePlayer(r, "me", []string{"nobody", "ghost"})
	if err == nil || !strings.Contains(err.Error(), "nobody") || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf(`"me" with no match: err = %v; want error naming configured names`, err)
	}

	p, err = ResolvePlayer(r, "2", mine)
	if err != nil || p.ID != 2 {
		t.Fatalf(`"2" = %+v, %v; want player 2`, p, err)
	}

	p, err = ResolvePlayer(r, "clapyoutoss", mine)
	if err != nil || p.ID != 1 {
		t.Fatalf("by name = %+v, %v; want player 1", p, err)
	}

	_, err = ResolvePlayer(r, "Serral", mine)
	if err == nil || !strings.Contains(err.Error(), "ClapYouToss") || !strings.Contains(err.Error(), "clafoutoss") {
		t.Fatalf("unknown name: err = %v; want error listing players", err)
	}

	if _, err = ResolvePlayer(r, "7", mine); err == nil {
		t.Fatal(`"7": want error for unknown player number`)
	}
}

func TestGameService_ArcadeOnlyOverview(t *testing.T) {
	r := ladderReplay()
	r.IsBlizzardMap, r.Mode = false, domain.ModeArcade
	svc := NewGameService(&fakeParser{replay: r}, fakeIndex{}, fakeSource{hashes: map[string]string{"a.SC2Replay": "abc"}}, NewLRU(8), []string{"clafoutoss"})
	ctx, ref := context.Background(), GameRef{Path: "a.SC2Replay"}

	ov, err := svc.Overview(ctx, ref)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.ID != "abc" || !ov.IsMine || ov.Indexed || len(ov.Players) != 2 || !ov.Players[1].IsMe || ov.Players[0].IsMe {
		t.Errorf("Overview = %+v", ov)
	}

	checks := map[string]func() error{
		"BuildOrder":  func() error { _, err := svc.BuildOrder(ctx, ref, "", domain.BuildOrderOpts{}); return err },
		"Economy":     func() error { _, err := svc.Economy(ctx, ref, "", 224); return err },
		"Army":        func() error { _, err := svc.Army(ctx, ref, "", 224); return err },
		"StateAt":     func() error { _, err := svc.StateAt(ctx, ref, 100, 224); return err },
		"Engagements": func() error { _, err := svc.Engagements(ctx, ref); return err },
		"Signals":     func() error { _, err := svc.Signals(ctx, ref, "", domain.DefaultSignalConfig()); return err },
		"Events":      func() error { _, _, err := svc.Events(ctx, ref, domain.EventFilter{}); return err },
	}
	for name, f := range checks {
		if err := f(); !errors.Is(err, ErrArcade) {
			t.Errorf("%s: err = %v, want ErrArcade", name, err)
		}
	}
}

func TestGameService_FileMissing(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone.SC2Replay")
	idx := fakeIndex{games: map[string]GameRecord{"abc": {ID: "abc", Path: gone}}}
	svc := NewGameService(&fakeParser{replay: ladderReplay()}, idx, fakeSource{}, NewLRU(8), nil)

	_, err := svc.Load(context.Background(), GameRef{ID: "abc"})
	if !errors.Is(err, ErrFileMissing) || !strings.Contains(err.Error(), gone) || !strings.Contains(err.Error(), "index_replays") {
		t.Fatalf("err = %v; want ErrFileMissing naming the path", err)
	}
	if _, err := svc.Load(context.Background(), GameRef{ID: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: err = %v; want ErrNotFound", err)
	}
	if _, err := svc.Load(context.Background(), GameRef{}); err == nil {
		t.Fatal("empty ref: want error")
	}
	if _, err := svc.Load(context.Background(), GameRef{ID: "abc", Path: gone}); err == nil {
		t.Fatal("both ID and Path: want error")
	}
}

func TestGameService_CachesParse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "g.SC2Replay")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &fakeParser{replay: ladderReplay()}
	idx := fakeIndex{games: map[string]GameRecord{"abc": {ID: "abc", Path: path, IsMine: true, IsReference: true}}}
	svc := NewGameService(p, idx, fakeSource{hashes: map[string]string{path: "abc"}}, NewLRU(8), []string{"clafoutoss"})
	ctx := context.Background()

	ov, err := svc.Overview(ctx, GameRef{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !ov.Indexed || !ov.IsReference {
		t.Errorf("path-loaded game present in index: Overview = %+v", ov)
	}
	bo, err := svc.BuildOrder(ctx, GameRef{ID: "abc"}, "me", domain.BuildOrderOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(bo) != 1 || len(bo[2]) == 0 || bo[2][0].Name != "Pylon" {
		t.Errorf("BuildOrder(me) = %+v", bo)
	}
	if p.calls != 1 {
		t.Errorf("parser calls = %d, want 1", p.calls)
	}

	rows, clamped, err := svc.Events(ctx, GameRef{ID: "abc"}, domain.EventFilter{To: 99999, Kinds: []string{"chat"}})
	if err != nil || !clamped || len(rows) != 1 || rows[0].Detail != "glhf" {
		t.Errorf("Events = %+v, %v, %v", rows, clamped, err)
	}
}

func TestLRU(t *testing.T) {
	c := NewLRU(2)
	a, b, d := &Analyzed{ID: "a"}, &Analyzed{ID: "b"}, &Analyzed{ID: "d"}
	c.Put("a", a)
	c.Put("b", b)
	if got, ok := c.Get("a"); !ok || got != a { // a becomes most recent
		t.Fatal("a missing")
	}
	c.Put("d", d) // evicts b
	if _, ok := c.Get("b"); ok {
		t.Error("b should be evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Error("a should remain")
	}
	if _, ok := c.Get("d"); !ok {
		t.Error("d should remain")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				id := string(rune('a' + (i+j)%5))
				c.Put(id, &Analyzed{ID: id})
				c.Get(id)
			}
		}(i)
	}
	wg.Wait()
}
