package mcp_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/clafoutis/scii-mcp/internal/adapter/fs"
	mcpadapter "github.com/clafoutis/scii-mcp/internal/adapter/mcp"
	"github.com/clafoutis/scii-mcp/internal/adapter/s2prot"
	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

var toolNames = []string{
	"describe_index_schema", "find_games", "get_army_timeline", "get_build_order", "get_economy_timeline",
	"get_engagements", "get_events", "get_game_overview", "get_game_state_at", "get_index_status",
	"get_signals", "history_stats", "index_replays", "query_index",
}

// maxDefaultResponse is the size above which a default-args response is a bug.
const maxDefaultResponse = 50 << 10

type fixture struct {
	cs     *sdk.ClientSession
	gameID string
	path   string
	me     string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "testdata", "replays")
	replays, _ := filepath.Glob(filepath.Join(dir, "*.SC2Replay"))
	if len(replays) == 0 {
		t.Skip("no real replays in testdata/replays")
	}
	sort.Strings(replays)
	parser := s2prot.NewParser()
	first, err := parser.Parse(replays[0])
	if err != nil {
		t.Fatal(err)
	}
	mine := []string{first.Players[0].Name}

	idx, err := sqlite.Open(filepath.Join(t.TempDir(), "idx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { idx.Close() })
	src := fs.NewSource([]string{dir}, nil, fs.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ix := usecase.NewIndexer(src, parser, idx, mine)
	ctx := context.Background()
	if _, err := ix.Run(ctx, ""); err != nil {
		t.Fatal(err)
	}
	id, err := src.Hash(replays[0])
	if err != nil {
		t.Fatal(err)
	}
	gs := usecase.NewGameService(parser, idx, src, usecase.NewLRU(4), mine)
	hs := usecase.NewHistoryService(idx, ix)

	server := mcpadapter.NewServer(gs, hs, ix, "test")
	ct, st := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return fixture{cs: cs, gameID: id, path: replays[0], me: first.Players[0].Name}
}

// call invokes a tool and returns the result and its text content.
func (f fixture) call(t *testing.T, name string, args map[string]any) (*sdk.CallToolResult, string) {
	t.Helper()
	res, err := f.cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return res, sb.String()
}

func (f fixture) ok(t *testing.T, name string, args map[string]any, out any) int {
	t.Helper()
	res, text := f.call(t, name, args)
	if res.IsError {
		t.Fatalf("%s(%v): error result %s", name, args, text)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s: decode %v: %s", name, err, text)
		}
	}
	return len(text)
}

func (f fixture) fails(t *testing.T, name string, args map[string]any, want string) {
	t.Helper()
	res, text := f.call(t, name, args)
	if !res.IsError {
		t.Fatalf("%s(%v): want error result, got %s", name, args, text)
	}
	if !strings.Contains(text, want) {
		t.Fatalf("%s: error %q does not mention %q", name, text, want)
	}
}

func TestServer_Tools(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	lt, err := f.cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range lt.Tools {
		names = append(names, tool.Name)
		if len(tool.Description) < 40 {
			t.Errorf("%s: description too short: %q", tool.Name, tool.Description)
		}
	}
	sort.Strings(names)
	if !slices.Equal(names, toolNames) {
		t.Fatalf("tools = %v, want %v", names, toolNames)
	}

	g := map[string]any{"game_id": f.gameID}
	with := func(kv ...any) map[string]any {
		m := map[string]any{"game_id": f.gameID}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"get_game_overview", g},
		{"get_build_order", g},
		{"get_economy_timeline", g},
		{"get_army_timeline", g},
		{"get_game_state_at", with("at", "6:00")},
		{"get_engagements", g},
		{"get_signals", g},
		{"get_events", g},
		{"index_replays", map[string]any{}},
		{"get_index_status", map[string]any{}},
		{"find_games", map[string]any{}},
		{"history_stats", map[string]any{"metric": "townhall_time", "param": "3", "group_by": "matchup"}},
		{"describe_index_schema", map[string]any{}},
		{"query_index", map[string]any{"sql": "SELECT id, map FROM games ORDER BY id"}},
	}
	for _, c := range calls {
		n := f.ok(t, c.tool, c.args, nil)
		t.Logf("%-22s default response %6d bytes", c.tool, n)
		if n > maxDefaultResponse {
			t.Errorf("%s: default response %d bytes > %d", c.tool, n, maxDefaultResponse)
		}
	}

	// A path is accepted instead of a game id, and the player selector works.
	f.ok(t, "get_signals", map[string]any{"path": f.path, "player": "me"}, nil)

	var st struct {
		Time    struct{ S float64 }
		Clamped bool
	}
	f.ok(t, "get_game_state_at", with("at", "999:00"), &st)
	if !st.Clamped || st.Time.S <= 0 {
		t.Errorf("state at 999:00: %+v, want clamped to the game end", st)
	}
	f.ok(t, "get_game_state_at", with("at", 90), &st)
	if st.Clamped || st.Time.S != 90 {
		t.Errorf("state at 90: %+v", st)
	}

	f.fails(t, "get_build_order", map[string]any{"game_id": f.gameID, "path": f.path}, "not both")
	f.fails(t, "query_index", map[string]any{"sql": "DELETE FROM games"}, "")
	f.fails(t, "get_game_state_at", with("at", "1:75"), "m:ss")
	f.fails(t, "get_build_order", map[string]any{"game_id": "0000000000000000"}, "not found")
	f.fails(t, "history_stats", map[string]any{"metric": "nope"}, "unknown metric")
}

func TestServer_BuildOrderWorkers(t *testing.T) {
	f := newFixture(t)
	type ref struct {
		ID   int
		Name string
		IsMe bool `json:"is_me"`
	}
	var bo struct {
		Steps []struct {
			Player ref
			Time   struct{ S float64 }
			Name   string
			Kind   string
			Approx bool
		}
		Workers []struct {
			Player    ref
			Built     int
			Reached22 *struct{ S float64 } `json:"reached_22"`
		}
		Total     int
		Truncated bool
	}
	f.ok(t, "get_build_order", map[string]any{"game_id": f.gameID, "limit": 500}, &bo)
	if len(bo.Workers) < 2 || bo.Truncated || len(bo.Steps) != bo.Total {
		t.Fatalf("workers = %+v, %d steps of %d, truncated %v", bo.Workers, len(bo.Steps), bo.Total, bo.Truncated)
	}
	sawMe := false
	steps := map[int]int{}
	for _, w := range bo.Workers {
		sawMe = sawMe || w.Player.IsMe
		if w.Built == 0 || w.Reached22 == nil {
			t.Errorf("%s: worker summary %+v", w.Player.Name, w)
		}
	}
	last := map[int]float64{}
	for i, s := range bo.Steps {
		steps[s.Player.ID]++
		switch s.Name {
		case "Probe", "SCV", "Drone":
			t.Errorf("worker step %+v in default build order", s)
		}
		if s.Kind == "upgrade" && !s.Approx {
			t.Errorf("upgrade step not flagged approximate: %+v", s)
		}
		if i > 0 && bo.Steps[i-1].Player.ID > s.Player.ID || s.Time.S < last[s.Player.ID] {
			t.Errorf("steps not player by player in time order at %d: %+v", i, s)
		}
		last[s.Player.ID] = s.Time.S
	}
	for _, w := range bo.Workers {
		if steps[w.Player.ID] == 0 {
			t.Errorf("%s: no steps", w.Player.Name)
		}
	}
	if !sawMe {
		t.Errorf("no player flagged is_me (me = %q)", f.me)
	}

	f.ok(t, "get_build_order", map[string]any{"game_id": f.gameID, "player": "me", "until": "3:00"}, &bo)
	if len(bo.Workers) != 1 || !bo.Workers[0].Player.IsMe {
		t.Fatalf("player me: %+v", bo.Workers)
	}
	for _, s := range bo.Steps {
		if s.Time.S > 180 || !s.Player.IsMe {
			t.Errorf("step after until or of another player: %+v", s)
		}
	}
}

func TestServer_EventsPaging(t *testing.T) {
	f := newFixture(t)
	type events struct {
		Events []struct {
			Time   struct{ S float64 }
			Kind   string
			Player struct{ ID int }
		}
		Total, Offset int
		Truncated     bool
		Clamped       bool
	}
	var ev events
	f.ok(t, "get_events", map[string]any{"game_id": f.gameID}, &ev)
	if len(ev.Events) != 50 || !ev.Truncated || ev.Total <= 50 || ev.Clamped {
		t.Fatalf("default page: %d events, total %d, truncated %v, clamped %v", len(ev.Events), ev.Total, ev.Truncated, ev.Clamped)
	}
	for _, e := range ev.Events {
		if e.Player.ID == 0 {
			t.Fatalf("neutral event in default output: %+v", e)
		}
	}
	f.ok(t, "get_events", map[string]any{"game_id": f.gameID, "kinds": []string{"unit_died"}, "from": "5:00", "to": 420, "limit": 1000}, &ev)
	if ev.Truncated && len(ev.Events) != 500 {
		t.Errorf("limit not capped at 500: %d", len(ev.Events))
	}
	for _, e := range ev.Events {
		if e.Kind != "unit_died" || e.Time.S < 300 || e.Time.S > 420 {
			t.Fatalf("event outside filter: %+v", e)
		}
	}
	f.ok(t, "get_events", map[string]any{"game_id": f.gameID, "from": "999:00"}, &ev)
	if !ev.Clamped {
		t.Errorf("from past the end not reported clamped: %+v", ev)
	}
}

// Cosmetic upgrades (sprays, reward dances), beacons and larva are replay
// noise, not gameplay: they never reach the agent.
func TestServer_NoCosmeticNoise(t *testing.T) {
	f := newFixture(t)
	noise := func(s string) bool {
		for _, p := range []string{"Spray", "Reward", "GameHeart", "Beacon", "Larva"} {
			if strings.HasPrefix(s, p) {
				return true
			}
		}
		return false
	}
	var ev struct {
		Events []struct{ Kind, Unit, Detail string }
	}
	f.ok(t, "get_events", map[string]any{"game_id": f.gameID, "limit": 500}, &ev)
	for _, e := range ev.Events {
		if noise(e.Unit) || e.Kind == "upgrade" && noise(e.Detail) {
			t.Fatalf("noise event %+v", e)
		}
	}
	var st struct {
		Players []struct {
			UpgradesDone []string `json:"upgrades_done"`
		}
		Recent []struct{ Kind, Text string }
	}
	f.ok(t, "get_game_state_at", map[string]any{"game_id": f.gameID, "at": "8:00", "window": "8:00"}, &st)
	for _, p := range st.Players {
		for _, u := range p.UpgradesDone {
			if noise(u) {
				t.Errorf("cosmetic upgrade %q in upgrades_done", u)
			}
		}
	}
	for _, e := range st.Recent {
		if noise(e.Text) || strings.Contains(e.Text, "Spray") {
			t.Errorf("cosmetic notable event %+v", e)
		}
	}
}

// Every list-returning tool pages with limit/offset and reports total and
// truncated.
func TestServer_Paging(t *testing.T) {
	f := newFixture(t)
	type page struct {
		Total, Offset int
		Truncated     bool
		Steps         []json.RawMessage
		Signals       []json.RawMessage
		Engagements   []json.RawMessage
		Events        []json.RawMessage
		Games         []json.RawMessage
		Values        []json.RawMessage
	}
	items := func(p page) int {
		return len(p.Steps) + len(p.Signals) + len(p.Engagements) + len(p.Events) + len(p.Games) + len(p.Values)
	}
	g := func(kv ...any) map[string]any {
		m := map[string]any{"game_id": f.gameID}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	nog := func(kv ...any) map[string]any {
		m := g(kv...)
		delete(m, "game_id")
		return m
	}
	stats := []any{"metric", "apm", "player", "any", "race", "Protoss"}
	cases := []struct {
		tool string
		args func(kv ...any) map[string]any
		base []any
	}{
		{"get_build_order", g, nil},
		{"get_signals", g, nil},
		{"get_engagements", g, nil},
		{"get_events", g, nil},
		{"find_games", nog, nil},
		{"history_stats", nog, stats},
	}
	for _, c := range cases {
		with := func(kv ...any) map[string]any { return c.args(append(append([]any{}, c.base...), kv...)...) }
		var p page
		f.ok(t, c.tool, with("limit", 2), &p)
		if items(p) != 2 || !p.Truncated || p.Total <= 2 || p.Offset != 0 {
			t.Errorf("%s limit 2: %d items, total %d, truncated %v", c.tool, items(p), p.Total, p.Truncated)
		}
		total := p.Total
		p = page{}
		f.ok(t, c.tool, with("limit", 2, "offset", total-1), &p)
		if items(p) != 1 || p.Truncated || p.Total != total || p.Offset != total-1 {
			t.Errorf("%s last page: %d items, total %d, truncated %v", c.tool, items(p), p.Total, p.Truncated)
		}
		p = page{}
		f.ok(t, c.tool, with("offset", 100000), &p)
		if items(p) != 0 || p.Truncated || p.Total != total {
			t.Errorf("%s offset past end: %d items, total %d, truncated %v", c.tool, items(p), p.Total, p.Truncated)
		}
		f.fails(t, c.tool, with("limit", -1), "negative")
		f.fails(t, c.tool, with("offset", -1), "negative")
	}
}
