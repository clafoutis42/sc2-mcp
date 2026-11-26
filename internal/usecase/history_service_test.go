package usecase_test

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

type histGame struct {
	id       string
	day      int
	myRace   domain.Race
	oppRace  domain.Race
	mapName  string
	result   domain.Result
	thirdAt  float64 // 0 = no townhall_3 milestone
	refGame  bool
	oppName  string
	failed   bool
	duration float64
}

// historyFixture indexes games where "Me" is player 1.
func historyFixture(t *testing.T, games []histGame) *usecase.HistoryService {
	t.Helper()
	idx, err := sqlite.Open(filepath.Join(t.TempDir(), "idx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { idx.Close() })
	ctx := context.Background()
	if err := idx.RecomputeMine(ctx, []string{"Me"}); err != nil {
		t.Fatal(err)
	}
	for _, g := range games {
		opp := g.oppName
		if opp == "" {
			opp = "Opp"
		}
		other := domain.ResultLoss
		if g.result == domain.ResultLoss {
			other = domain.ResultWin
		}
		dur := g.duration
		if dur == 0 {
			dur = 600
		}
		status := domain.StatusOK
		if g.failed {
			status = domain.StatusFailed
		}
		rec := usecase.GameRecord{
			ID: g.id, Path: "/r/" + g.id + ".SC2Replay", ModTime: time.Unix(1, 0), IsReference: g.refGame, AnalysisVersion: 1,
			Replay: domain.Replay{
				Map: g.mapName, StartedAt: time.Date(2026, time.Month(1+g.day/31), 1+g.day%31, 20, 0, 0, 0, time.UTC),
				Duration: domain.LoopFromSeconds(dur), Mode: domain.Mode1v1, Status: status,
				Players: []domain.Player{
					{ID: 1, Name: "Me", Race: g.myRace, Team: 1, Result: g.result, APM: 100},
					{ID: 2, Name: opp, Race: g.oppRace, Team: 2, Result: other, APM: 200},
				},
			},
		}
		var ms []domain.Milestone
		if g.thirdAt > 0 {
			ms = append(ms, domain.Milestone{Player: 1, Key: "townhall_3", Loop: domain.LoopFromSeconds(g.thirdAt)})
		}
		if err := idx.Upsert(ctx, rec, ms, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	return usecase.NewHistoryService(idx, nil)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestMetric_WinRateSummary(t *testing.T) {
	h := historyFixture(t, []histGame{
		{id: "a", day: 1, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultWin},
		{id: "b", day: 2, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultLoss},
		{id: "c", day: 3, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, result: domain.ResultWin},
		{id: "d", day: 4, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, result: domain.ResultWin},
		{id: "e", day: 5, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, result: domain.ResultTie},
		{id: "f", day: 6, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, failed: true, result: domain.ResultWin},
	})
	st, err := h.Stats(context.Background(), usecase.MetricQuery{Metric: "win_rate"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Metric != "win_rate" || st.Overall.Count != 4 || !near(st.Overall.Mean, 0.75) || st.Overall.Min != 0 || st.Overall.Max != 1 {
		t.Fatalf("overall = %+v", st.Overall)
	}
	if st.Groups["_missing"].Count != 1 { // the tie
		t.Fatalf("groups = %+v", st.Groups)
	}
	if len(st.Values) != 4 || st.Truncated {
		t.Fatalf("values = %+v, truncated %v", st.Values, st.Truncated)
	}
	for _, v := range st.Values {
		if math.IsNaN(v.Value) || v.GameID == "e" || v.GameID == "f" {
			t.Fatalf("value %+v must not be listed", v)
		}
	}
}

func TestMetric_MissingExcluded(t *testing.T) {
	h := historyFixture(t, []histGame{
		{id: "a", day: 1, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultWin, thirdAt: 200},
		{id: "b", day: 2, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultLoss, thirdAt: 300},
		{id: "c", day: 3, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultLoss},
		{id: "d", day: 4, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultLoss},
	})
	st, err := h.Stats(context.Background(), usecase.MetricQuery{Metric: "townhall_time", Param: "3"}, "result")
	if err != nil {
		t.Fatal(err)
	}
	if st.Param != "3" || st.Overall.Count != 2 || !near(st.Overall.Mean, 250) || !near(st.Overall.Median, 250) {
		t.Fatalf("overall = %+v", st.Overall)
	}
	if st.Groups["_missing"].Count != 2 || st.Groups["Win"].Count != 1 || !near(st.Groups["Loss"].Mean, 300) || len(st.Groups) != 3 {
		t.Fatalf("groups = %+v", st.Groups)
	}
	if len(st.Values) != 2 || st.Values[0].GameID != "b" || st.Values[1].GameID != "a" {
		t.Fatalf("values = %+v", st.Values)
	}
}

func TestStats_GroupByMatchup(t *testing.T) {
	h := historyFixture(t, []histGame{
		{id: "a", day: 1, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, mapName: "Alcyone LE", result: domain.ResultWin, thirdAt: 200},
		{id: "b", day: 2, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, mapName: "Alcyone LE", result: domain.ResultLoss, thirdAt: 240},
		{id: "c", day: 40, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, mapName: "Ruby Rock LE", result: domain.ResultWin, thirdAt: 300},
		{id: "d", day: 41, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, mapName: "Alcyone LE", result: domain.ResultWin},
	})
	ctx := context.Background()
	q := usecase.MetricQuery{Metric: "townhall_time", Param: "3"}
	st, err := h.Stats(ctx, q, "matchup")
	if err != nil {
		t.Fatal(err)
	}
	pvz, pvt := st.Groups["PvZ"], st.Groups["PvT"]
	if pvz.Count != 2 || !near(pvz.Mean, 220) || pvt.Count != 1 || !near(pvt.Mean, 300) || st.Groups["_missing"].Count != 1 || len(st.Groups) != 3 {
		t.Fatalf("groups = %+v", st.Groups)
	}
	if st.Overall.Count != 3 {
		t.Fatalf("overall = %+v", st.Overall)
	}

	st, err = h.Stats(ctx, q, "map")
	if err != nil || st.Groups["Alcyone LE"].Count != 2 || st.Groups["Ruby Rock LE"].Count != 1 {
		t.Fatalf("by map: %+v %v", st.Groups, err)
	}
	st, err = h.Stats(ctx, q, "month")
	if err != nil || st.Groups["2026-01"].Count != 2 || st.Groups["2026-02"].Count != 1 {
		t.Fatalf("by month: %+v %v", st.Groups, err)
	}
	st, err = h.Stats(ctx, q, "")
	if err != nil || len(st.Groups) != 1 || st.Groups["_missing"].Count != 1 {
		t.Fatalf("no group_by: %+v %v", st.Groups, err)
	}

	_, err = h.Stats(ctx, q, "opponent")
	if err == nil || !strings.Contains(err.Error(), "matchup") {
		t.Fatalf("unknown group_by: err = %v", err)
	}
}

func TestStats_ValuesPaged(t *testing.T) {
	var games []histGame
	for i := range 60 {
		games = append(games, histGame{id: string(rune('A'+i/26)) + string(rune('a'+i%26)), day: 1 + i, myRace: domain.RaceZerg, oppRace: domain.RaceZerg, result: domain.ResultWin})
	}
	h := historyFixture(t, games)
	ctx := context.Background()
	st, err := h.Stats(ctx, usecase.MetricQuery{Metric: "apm"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Overall.Count != 60 || len(st.Values) != 50 || !st.Truncated {
		t.Fatalf("default limit: count %d, %d values, truncated %v", st.Overall.Count, len(st.Values), st.Truncated)
	}
	st, err = h.Stats(ctx, usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Limit: 5, Offset: 57}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Overall.Count != 60 || len(st.Values) != 3 || st.Truncated {
		t.Fatalf("last page: count %d, %d values, truncated %v", st.Overall.Count, len(st.Values), st.Truncated)
	}
	st, err = h.Stats(ctx, usecase.MetricQuery{Metric: "apm", Filter: usecase.GameFilter{Limit: 10000}}, "")
	if err != nil || len(st.Values) != 60 || st.Truncated {
		t.Fatalf("big limit: %d values, truncated %v, err %v", len(st.Values), st.Truncated, err)
	}
}

func TestStats_UnknownMetric(t *testing.T) {
	h := historyFixture(t, nil)
	_, err := h.Stats(context.Background(), usecase.MetricQuery{Metric: "time_of_3rd_base"}, "")
	if err == nil {
		t.Fatal("want error")
	}
	for _, n := range usecase.MetricNames() {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("error %q does not list %s", err, n)
		}
	}
}

func TestHistory_FindSchemaQuery(t *testing.T) {
	h := historyFixture(t, []histGame{
		{id: "a", day: 1, myRace: domain.RaceProtoss, oppRace: domain.RaceZerg, result: domain.ResultWin},
		{id: "b", day: 2, myRace: domain.RaceProtoss, oppRace: domain.RaceTerran, result: domain.ResultWin},
	})
	ctx := context.Background()
	games, total, err := h.FindGames(ctx, usecase.GameFilter{Matchup: "PvT"})
	if err != nil || total != 1 || len(games) != 1 || games[0].ID != "b" {
		t.Fatalf("FindGames = %+v, %d, %v", games, total, err)
	}
	if doc := h.Schema(); len(doc.Tables) == 0 || doc.Version == 0 {
		t.Fatalf("schema = %+v", doc)
	}
	res, err := h.Query(ctx, "SELECT COUNT(*) AS n FROM games")
	if err != nil || res.Rows[0][0] != int64(2) {
		t.Fatalf("Query = %+v, %v", res, err)
	}
	if _, err := h.Query(ctx, "DELETE FROM games"); err == nil {
		t.Fatal("DELETE: want error")
	}
}
