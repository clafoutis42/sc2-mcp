package sqlite_test

import (
	"context"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

func secs(s float64) domain.Loop { return domain.LoopFromSeconds(s) }

func day(d int) time.Time { return time.Date(2026, 11, d, 20, 0, 0, 0, time.UTC) }

// metricFixture indexes:
//   - m1 (mine, Nov 1): ClapYouToss P (1, Win) vs Serral Z (2, Loss), 600 s, rich derived rows.
//   - m2 (mine, Nov 2): ClapYouToss P (1, Loss) vs Maru T (2, Win), 300 s, no milestones.
//   - r1 (reference, Nov 3): Serral Z (1, Win) vs Maru T (2, Loss).
//   - r2 (reference, Nov 4): Reynor Z (1, Win) vs Dark Z (2, Loss).
//   - bad (failed parse, Nov 5) with players and milestones that must never be read.
func metricFixture(t *testing.T) *sqlite.Index {
	t.Helper()
	idx, _ := open(t)
	ctx := context.Background()
	if err := idx.RecomputeMine(ctx, []string{"ClapYouToss"}); err != nil {
		t.Fatal(err)
	}
	up := func(g usecase.GameRecord, ms []domain.Milestone, snaps []domain.Snapshot, sigs []domain.Signal, eng []domain.Engagement) {
		t.Helper()
		if err := idx.Upsert(ctx, g, ms, snaps, sigs, eng); err != nil {
			t.Fatal(err)
		}
	}

	m1 := game("m1", day(1), "<DeVoid>ClapYouToss", domain.RaceProtoss, "Serral", domain.RaceZerg)
	up(m1,
		[]domain.Milestone{
			{Player: 1, Key: "townhall_2", Loop: secs(60)}, {Player: 1, Key: "townhall_3", Loop: secs(180)},
			{Player: 2, Key: "townhall_3", Loop: secs(120)},
			{Player: 1, Key: "first:Stalker", Loop: secs(200)}, {Player: 1, Key: "upgrade:WarpGateResearch", Loop: secs(250)},
		},
		[]domain.Snapshot{
			{Player: 1, Minute: 6, Workers: 40, Bank: 300, ArmyValue: 1000},
			{Player: 2, Minute: 6, Workers: 55, Bank: 900, ArmyValue: 400},
		},
		[]domain.Signal{
			{Kind: domain.SignalSupplyBlocked, Player: 1, Start: secs(100), End: secs(110), Magnitude: 10},
			{Kind: domain.SignalSupplyBlocked, Player: 1, Start: secs(350), End: secs(370), Magnitude: 20}, // clipped to 10 s before 6:00
			{Kind: domain.SignalSupplyBlocked, Player: 1, Start: secs(400), End: secs(420), Magnitude: 20}, // after 6:00
			{Kind: domain.SignalBankHigh, Player: 1, Start: secs(10), End: secs(300), Magnitude: 2000},     // other kind
			{Kind: domain.SignalSupplyBlocked, Player: 2, Start: secs(50), End: secs(80), Magnitude: 30},   // other player
		},
		[]domain.Engagement{
			{Start: secs(300), End: secs(320), Players: []int{1, 2}, Losses: []domain.Loss{{Player: 1, Minerals: 100, Gas: 25}, {Player: 2, Minerals: 300, Gas: 100}}},
			{Start: secs(340), End: secs(350), Players: []int{1, 2}, Losses: []domain.Loss{{Player: 1, Minerals: 50, Gas: 0}}},
			{Start: secs(400), End: secs(420), Players: []int{1, 2}, Losses: []domain.Loss{{Player: 1, Minerals: 1000, Gas: 500}}}, // after 6:00
		})

	m2 := game("m2", day(2), "ClapYouToss", domain.RaceProtoss, "Maru", domain.RaceTerran)
	m2.Replay.Duration = secs(300)
	m2.Replay.Players[0].Result, m2.Replay.Players[1].Result = domain.ResultLoss, domain.ResultWin
	m2.Replay.Players[0].APM = 120
	up(m2, nil, nil, nil, nil)

	r1 := game("r1", day(3), "Serral", domain.RaceZerg, "Maru", domain.RaceTerran)
	r1.IsReference = true
	up(r1, []domain.Milestone{{Player: 1, Key: "townhall_3", Loop: secs(130)}, {Player: 2, Key: "townhall_3", Loop: secs(240)}}, nil, nil, nil)

	r2 := game("r2", day(4), "Reynor", domain.RaceZerg, "Dark", domain.RaceZerg)
	r2.IsReference = true
	up(r2, []domain.Milestone{{Player: 1, Key: "townhall_3", Loop: secs(140)}, {Player: 2, Key: "townhall_3", Loop: secs(150)}}, nil, nil, nil)

	bad := game("bad", day(5), "ClapYouToss", domain.RaceProtoss, "Serral", domain.RaceZerg)
	bad.Replay.Status = domain.StatusFailed
	bad.IsReference = true
	up(bad, []domain.Milestone{{Player: 1, Key: "townhall_3", Loop: secs(1)}, {Player: 2, Key: "townhall_3", Loop: secs(1)}}, nil, nil, nil)
	return idx
}

func metric(t *testing.T, idx *sqlite.Index, q usecase.MetricQuery) []usecase.MetricValue {
	t.Helper()
	vals, err := idx.MetricValues(context.Background(), q)
	if err != nil {
		t.Fatalf("MetricValues(%+v): %v", q, err)
	}
	return vals
}

// byGame maps "gameID/player" to value; NaN (missing) values are kept.
func byGame(vals []usecase.MetricValue) map[string]float64 {
	out := map[string]float64{}
	for _, v := range vals {
		out[v.GameID+"/"+v.Player] = v.Value
	}
	return out
}

func eqVals(t *testing.T, what string, got []usecase.MetricValue, want map[string]float64) {
	t.Helper()
	g := byGame(got)
	if len(g) != len(want) || len(got) != len(want) {
		t.Fatalf("%s: got %v, want %v", what, g, want)
	}
	for k, w := range want {
		v, ok := g[k]
		if !ok || !(math.Abs(v-w) < 1e-9 || math.IsNaN(v) && math.IsNaN(w)) {
			t.Fatalf("%s: got %v, want %v", what, g, want)
		}
	}
}

func TestMetric_TownhallTime(t *testing.T) {
	idx := metricFixture(t)
	vals := metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "3"})
	// Me by default; newest first; m2 has no 3rd base (NaN = missing).
	eqVals(t, "townhall_time 3", vals, map[string]float64{"m2/ClapYouToss": math.NaN(), "m1/<DeVoid>ClapYouToss": 180})
	if vals[0].GameID != "m2" || vals[1].GameID != "m1" {
		t.Fatalf("order: %+v", vals)
	}
	v := vals[1]
	if v.Matchup != "PvZ" || v.Map != "Alcyone LE" || v.Result != "Win" || !v.PlayedAt.Equal(day(1)) {
		t.Fatalf("m1 value fields: %+v", v)
	}
	eqVals(t, "townhall_time 2", metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "2", Players: usecase.PlayerSelector{Me: true}}),
		map[string]float64{"m2/ClapYouToss": math.NaN(), "m1/<DeVoid>ClapYouToss": 60})

	for _, p := range []string{"", "1", "5", "x"} {
		if _, err := idx.MetricValues(context.Background(), usecase.MetricQuery{Metric: "townhall_time", Param: p}); err == nil {
			t.Errorf("townhall_time param %q: want error", p)
		}
	}
}

func TestMetric_AllMetrics(t *testing.T) {
	idx := metricFixture(t)
	me := func(m1, m2 float64) map[string]float64 {
		return map[string]float64{"m1/<DeVoid>ClapYouToss": m1, "m2/ClapYouToss": m2}
	}
	nan := math.NaN()
	for _, tc := range []struct {
		metric, param string
		want          map[string]float64
	}{
		{"win_rate", "", me(1, 0)},
		{"apm", "", me(150, 120)},
		{"duration", "", me(600, 300)},
		{"first_time", "Stalker", me(200, nan)},
		{"first_time", "stalker", me(200, nan)}, // case-insensitive
		{"upgrade_time", "WarpGateResearch", me(250, nan)},
		{"workers_at", "6", me(40, nan)},
		{"army_value_at", "6", me(1000, nan)},
		{"bank_at", "6", me(300, nan)},
		{"supply_blocked_seconds", "6", me(20, nan)}, // m2 lasted 300 s < 6:00
		{"supply_blocked_seconds", "2", me(10, 0)},
		{"supply_blocked_seconds", "0", me(0, 0)},
		{"engagement_losses", "6", me(175, nan)},
		{"engagement_losses", "5", me(0, 0)}, // fights starting at 300 s are not before 5:00
		{"engagement_losses", "10", me(1675, nan)},
	} {
		eqVals(t, tc.metric+" "+tc.param, metric(t, idx, usecase.MetricQuery{Metric: tc.metric, Param: tc.param}), tc.want)
	}
}

func TestMetric_WinRateTieExcluded(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	if err := idx.RecomputeMine(ctx, []string{"me"}); err != nil {
		t.Fatal(err)
	}
	g := game("tie", day(1), "Me", domain.RaceTerran, "B", domain.RaceZerg)
	g.Replay.Players[0].Result = domain.ResultTie
	if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	eqVals(t, "win_rate tie", metric(t, idx, usecase.MetricQuery{Metric: "win_rate"}), map[string]float64{"tie/Me": math.NaN()})
}

func TestMetric_PlayerSelectorRace(t *testing.T) {
	idx := metricFixture(t)
	ref := boolp(true)
	for _, race := range []string{"Z", "zerg"} {
		vals := metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "3", Players: usecase.PlayerSelector{Race: race}, Filter: usecase.GameFilter{IsReference: ref}})
		eqVals(t, "race "+race, vals, map[string]float64{"r1/Serral": 130, "r2/Reynor": 140, "r2/Dark": 150})
		for _, v := range vals {
			if v.GameID == "r1" && (v.Matchup != "ZvT" || v.Result != "Win") || v.GameID == "r2" && v.Matchup != "ZvZ" {
				t.Fatalf("value fields from the selected player's perspective: %+v", v)
			}
		}
	}
	// Without a filter, every Zerg player of every parsed game.
	eqVals(t, "all zerg", metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "3", Players: usecase.PlayerSelector{Race: "Zerg"}}),
		map[string]float64{"m1/Serral": 120, "r1/Serral": 130, "r2/Reynor": 140, "r2/Dark": 150})
	if _, err := idx.MetricValues(context.Background(), usecase.MetricQuery{Metric: "apm", Players: usecase.PlayerSelector{Race: "Elf"}}); err == nil {
		t.Fatal("unknown race: want error")
	}
}

func TestMetric_PlayerSelectorName(t *testing.T) {
	idx := metricFixture(t)
	eqVals(t, "name", metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "3", Players: usecase.PlayerSelector{Name: "<Clan>SERRAL"}}),
		map[string]float64{"m1/Serral": 120, "r1/Serral": 130})
	eqVals(t, "name+race", metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "3", Players: usecase.PlayerSelector{Name: "maru", Race: "T"}}),
		map[string]float64{"m2/Maru": math.NaN(), "r1/Maru": 240})
}

func TestMetric_UsesFindFilters(t *testing.T) {
	idx := metricFixture(t)
	eqVals(t, "PvZ", metric(t, idx, usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Matchup: "PvZ"}}),
		map[string]float64{"m1/<DeVoid>ClapYouToss": 150})
	eqVals(t, "loss", metric(t, idx, usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Result: "loss"}}),
		map[string]float64{"m2/ClapYouToss": 120})
	eqVals(t, "from", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: usecase.PlayerSelector{Race: "Z"}, Filter: usecase.GameFilter{From: day(4)}}),
		map[string]float64{"r2/Reynor": 150, "r2/Dark": 180})
	eqVals(t, "date_asc", metric(t, idx, usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Order: "date_asc"}}),
		map[string]float64{"m1/<DeVoid>ClapYouToss": 150, "m2/ClapYouToss": 120})
	if v := metric(t, idx, usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Order: "date_asc"}}); v[0].GameID != "m1" {
		t.Fatalf("date_asc order: %+v", v)
	}
	if _, err := idx.MetricValues(context.Background(), usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Matchup: "PvX"}}); err == nil {
		t.Fatal("bad matchup filter: want error")
	}
}

func TestMetric_FailedParseExcluded(t *testing.T) {
	idx := metricFixture(t)
	for _, v := range metric(t, idx, usecase.MetricQuery{Metric: "townhall_time", Param: "3", Players: usecase.PlayerSelector{Race: "P"}}) {
		if v.GameID == "bad" {
			t.Fatalf("failed game read: %+v", v)
		}
	}
}

func TestMetric_UnknownMetricAndBadParams(t *testing.T) {
	idx := metricFixture(t)
	_, err := idx.MetricValues(context.Background(), usecase.MetricQuery{Metric: "time_of_3rd_base"})
	if err == nil {
		t.Fatal("unknown metric: want error")
	}
	names := usecase.MetricNames()
	sort.Strings(names)
	for _, n := range names {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("unknown metric error %q does not list %s", err, n)
		}
	}
	for _, q := range []usecase.MetricQuery{
		{Metric: "first_time"}, {Metric: "upgrade_time", Param: " "},
		{Metric: "workers_at"}, {Metric: "bank_at", Param: "-1"}, {Metric: "army_value_at", Param: "6m"},
		{Metric: "supply_blocked_seconds", Param: "1.5"}, {Metric: "engagement_losses"},
	} {
		if _, err := idx.MetricValues(context.Background(), q); err == nil {
			t.Errorf("%+v: want error", q)
		}
	}
}

// TestMetric_FiltersFromSelectedPlayer: matchup, result and opponent filters
// are judged from the selected player, whichever slot that player is in.
func TestMetric_FiltersFromSelectedPlayer(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	// x1: Zerg in slot 1 (Loss), Protoss in slot 2 (Win).
	x1 := game("x1", day(1), "Serral", domain.RaceZerg, "Stats", domain.RaceProtoss)
	x1.IsReference = true
	x1.Replay.Players[0].Result, x1.Replay.Players[1].Result = domain.ResultLoss, domain.ResultWin
	// x2: Protoss in slot 1 (Loss), Zerg in slot 2 (Win).
	x2 := game("x2", day(2), "Stats", domain.RaceProtoss, "Dark", domain.RaceZerg)
	x2.IsReference = true
	x2.Replay.Players[0].Result, x2.Replay.Players[1].Result = domain.ResultLoss, domain.ResultWin
	for _, g := range []usecase.GameRecord{x1, x2} {
		if err := idx.Upsert(ctx, g, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	protoss := usecase.PlayerSelector{Race: "Protoss"}
	both := map[string]float64{"x1/Stats": 180, "x2/Stats": 150}
	eqVals(t, "P PvZ", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: protoss, Filter: usecase.GameFilter{Matchup: "PvZ"}}), both)
	eqVals(t, "P ZvP", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: protoss, Filter: usecase.GameFilter{Matchup: "ZvP"}}), map[string]float64{})
	eqVals(t, "P opp Zerg", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: protoss, Filter: usecase.GameFilter{OpponentRace: "Z"}}), both)
	eqVals(t, "P opp Dark", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: protoss, Filter: usecase.GameFilter{OpponentName: "Dark"}}),
		map[string]float64{"x2/Stats": 150})
	win := metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: protoss, Filter: usecase.GameFilter{Result: "Win"}})
	eqVals(t, "P win", win, map[string]float64{"x1/Stats": 180})
	if win[0].Result != "Win" || win[0].Matchup != "PvZ" {
		t.Fatalf("value fields: %+v", win[0])
	}
	eqVals(t, "P loss", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: protoss, Filter: usecase.GameFilter{Result: "Loss"}}),
		map[string]float64{"x2/Stats": 150})
	eqVals(t, "Z win", metric(t, idx, usecase.MetricQuery{Metric: "apm", Players: usecase.PlayerSelector{Race: "Z"}, Filter: usecase.GameFilter{Result: "Win", Matchup: "ZvP"}}),
		map[string]float64{"x2/Dark": 180})
}
