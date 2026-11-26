package s2prot

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/icza/s2prot"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

const replayDir = "../../../testdata/replays"

func testReplays(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(replayDir, "*.SC2Replay"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Skip("no replays in testdata/replays")
	}
	sort.Strings(files)
	return files
}

func TestParse_RealReplays(t *testing.T) {
	p := NewParser()
	for _, f := range testReplays(t) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			r, err := p.Parse(f)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			t.Log(summary(r))
			if r.Status == domain.StatusFailed {
				t.Fatalf("status failed")
			}
			if len(r.Players) < 1 {
				t.Fatalf("no players")
			}
			if r.Duration <= 0 {
				t.Fatalf("duration %d", r.Duration)
			}
			if len(r.Events) == 0 {
				t.Fatalf("no events")
			}
			ids := map[int]bool{0: true}
			for _, pl := range r.Players {
				ids[pl.ID] = true
			}
			var prev domain.Loop
			for i, e := range r.Events {
				if e.At() < prev {
					t.Fatalf("event %d at loop %d before previous %d", i, e.At(), prev)
				}
				prev = e.At()
				if b, ok := e.(domain.UnitBorn); ok && !ids[b.Player] {
					t.Fatalf("UnitBorn %s owned by unknown player %d", b.Type, b.Player)
				}
			}
			if r.Mode != domain.ModeArcade && r.IsBlizzardMap {
				if unknown := unknownPlayerUnitTypes(r.Events); len(unknown) > 0 {
					t.Errorf("player unit types missing from unit table: %v", unknown)
				}
			}
			if r.Mode == domain.Mode1v1 && r.IsBlizzardMap {
				if len(r.Players) != 2 {
					t.Fatalf("1v1 with %d players", len(r.Players))
				}
				for _, pl := range r.Players {
					if pl.Race == "" {
						t.Fatalf("player %q has empty race", pl.Name)
					}
				}
			}
			if r.Status == domain.StatusBestEffort && r.FallbackBuild != 0 && r.FallbackBuild >= r.Build {
				t.Fatalf("fallback build %d not older than %d", r.FallbackBuild, r.Build)
			}
		})
	}
}

func TestParseHeader_MatchesParseWithoutEvents(t *testing.T) {
	p := NewParser()
	for _, f := range testReplays(t) {
		full, err := p.Parse(f)
		if err != nil {
			t.Fatalf("%s: Parse: %v", f, err)
		}
		h, err := p.ParseHeader(f)
		if err != nil {
			t.Fatalf("%s: ParseHeader: %v", f, err)
		}
		if len(h.Events) != 0 || len(h.Chat) != 0 {
			t.Fatalf("%s: header has %d events, %d chat", f, len(h.Events), len(h.Chat))
		}
		if !reflect.DeepEqual(h.Players, full.Players) {
			t.Fatalf("%s: players differ\nheader: %+v\nfull:   %+v", f, h.Players, full.Players)
		}
		if h.Map != full.Map || h.Build != full.Build || h.Mode != full.Mode || h.Duration != full.Duration {
			t.Fatalf("%s: header fields differ", f)
		}
	}
}

func TestMapPlayers_SkipsObservers(t *testing.T) {
	details := []detailsPlayer{
		{Name: "<CLAN>Alice", Race: "Protoss", Slot: 0, Team: 1, Result: 1},
		{Name: "Watcher", Race: "Terran", Slot: 1, Team: 3, Observe: 1},
		{Name: "Bob", Race: "Zerg", Slot: 2, Team: 2, Result: 2},
	}
	setups := []playerSetup{
		{PlayerID: 1, Slot: 0},
		{PlayerID: 2, Slot: 2},
	}
	got := mapPlayers(details, setups)
	if len(got) != 2 {
		t.Fatalf("got %d players, want 2: %+v", len(got), got)
	}
	if got[0].ID != 1 || got[0].Name != "<CLAN>Alice" || got[0].Race != domain.RaceProtoss || got[0].Result != domain.ResultWin {
		t.Fatalf("player 0 = %+v", got[0])
	}
	if got[1].ID != 2 || got[1].Name != "Bob" || got[1].Slot != 2 || got[1].Result != domain.ResultLoss {
		t.Fatalf("player 1 = %+v", got[1])
	}
}

func TestMapPlayers_ObserverWithoutFlagButNoSetup(t *testing.T) {
	details := []detailsPlayer{
		{Name: "A", Slot: 0}, {Name: "Obs", Slot: 1}, {Name: "B", Slot: 2},
	}
	got := mapPlayers(details, []playerSetup{{PlayerID: 1, Slot: 0}, {PlayerID: 2, Slot: 2}})
	if len(got) != 2 || got[0].Name != "A" || got[1].Name != "B" || got[1].ID != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestGameMode(t *testing.T) {
	pl := func(team int, ai bool) domain.Player { return domain.Player{Team: team, IsAI: ai} }
	cases := []struct {
		name    string
		blizz   bool
		players []domain.Player
		want    domain.GameMode
	}{
		{"1v1", true, []domain.Player{pl(1, false), pl(2, false)}, domain.Mode1v1},
		{"2v2", true, []domain.Player{pl(1, false), pl(1, false), pl(2, false), pl(2, false)}, domain.Mode2v2},
		{"4v4", true, []domain.Player{pl(1, false), pl(1, false), pl(1, false), pl(1, false), pl(2, false), pl(2, false), pl(2, false), pl(2, false)}, domain.Mode4v4},
		{"ffa", true, []domain.Player{pl(1, false), pl(2, false), pl(3, false)}, domain.ModeFFA},
		{"vsAI", true, []domain.Player{pl(1, false), pl(2, true)}, domain.ModeVsAI},
		{"arcade", false, []domain.Player{pl(1, false), pl(2, true)}, domain.ModeArcade},
		{"uneven", true, []domain.Player{pl(1, false), pl(2, false), pl(2, false)}, domain.ModeOther},
		{"solo", true, []domain.Player{pl(1, false)}, domain.ModeOther},
	}
	for _, c := range cases {
		if got := gameMode(c.blizz, c.players); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// pickReplayWithKnownBuild returns a test replay whose build s2prot knows.
func pickReplayWithKnownBuild(t *testing.T) (string, domain.Replay) {
	t.Helper()
	p := NewParser()
	for _, f := range testReplays(t) {
		r, err := p.ParseHeader(f)
		if err == nil && r.Status == domain.StatusOK {
			return f, r
		}
	}
	t.Skip("no replay with a natively supported build")
	return "", domain.Replay{}
}

func TestParse_FallbackBuild(t *testing.T) {
	f, native := pickReplayWithKnownBuild(t)

	older := &Parser{lookup: func(b int) *s2prot.Protocol {
		if b >= native.Build {
			return nil
		}
		return s2prot.GetProtocol(b)
	}}
	r, err := older.Parse(f)
	if err != nil {
		t.Fatalf("Parse with fallback: %v", err)
	}
	if r.Status != domain.StatusBestEffort {
		t.Fatalf("status = %q, want best_effort", r.Status)
	}
	if r.Build != native.Build {
		t.Fatalf("Build = %d, want real build %d", r.Build, native.Build)
	}
	if r.FallbackBuild == 0 || r.FallbackBuild >= native.Build {
		t.Fatalf("FallbackBuild = %d, want an older build than %d", r.FallbackBuild, native.Build)
	}
	if len(r.Players) != len(native.Players) || len(r.Events) == 0 {
		t.Fatalf("fallback decode lost data: %d players, %d events", len(r.Players), len(r.Events))
	}

	none := &Parser{lookup: func(int) *s2prot.Protocol { return nil }}
	_, err = none.Parse(f)
	if err == nil || !strings.Contains(err.Error(), "unsupported replay build") {
		t.Fatalf("err = %v, want unsupported replay build", err)
	}
	if !strings.Contains(err.Error(), f) {
		t.Fatalf("err %q does not mention path", err)
	}
}

func TestParse_BadInput(t *testing.T) {
	dir := t.TempDir()
	junk := filepath.Join(dir, "junk.SC2Replay")
	if err := os.WriteFile(junk, []byte("MPQ\x1a not really a replay"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewParser()
	for _, path := range []string{junk, filepath.Join(dir, "missing.SC2Replay")} {
		if _, err := p.Parse(path); err == nil {
			t.Errorf("Parse(%s): want error", path)
		}
		if _, err := p.ParseHeader(path); err == nil {
			t.Errorf("ParseHeader(%s): want error", path)
		}
	}
}

func TestParse_TruncatedReplay(t *testing.T) {
	files := testReplays(t)
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	trunc := filepath.Join(t.TempDir(), "trunc.SC2Replay")
	if err := os.WriteFile(trunc, data[:len(data)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	// Must not panic; an error or a best-effort result are both acceptable.
	if r, err := NewParser().Parse(trunc); err == nil && r.Status == domain.StatusFailed {
		t.Fatalf("failed status without error")
	}
}

func summary(r domain.Replay) string {
	var ps []string
	for _, p := range r.Players {
		ai := ""
		if p.IsAI {
			ai = "/AI"
		}
		ps = append(ps, p.Name+"("+string(p.Race)+ai+")")
	}
	return r.Map + " | " + string(r.Mode) + " | " + strings.Join(ps, ", ") + " | " + string(r.Status)
}

func TestChat_AISetupWithoutUserIDDoesNotStealHumanChat(t *testing.T) {
	setupType := &s2prot.EvtType{Name: "PlayerSetup"}
	chatType := &s2prot.EvtType{Name: "Chat"}
	tracker := []s2prot.Event{
		// Human: userId 0. AI: optional userId absent (decoded as nil).
		{Struct: s2prot.Struct{"loop": int64(0), "playerId": int64(1), "slotId": int64(0), "userId": int64(0)}, EvtType: setupType},
		{Struct: s2prot.Struct{"loop": int64(0), "playerId": int64(2), "slotId": int64(1), "userId": nil}, EvtType: setupType},
	}
	msgs := []s2prot.Event{
		{Struct: s2prot.Struct{"loop": int64(100), "userid": s2prot.Struct{"userId": int64(0)}, "string": "gl hf"}, EvtType: chatType},
		{Struct: s2prot.Struct{"loop": int64(200), "userid": s2prot.Struct{"userId": int64(5)}, "string": "obs here"}, EvtType: chatType},
	}
	got := chat(msgs, playerSetups(tracker))
	want := []domain.ChatMessage{
		{Loop: 100, Player: 1, Text: "gl hf"},
		{Loop: 200, Player: 0, Text: "obs here"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// unknownPlayerUnitTypes lists unit types (born, initiated or morphed into)
// owned by a player that domain.LookupUnit does not know.
func unknownPlayerUnitTypes(events []domain.Event) []string {
	owned := map[int64]bool{}
	seen := map[string]bool{}
	check := func(typ string) {
		if _, ok := domain.LookupUnit(typ); !ok {
			seen[typ] = true
		}
	}
	for _, e := range events {
		switch e := e.(type) {
		case domain.UnitBorn:
			if e.Player > 0 {
				owned[e.Tag] = true
				check(e.Type)
			}
		case domain.UnitInit:
			if e.Player > 0 {
				owned[e.Tag] = true
				check(e.Type)
			}
		case domain.UnitTypeChange:
			if owned[e.Tag] {
				check(e.NewType)
			}
		}
	}
	out := make([]string, 0, len(seen))
	for typ := range seen {
		out = append(out, typ)
	}
	sort.Strings(out)
	return out
}
