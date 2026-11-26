package mcp

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

const schemaContract = `The schema is a versioned contract (schema_version); access is read-only: ` +
	`one SELECT or WITH statement, at most 500 rows (truncated:true beyond), 10s timeout.`

func (t *tools) addHistoryTools(s *sdk.Server) {
	addTool(s, "index_replays", `(Re)index replays incrementally (new or changed files only; vanished files are removed `+
		`on a run over the configured folders). Without dir, indexes the configured replay and reference folders; with dir, `+
		`indexes that folder too (its games are not reference games). Waits for the run to finish and returns counts: new, updated, `+
		`removed, failed (with reasons, e.g. unsupported build). An index run starts automatically at startup; `+
		`if one is running this fails: poll get_index_status instead.`, t.index)
	addTool(s, "get_index_status", `Indexer progress or last run (running, done/total, new, updated, removed, failed with `+
		`reasons) and the number of indexed games: all, mine, reference.`, t.indexStatus)
	addTool(s, "find_games", `Search indexed games, newest first by default; returns summaries with game_id for the `+
		`single-game tools. Filters combine (AND). matchup (e.g. "PvZ") and result are from my perspective in my games `+
		`(else from the lowest player id); opponent_name must equal the opponent's full name (clan tag and case ignored, `+
		`no partial match); map matches a substring. Paginated: limit default 50, max 500, offset; total and truncated tell when more exist.`, t.findGames)
	addTool(s, "history_stats", `A metric across indexed games for selected players: count/mean/median/p25/p75/min/max, `+
		`optionally per group (group_by matchup, map, month or result), plus one page of per-game values (newest first). `+
		`Metrics (param in brackets): win_rate (1 win, 0 loss; mean = win rate), apm, duration (s), `+
		`townhall_time [2, 3 or 4] (s, construction START of that town hall), first_time [unit or structure type, e.g. `+
		`"Stalker"] (s, first of that type), upgrade_time [upgrade name, e.g. "WarpGateResearch"] (s, upgrade COMPLETION), `+
		`workers_at / army_value_at / bank_at [minute] (snapshot at that whole minute), supply_blocked_seconds [minute] `+
		`(blocked seconds before that minute), engagement_losses [minute] (minerals+gas lost in fights starting before it). `+
		`Player-games without a value are counted in missing and excluded from summaries: e.g. a milestone never reached, `+
		`a Tie, and games shorter than the minute for every minute-param metric. `+
		`Players: default "me"; or a name, and/or a race (e.g. race "Zerg" with player "any" = every Zerg player, useful for reference games).`, t.historyStats)
	addTool(s, "describe_index_schema", `Tables, columns (with meanings and units), and example queries of the game index, `+
		`for query_index. `+schemaContract, t.describeSchema)
	addTool(s, "query_index", `Run read-only SQL over the game index (see describe_index_schema first). `+schemaContract+
		` Use it for questions find_games/history_stats can't answer.`, t.query)
}

// --- index ---

type indexIn struct {
	Dir string `json:"dir,omitempty" jsonschema:"an extra folder to index; default only the configured folders"`
}

type failureOut struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type gameCounts struct {
	All       int `json:"all"`
	Mine      int `json:"mine"`
	Reference int `json:"reference"`
}

type indexStatusOut struct {
	Running    bool         `json:"running"`
	StartedAt  string       `json:"started_at,omitempty"`
	FinishedAt string       `json:"finished_at,omitempty"`
	Total      int          `json:"total" jsonschema:"replay files found by the current or last run"`
	Done       int          `json:"done"`
	New        int          `json:"new"`
	Updated    int          `json:"updated"`
	Removed    int          `json:"removed"`
	Failed     int          `json:"failed"`
	Failures   []failureOut `json:"failures" jsonschema:"last 50 failures of the run"`
	Games      gameCounts   `json:"games" jsonschema:"games in the index"`
}

func statusOut(st usecase.IndexStatus) indexStatusOut {
	ts := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	out := indexStatusOut{
		Running: st.Running, StartedAt: ts(st.StartedAt), FinishedAt: ts(st.FinishedAt), Total: st.Total, Done: st.Done,
		New: st.New, Updated: st.Updated, Removed: st.Removed, Failed: st.Failed, Failures: []failureOut{},
		Games: gameCounts{All: st.Counts.All, Mine: st.Counts.Mine, Reference: st.Counts.Reference},
	}
	for _, f := range st.Failures {
		out.Failures = append(out.Failures, failureOut{Path: f.Path, Reason: f.Reason})
	}
	return out
}

func (t *tools) index(ctx context.Context, in indexIn) (indexStatusOut, error) {
	if t.ix.Status(ctx).Running {
		return indexStatusOut{}, fmt.Errorf("an index run is already in progress; poll get_index_status")
	}
	st, err := t.ix.Run(ctx, in.Dir)
	if err != nil {
		if strings.Contains(err.Error(), "already running") {
			return indexStatusOut{}, fmt.Errorf("an index run is already in progress; poll get_index_status")
		}
		return indexStatusOut{}, fmt.Errorf("index run failed: %w", err)
	}
	return statusOut(st), nil
}

type indexStatusIn struct{}

func (t *tools) indexStatus(ctx context.Context, _ indexStatusIn) (indexStatusOut, error) {
	return statusOut(t.ix.Status(ctx)), nil
}

// --- filters ---

type filterArgs struct {
	IsMine       *bool   `json:"is_mine,omitempty" jsonschema:"true: only games one of my configured players played; false: only others'"`
	IsReference  *bool   `json:"is_reference,omitempty" jsonschema:"true: only games from the reference (pro) folders"`
	Matchup      string  `json:"matchup,omitempty" jsonschema:"e.g. PvZ (race initials T/P/Z/R), from my perspective in my games"`
	Mode         string  `json:"mode,omitempty" jsonschema:"1v1, 2v2, 3v3, 4v4, FFA, vsAI, arcade or other"`
	Map          string  `json:"map,omitempty" jsonschema:"map name substring, case-insensitive"`
	Result       string  `json:"result,omitempty" jsonschema:"Win, Loss, Tie: my result in my games"`
	OpponentName string  `json:"opponent_name,omitempty" jsonschema:"opponent's full name (clan tag and case ignored; no partial match)"`
	OpponentRace string  `json:"opponent_race,omitempty" jsonschema:"Terran, Protoss, Zerg, Random or an initial"`
	From         string  `json:"from,omitempty" jsonschema:"played on or after this date: YYYY-MM-DD (UTC) or RFC 3339"`
	To           string  `json:"to,omitempty" jsonschema:"played on or before this date: YYYY-MM-DD (UTC, whole day included) or RFC 3339"`
	MinDuration  TimeArg `json:"min_duration,omitempty" jsonschema:"minimum game length, m:ss or seconds"`
	MaxDuration  TimeArg `json:"max_duration,omitempty" jsonschema:"maximum game length, m:ss or seconds"`
	Order        string  `json:"order,omitempty" jsonschema:"date_desc (default), date_asc, duration_desc or duration_asc"`
}

func parseDate(s string, endOfDay bool) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad date %q: use YYYY-MM-DD or RFC 3339", s)
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Second)
	}
	return t, nil
}

func (a filterArgs) filter() (usecase.GameFilter, error) {
	from, err := parseDate(a.From, false)
	if err != nil {
		return usecase.GameFilter{}, err
	}
	to, err := parseDate(a.To, true)
	if err != nil {
		return usecase.GameFilter{}, err
	}
	return usecase.GameFilter{
		IsMine: a.IsMine, IsReference: a.IsReference, Matchup: a.Matchup, Mode: a.Mode, Map: a.Map, Result: a.Result,
		OpponentName: a.OpponentName, OpponentRace: a.OpponentRace, From: from, To: to,
		MinDuration: a.MinDuration.Seconds, MaxDuration: a.MaxDuration.Seconds, Order: a.Order,
	}, nil
}

type pageArgs struct {
	Limit  int `json:"limit,omitempty" jsonschema:"page size; default 50, max 500"`
	Offset int `json:"offset,omitempty" jsonschema:"number of results to skip"`
}

func (p pageArgs) check() error {
	if p.Limit < 0 || p.Offset < 0 {
		return fmt.Errorf("limit and offset must not be negative")
	}
	return nil
}

// --- find_games ---

type findGamesIn struct {
	filterArgs
	pageArgs
}

type gamePlayer struct {
	PlayerRef
	Team   int    `json:"team"`
	Result string `json:"result"`
}

type gameSummary struct {
	GameID      string       `json:"game_id"`
	PlayedAt    string       `json:"played_at,omitempty"`
	Map         string       `json:"map"`
	Mode        string       `json:"mode"`
	Duration    Time         `json:"duration"`
	Matchup     string       `json:"matchup,omitempty" jsonschema:"from my perspective in my games, else from the lowest player id"`
	Status      string       `json:"status" jsonschema:"ok, best_effort or failed"`
	Error       string       `json:"error,omitempty" jsonschema:"why the parse failed"`
	IsMine      bool         `json:"is_mine"`
	IsReference bool         `json:"is_reference"`
	Players     []gamePlayer `json:"players"`
}

type findGamesOut struct {
	Games     []gameSummary `json:"games"`
	Total     int           `json:"total" jsonschema:"matching games across all pages"`
	Offset    int           `json:"offset"`
	Truncated bool          `json:"truncated" jsonschema:"more games after this page; raise offset"`
}

func (t *tools) findGames(ctx context.Context, in findGamesIn) (findGamesOut, error) {
	if err := in.check(); err != nil {
		return findGamesOut{}, err
	}
	f, err := in.filter()
	if err != nil {
		return findGamesOut{}, err
	}
	f.Limit, f.Offset = in.Limit, in.Offset
	games, total, err := t.h.FindGames(ctx, f)
	if err != nil {
		return findGamesOut{}, err
	}
	mine := t.g.Mine()
	out := findGamesOut{Games: []gameSummary{}, Total: total, Offset: in.Offset, Truncated: in.Offset+len(games) < total}
	for _, g := range games {
		r := g.Replay
		gs := gameSummary{
			GameID: g.ID, Map: r.Map, Mode: string(r.Mode), Duration: timeOf(r.Duration), Status: string(r.Status),
			Error: g.Error, IsMine: g.IsMine, IsReference: g.IsReference, Players: []gamePlayer{},
		}
		if !r.StartedAt.IsZero() {
			gs.PlayedAt = r.StartedAt.UTC().Format("2006-01-02T15:04Z")
		}
		var me *domain.Player
		for i, p := range r.Players {
			isMe := domain.MatchesAny(p.Name, mine)
			if isMe && me == nil {
				me = &r.Players[i]
			}
			gs.Players = append(gs.Players, gamePlayer{
				PlayerRef: PlayerRef{ID: p.ID, Name: p.Name, Race: string(p.Race), IsMe: isMe}, Team: p.Team, Result: string(p.Result),
			})
		}
		gs.Matchup = matchup(r.Players, me)
		out.Games = append(out.Games, gs)
	}
	return out, nil
}

// matchup is e.g. "PvZ" from me (or the lowest player id) against the
// lowest-id player on another team.
func matchup(ps []domain.Player, me *domain.Player) string {
	if len(ps) == 0 {
		return ""
	}
	if me == nil {
		me = &ps[0]
	}
	initial := func(r domain.Race) string {
		if r == "" {
			return "?"
		}
		return string(r)[:1]
	}
	for _, p := range ps {
		if p.Team != me.Team {
			return initial(me.Race) + "v" + initial(p.Race)
		}
	}
	return ""
}

// --- history_stats ---

type historyStatsIn struct {
	Metric  string `json:"metric" jsonschema:"win_rate, apm, duration, townhall_time, first_time, upgrade_time, workers_at, army_value_at, bank_at, supply_blocked_seconds or engagement_losses"`
	Param   string `json:"param,omitempty" jsonschema:"townhall_time: 2, 3 or 4; first_time: unit/structure type; upgrade_time: upgrade name; *_at, supply_blocked_seconds, engagement_losses: whole minute"`
	Player  string `json:"player,omitempty" jsonschema:"whose values: \"me\" (default), a player name (clan tag and case ignored), or \"any\" (with race)"`
	Race    string `json:"race,omitempty" jsonschema:"only players of this race (Terran, Protoss, Zerg, Random or initial)"`
	GroupBy string `json:"group_by,omitempty" jsonschema:"matchup, map, month or result; default no groups"`
	filterArgs
	pageArgs
}

func (t *tools) historyStats(ctx context.Context, in historyStatsIn) (historyStatsOut, error) {
	if err := in.check(); err != nil {
		return historyStatsOut{}, err
	}
	f, err := in.filter()
	if err != nil {
		return historyStatsOut{}, err
	}
	f.Limit, f.Offset = in.Limit, in.Offset
	sel := usecase.PlayerSelector{Race: in.Race}
	switch p := strings.TrimSpace(in.Player); {
	case strings.EqualFold(p, "me"), p == "" && in.Race == "":
		sel.Me = true
	case strings.EqualFold(p, "any"), p == "":
	default:
		sel.Name = p
	}
	if !sel.Me && sel.Name == "" && sel.Race == "" {
		return historyStatsOut{}, fmt.Errorf(`player "any" needs a race`)
	}
	st, err := t.h.Stats(ctx, usecase.MetricQuery{Metric: in.Metric, Param: in.Param, Players: sel, Filter: f}, in.GroupBy)
	if err != nil {
		return historyStatsOut{}, err
	}
	out := statsOut(st)
	out.Offset = in.Offset
	return out, nil
}

// --- schema / query ---

type describeSchemaIn struct{}

type columnOut struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

type tableOut struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Columns     []columnOut `json:"columns"`
}

type schemaOut struct {
	SchemaVersion int        `json:"schema_version"`
	Rules         string     `json:"rules"`
	Tables        []tableOut `json:"tables"`
	Examples      []string   `json:"examples"`
}

func (t *tools) describeSchema(context.Context, describeSchemaIn) (schemaOut, error) {
	doc := t.h.Schema()
	out := schemaOut{SchemaVersion: doc.Version, Rules: schemaContract, Tables: []tableOut{}, Examples: orEmpty(doc.Examples)}
	for _, tb := range doc.Tables {
		to := tableOut{Name: tb.Name, Description: tb.Description, Columns: []columnOut{}}
		for _, c := range tb.Columns {
			to.Columns = append(to.Columns, columnOut{Name: c.Name, Type: c.Type, Description: c.Description})
		}
		out.Tables = append(out.Tables, to)
	}
	return out, nil
}

type queryIn struct {
	SQL string `json:"sql" jsonschema:"one SELECT or WITH statement over the documented schema"`
}

type queryOut struct {
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	RowCount  int      `json:"row_count"`
	Truncated bool     `json:"truncated" jsonschema:"the result had more than 500 rows; only the first 500 are returned"`
}

func (t *tools) query(ctx context.Context, in queryIn) (queryOut, error) {
	res, err := t.h.Query(ctx, in.SQL)
	if err != nil {
		return queryOut{}, err
	}
	out := queryOut{Columns: orEmpty(res.Columns), Rows: orEmpty(res.Rows), RowCount: len(res.Rows), Truncated: res.Truncated}
	for _, row := range out.Rows {
		for i, v := range row {
			switch x := v.(type) {
			case float64:
				if math.IsNaN(x) || math.IsInf(x, 0) {
					row[i] = nil // not representable in JSON
				}
			case []byte:
				row[i] = string(x)
			}
		}
	}
	return out, nil
}
