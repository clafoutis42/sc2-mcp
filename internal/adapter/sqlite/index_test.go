package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
	_ "modernc.org/sqlite"
)

var _ usecase.GameIndex = (*sqlite.Index)(nil)

func open(t *testing.T) (*sqlite.Index, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "dir", "index.db")
	idx, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := idx.Close(); err != nil {
			t.Error(err)
		}
	})
	return idx, path
}

// rawDB opens a second connection to inspect the database directly.
func rawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func boolp(b bool) *bool { return &b }

// game builds a 1v1 record: player 1 and player 2 with the given names/races,
// player 1 winning.
func game(id string, played time.Time, n1 string, r1 domain.Race, n2 string, r2 domain.Race) usecase.GameRecord {
	return usecase.GameRecord{
		ID: id, Path: "/replays/" + id + ".SC2Replay", Size: 1234, ModTime: time.Unix(1700000000, 123456789),
		Replay: domain.Replay{
			Map: "Alcyone LE", StartedAt: played, Duration: domain.LoopFromSeconds(600), Build: 95299,
			Version: "5.0.14.95299", Mode: domain.Mode1v1, IsBlizzardMap: true, Status: domain.StatusOK,
			Players: []domain.Player{
				{ID: 1, Slot: 0, Name: n1, Toon: "2-S2-1-111", Race: r1, Team: 1, Result: domain.ResultWin, MMR: 4000, APM: 150},
				{ID: 2, Slot: 1, Name: n2, Toon: "2-S2-1-222", Race: r2, Team: 2, Result: domain.ResultLoss, MMR: 4100, APM: 180},
			},
		},
		AnalysisVersion: 1,
	}
}

func children() ([]domain.Milestone, []domain.Snapshot, []domain.Signal, []domain.Engagement) {
	ms := []domain.Milestone{{Player: 1, Key: "townhall_2", Loop: domain.LoopFromSeconds(60)}, {Player: 2, Key: "first:Barracks", Loop: domain.LoopFromSeconds(70)}}
	snaps := []domain.Snapshot{{Player: 1, Minute: 1, Workers: 16, SupplyUsed: 17, SupplyCap: 23, Bank: 150, MineralRate: 600, GasRate: 0, ArmySupply: 0, ArmyValue: 0}}
	sigs := []domain.Signal{{Kind: domain.SignalSupplyBlocked, Player: 1, Start: domain.LoopFromSeconds(100), End: domain.LoopFromSeconds(110), Magnitude: 10, Detail: "17/17"}}
	eng := []domain.Engagement{{Start: domain.LoopFromSeconds(300), End: domain.LoopFromSeconds(320), X: 50, Y: 60, NearBaseOf: 2, Players: []int{1, 2},
		Losses: []domain.Loss{{Player: 1, Minerals: 100, Gas: 25, Supply: 2}, {Player: 2, Minerals: 300, Gas: 100, Supply: 6}}}}
	return ms, snaps, sigs, eng
}

func count(t *testing.T, path, table, gameID string) int {
	t.Helper()
	db := rawDB(t, path)
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE game_id = ?", gameID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOpen_CreatesDirsAndUsesWAL(t *testing.T) {
	_, path := open(t)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := rawDB(t, path).QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	var v string
	if err := rawDB(t, path).QueryRow("SELECT value FROM meta WHERE key = 'schema_version'").Scan(&v); err != nil || v != "1" {
		t.Fatalf("schema_version = %q (%v), want 1", v, err)
	}
}

func TestOpen_Reopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	idx, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := idx.Upsert(ctx, game("g1", time.Now(), "A", domain.RaceZerg, "B", domain.RaceTerran), nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := idx.Close(); err != nil {
		t.Fatal(err)
	}
	idx, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Get(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
}

func TestUpsertAndGet_RoundTrip(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	played := time.Date(2026, 11, 20, 21, 30, 5, 0, time.UTC)
	g := game("g1", played, "<DeVoid>ClapYouToss", domain.RaceProtoss, "Serral", domain.RaceZerg)
	g.IsReference = true
	g.Replay.FallbackBuild = 94137
	g.Replay.Status = domain.StatusBestEffort
	g.Replay.Players[1].IsAI = true
	g.Error = "partial game events"
	ms, snaps, sigs, eng := children()
	if err := idx.Upsert(ctx, g, ms, snaps, sigs, eng); err != nil {
		t.Fatal(err)
	}
	got, err := idx.Get(ctx, "g1")
	if err != nil {
		t.Fatal(err)
	}
	if !got.ModTime.Equal(g.ModTime) || !got.Replay.StartedAt.Equal(played) {
		t.Fatalf("times: got mod %v started %v", got.ModTime, got.Replay.StartedAt)
	}
	got.ModTime, g.ModTime = time.Time{}, time.Time{}
	got.Replay.StartedAt, g.Replay.StartedAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, g) {
		t.Fatalf("round trip mismatch\n got %+v\nwant %+v", got, g)
	}

	if _, err := idx.Get(ctx, "nope"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatalf("missing id: err = %v, want ErrNotFound", err)
	}

	known, err := idx.Known(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := usecase.FileState{ID: "g1", Size: 1234, ModTime: time.Unix(1700000000, 123456789), AnalysisVersion: 1}
	st, ok := known[g.Path]
	if !ok || st.ID != want.ID || st.Size != want.Size || !st.ModTime.Equal(want.ModTime) || st.AnalysisVersion != want.AnalysisVersion || len(known) != 1 {
		t.Fatalf("Known = %+v, want %s → %+v", known, g.Path, want)
	}
}

func TestUpsert_FailedGameWithoutReplayData(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	g := usecase.GameRecord{ID: "bad", Path: "/r/bad.SC2Replay", Size: 9, ModTime: time.Unix(5, 0), AnalysisVersion: 1,
		Replay: domain.Replay{Status: domain.StatusFailed}, Error: "corrupt header"}
	if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := idx.Get(ctx, "bad")
	if err != nil {
		t.Fatal(err)
	}
	if got.Error != "corrupt header" || got.Replay.Status != domain.StatusFailed || !got.Replay.StartedAt.IsZero() || len(got.Replay.Players) != 0 {
		t.Fatalf("got %+v", got)
	}
	games, total, err := idx.Find(ctx, usecase.GameFilter{})
	if err != nil || total != 1 || len(games) != 1 {
		t.Fatalf("Find = %d games, total %d, err %v", len(games), total, err)
	}
}

func TestUpsert_ReplacesChildren(t *testing.T) {
	idx, path := open(t)
	ctx := context.Background()
	g := game("g1", time.Now(), "A", domain.RaceZerg, "B", domain.RaceTerran)
	ms, snaps, sigs, eng := children()
	if err := idx.Upsert(ctx, g, ms, snaps, sigs, eng); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"players": 2, "milestones": 2, "snapshots": 1, "signals": 1, "engagements": 1, "engagement_losses": 2} {
		if n := count(t, path, table, "g1"); n != want {
			t.Fatalf("%s: %d rows, want %d", table, n, want)
		}
	}
	// Re-upsert with fewer children: old rows are gone, not duplicated.
	g.Replay.Players = g.Replay.Players[:1]
	if err := idx.Upsert(ctx, g, ms[:1], nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"players": 1, "milestones": 1, "snapshots": 0, "signals": 0, "engagements": 0, "engagement_losses": 0} {
		if n := count(t, path, table, "g1"); n != want {
			t.Fatalf("after re-upsert %s: %d rows, want %d", table, n, want)
		}
	}
	// Same path with a new content hash replaces the old game.
	g2 := g
	g2.ID = "g2"
	if err := idx.Upsert(ctx, g2, ms, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Get(ctx, "g1"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatalf("old id still present: %v", err)
	}
	if n := count(t, path, "milestones", "g1"); n != 0 {
		t.Fatalf("old milestones left: %d", n)
	}
}

func TestFind_MatchupFromMePerspective(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	if err := idx.RecomputeMine(ctx, []string{"ClapYouToss"}); err != nil {
		t.Fatal(err)
	}
	// Opponent (Zerg) is player 1; me (Protoss) is player 2 and lost.
	g := game("mine", time.Now(), "Serral", domain.RaceZerg, "<DeVoid>ClapYouToss", domain.RaceProtoss)
	g.IsMine = true
	if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	// A non-mine game: first player (Zerg) perspective.
	other := game("other", time.Now(), "Reynor", domain.RaceZerg, "MaxPax", domain.RaceProtoss)
	other.IsReference = true
	if err := idx.Upsert(ctx, other, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	ids := func(f usecase.GameFilter) []string {
		t.Helper()
		gs, total, err := idx.Find(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		if total != len(gs) {
			t.Fatalf("total %d != %d results", total, len(gs))
		}
		var out []string
		for _, g := range gs {
			out = append(out, g.ID)
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v, want %v", name, got, want)
		}
	}
	eq("PvZ mine", ids(usecase.GameFilter{IsMine: boolp(true), Matchup: "PvZ"}), "mine")
	eq("ZvP mine", ids(usecase.GameFilter{IsMine: boolp(true), Matchup: "ZvP"}))
	eq("pvz lower-case", ids(usecase.GameFilter{IsMine: boolp(true), Matchup: "pvz"}), "mine")
	eq("ZvP reference", ids(usecase.GameFilter{IsReference: boolp(true), Matchup: "ZvP"}), "other")
	eq("PvZ any: mine uses me", ids(usecase.GameFilter{Matchup: "PvZ"}), "mine")
	eq("Result of me", ids(usecase.GameFilter{IsMine: boolp(true), Result: "Loss"}), "mine")
	eq("Result win mine", ids(usecase.GameFilter{IsMine: boolp(true), Result: "Win"}))
	eq("Opponent name", ids(usecase.GameFilter{OpponentName: "serral"}), "mine")
	eq("Opponent race", ids(usecase.GameFilter{OpponentRace: "Protoss"}), "other")
	eq("Opponent race initial", ids(usecase.GameFilter{OpponentRace: "z"}), "mine")
	eq("not mine", ids(usecase.GameFilter{IsMine: boolp(false)}), "other")
	eq("map contains", ids(usecase.GameFilter{Map: "alcyone", IsMine: boolp(true)}), "mine")
	eq("mode", ids(usecase.GameFilter{Mode: "2v2"}))

	if _, _, err := idx.Find(ctx, usecase.GameFilter{Matchup: "Protoss vs Zerg"}); err == nil {
		t.Fatal("bad matchup accepted")
	}
	if _, _, err := idx.Find(ctx, usecase.GameFilter{Order: "random"}); err == nil {
		t.Fatal("bad order accepted")
	}
}

func TestFind_PaginationTotal(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range 5 {
		g := game(string(rune('a'+i)), base.AddDate(0, 0, i), "A", domain.RaceTerran, "B", domain.RaceZerg)
		g.Replay.Duration = domain.LoopFromSeconds(float64(300 + 100*i))
		if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	page := func(f usecase.GameFilter) ([]string, int) {
		t.Helper()
		gs, total, err := idx.Find(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range gs {
			out = append(out, g.ID)
			if len(g.Replay.Players) != 2 {
				t.Fatalf("game %s: %d players loaded", g.ID, len(g.Replay.Players))
			}
		}
		return out, total
	}
	check := func(name string, f usecase.GameFilter, wantTotal int, want ...string) {
		t.Helper()
		got, total := page(f)
		if total != wantTotal || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v total %d, want %v total %d", name, got, total, want, wantTotal)
		}
	}
	check("default date_desc page 1", usecase.GameFilter{Limit: 2}, 5, "e", "d")
	check("page 2", usecase.GameFilter{Limit: 2, Offset: 2}, 5, "c", "b")
	check("past end", usecase.GameFilter{Limit: 2, Offset: 10}, 5)
	check("date_asc", usecase.GameFilter{Order: "date_asc", Limit: 2}, 5, "a", "b")
	check("from/to inclusive", usecase.GameFilter{From: base.AddDate(0, 0, 1), To: base.AddDate(0, 0, 3)}, 3, "d", "c", "b")
	check("duration range", usecase.GameFilter{MinDuration: 400, MaxDuration: 600, Order: "duration_desc"}, 3, "d", "c", "b")
}

func TestRecomputeMine(t *testing.T) {
	idx, path := open(t)
	ctx := context.Background()
	if err := idx.RecomputeMine(ctx, []string{"ClapYouToss"}); err != nil {
		t.Fatal(err)
	}
	g := game("g1", time.Now(), "<DeVoid>ClapYouToss", domain.RaceProtoss, "TossOfACliff", domain.RaceZerg)
	g.IsMine = true
	if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	flags := func() (isMine int, isMe [2]int) {
		t.Helper()
		db := rawDB(t, path)
		if err := db.QueryRow("SELECT is_mine FROM games WHERE id='g1'").Scan(&isMine); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			if err := db.QueryRow("SELECT is_me FROM players WHERE game_id='g1' AND player_id=?", i+1).Scan(&isMe[i]); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	if m, me := flags(); m != 1 || me != [2]int{1, 0} {
		t.Fatalf("after upsert: is_mine %d is_me %v", m, me)
	}
	if err := idx.RecomputeMine(ctx, []string{"tossofacliff"}); err != nil {
		t.Fatal(err)
	}
	if m, me := flags(); m != 1 || me != [2]int{0, 1} {
		t.Fatalf("after rename: is_mine %d is_me %v", m, me)
	}
	if err := idx.RecomputeMine(ctx, []string{"somebody"}); err != nil {
		t.Fatal(err)
	}
	if m, me := flags(); m != 0 || me != [2]int{0, 0} {
		t.Fatalf("after unrelated names: is_mine %d is_me %v", m, me)
	}
	got, err := idx.Get(ctx, "g1")
	if err != nil || got.IsMine {
		t.Fatalf("Get IsMine = %v (%v), want false", got.IsMine, err)
	}
	// The list survives a reopen and is applied to new upserts.
	if err := idx.Close(); err != nil {
		t.Fatal(err)
	}
	idx2, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer idx2.Close()
	g3 := game("g3", time.Now(), "Somebody", domain.RaceTerran, "X", domain.RaceZerg)
	if err := idx2.Upsert(ctx, g3, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := idx2.Get(ctx, "g3"); err != nil || !got.IsMine {
		t.Fatalf("g3 IsMine = %v (%v), want true from stored names", got.IsMine, err)
	}
}

func TestUpsert_IsMineAlwaysFromCurrentNames(t *testing.T) {
	idx, path := open(t)
	ctx := context.Background()
	consistent := func(id string) (isMine, anyMe int) {
		t.Helper()
		db := rawDB(t, path)
		if err := db.QueryRow(`SELECT g.is_mine, EXISTS (SELECT 1 FROM players p WHERE p.game_id = g.id AND p.is_me = 1)
			FROM games g WHERE g.id = ?`, id).Scan(&isMine, &anyMe); err != nil {
			t.Fatal(err)
		}
		if isMine != anyMe {
			t.Fatalf("%s: is_mine %d but any is_me %d", id, isMine, anyMe)
		}
		return
	}
	// No names configured yet: a caller-claimed IsMine is not trusted.
	g := game("early", time.Now(), "Serral", domain.RaceZerg, "ClapYouToss", domain.RaceProtoss)
	g.IsMine = true
	if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m, _ := consistent("early"); m != 0 {
		t.Fatalf("early: is_mine %d before names are set", m)
	}
	if gs, _, err := idx.Find(ctx, usecase.GameFilter{IsMine: boolp(true)}); err != nil || len(gs) != 0 {
		t.Fatalf("Find mine before names: %d games (%v)", len(gs), err)
	}
	// After setting names, new upserts compute is_me (and is_mine) from them.
	if err := idx.RecomputeMine(ctx, []string{"clapyoutoss"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := consistent("early"); m != 1 {
		t.Fatal("early: not mine after RecomputeMine")
	}
	late := game("late", time.Now(), "Serral", domain.RaceZerg, "<DeVoid>ClapYouToss", domain.RaceProtoss)
	if err := idx.Upsert(ctx, late, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m, _ := consistent("late"); m != 1 {
		t.Fatal("late: not mine with names set")
	}
	gs, _, err := idx.Find(ctx, usecase.GameFilter{IsMine: boolp(true), Matchup: "PvZ"})
	if err != nil || len(gs) != 2 {
		t.Fatalf("PvZ mine: %d games (%v), want 2", len(gs), err)
	}
}

func TestRemove(t *testing.T) {
	idx, path := open(t)
	ctx := context.Background()
	ms, snaps, sigs, eng := children()
	for _, id := range []string{"g1", "g2"} {
		if err := idx.Upsert(ctx, game(id, time.Now(), "A", domain.RaceZerg, "B", domain.RaceTerran), ms, snaps, sigs, eng); err != nil {
			t.Fatal(err)
		}
	}
	if err := idx.Remove(ctx, []string{"/replays/g1.SC2Replay", "/not/indexed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Get(ctx, "g1"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatalf("g1 still present: %v", err)
	}
	if _, err := idx.Get(ctx, "g2"); err != nil {
		t.Fatalf("g2 removed: %v", err)
	}
	for _, table := range []string{"players", "milestones", "snapshots", "signals", "engagements", "engagement_losses"} {
		if n := count(t, path, table, "g1"); n != 0 {
			t.Fatalf("%s: %d rows left for g1", table, n)
		}
		if n := count(t, path, table, "g2"); n == 0 {
			t.Fatalf("%s: g2 rows removed", table)
		}
	}
}

func TestSchema_DocumentsEveryColumn(t *testing.T) {
	idx, path := open(t)
	db := rawDB(t, path)
	doc := idx.Schema()
	if doc.Version != 1 {
		t.Fatalf("version %d", doc.Version)
	}
	documented := map[string]map[string]string{}
	for _, tb := range doc.Tables {
		if tb.Description == "" {
			t.Errorf("table %s: no description", tb.Name)
		}
		documented[tb.Name] = map[string]string{}
		for _, c := range tb.Columns {
			if c.Type == "" {
				t.Errorf("%s.%s: no type", tb.Name, c.Name)
			}
			documented[tb.Name][c.Name] = c.Description
		}
	}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	rows.Close()
	if len(tables) != len(doc.Tables) {
		t.Errorf("db has tables %v, schema documents %d", tables, len(doc.Tables))
	}
	for _, tb := range tables {
		cols, ok := documented[tb]
		if !ok {
			t.Errorf("table %s undocumented", tb)
			continue
		}
		info, err := db.Query("SELECT name FROM pragma_table_info(?)", tb)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for info.Next() {
			var c string
			if err := info.Scan(&c); err != nil {
				t.Fatal(err)
			}
			n++
			if cols[c] == "" {
				t.Errorf("%s.%s: no description", tb, c)
			}
		}
		info.Close()
		if n != len(cols) {
			t.Errorf("%s: %d columns in db, %d documented", tb, n, len(cols))
		}
	}
}

func TestSchema_ExamplesRun(t *testing.T) {
	idx, path := open(t)
	ctx := context.Background()
	if err := idx.RecomputeMine(ctx, []string{"ClapYouToss"}); err != nil {
		t.Fatal(err)
	}
	ms, snaps, sigs, eng := children()
	if err := idx.Upsert(ctx, game("g1", time.Now(), "ClapYouToss", domain.RaceProtoss, "B", domain.RaceZerg), ms, snaps, sigs, eng); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, path)
	doc := idx.Schema()
	if len(doc.Examples) < 3 {
		t.Fatalf("%d examples", len(doc.Examples))
	}
	for _, q := range doc.Examples {
		rows, err := db.Query(q)
		if err != nil {
			t.Errorf("example fails: %v\n%s", err, q)
			continue
		}
		for rows.Next() {
		}
		if err := rows.Err(); err != nil {
			t.Errorf("example fails: %v\n%s", err, q)
		}
		rows.Close()
	}
}

func TestTask11Stubs(t *testing.T) {
	idx, _ := open(t)
	if _, err := idx.MetricValues(context.Background(), usecase.MetricQuery{}); err == nil {
		t.Error("MetricValues: want not-implemented error")
	}
	if _, err := idx.Query(context.Background(), "SELECT 1"); err == nil {
		t.Error("Query: want not-implemented error")
	}
}
