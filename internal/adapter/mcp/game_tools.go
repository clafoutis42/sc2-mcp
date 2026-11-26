package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

// GameArgs designates one game.
type GameArgs struct {
	GameID string `json:"game_id,omitempty" jsonschema:"game id (16 hex chars, from find_games); give game_id or path, not both"`
	Path   string `json:"path,omitempty" jsonschema:"absolute path of a .SC2Replay file (parsed on the fly when not indexed); give game_id or path, not both"`
}

func (a GameArgs) ref() usecase.GameRef { return usecase.GameRef{ID: a.GameID, Path: a.Path} }

const (
	defaultEvery    = 30 // seconds
	minEvery        = 5
	defaultWindow   = 60
	defaultEvents   = 50
	maxEvents       = 500
	signalsDocShort = "Facts with times and magnitudes, never advice."
)

// header is carried by every single-game output.
type header struct {
	GameID  string `json:"game_id"`
	Warning string `json:"warning,omitempty" jsonschema:"set when the replay was parsed best-effort; data may be incomplete"`
}

// game loads the overview (cached by the service) for the roster and header.
func (t *tools) game(ctx context.Context, a GameArgs) (usecase.Overview, roster, header, error) {
	ov, err := t.g.Overview(ctx, a.ref())
	if err != nil {
		return ov, nil, header{}, err
	}
	return ov, rosterOf(ov), header{GameID: ov.ID, Warning: warning(ov)}, nil
}

// inOrder returns the player IDs of ov present in m, in player order.
func inOrder[T any](ov usecase.Overview, m map[int]T) []int {
	var ids []int
	for _, p := range ov.Players {
		if _, ok := m[p.ID]; ok {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func (t *tools) addGameTools(s *sdk.Server) {
	addTool(s, "get_game_overview", `Metadata of one game: map, date, duration, mode, version/build, parse status, `+
		`players (id, name, race, team, result, MMR when present, APM, is_me), whether it is one of my games or a reference game. `+
		`analysis_available is false for arcade/custom games: then only this overview works.`, t.overview)
	addTool(s, "get_build_order", `Build order per player: structures, morphs, upgrades (and units with include_units), `+
		`in order, with time and supply. Workers are excluded and summarised per player (count built after the start, `+
		`times the worker count reached 22/44/66). Times flagged approx:true are approximate: units are shown at their `+
		`queue time = birth time minus build time (warp-ins, chrono boost and queues make this inexact) and upgrades at `+
		`research start = completion minus research time; upgrades still researching at the end are not listed. `+
		`Structures are at placement time (exact).`, t.buildOrder)
	addTool(s, "get_economy_timeline", `Economy per player sampled every "every" seconds (default 30): workers, supply used/cap, `+
		`unspent minerals/gas, collection rates (per minute) and completed town halls. Values come from the replay's `+
		`player-stats snapshots (about every 7 in-game seconds), so each sample is the latest snapshot at or before its time.`, t.economy)
	addTool(s, "get_army_timeline", `Army per player sampled every "every" seconds (default 30): army supply, army value `+
		`(minerals/gas, from player-stats snapshots) and composition (completed army units alive, by type; workers and structures excluded).`, t.army)
	addTool(s, "get_game_state_at", `Snapshot of every player at one time: supply, workers, bank, bases, army composition, `+
		`structures, units/structures in production, upgrades completed, plus notable events (fights, expansions, tech `+
		`started, upgrades done, structures lost) in the preceding window (default 60s). Opponent data is ground truth `+
		`from the replay, NOT what the player scouted or could see. Upgrades in progress are not derivable from the replay `+
		`(only completions are). A time past the game end is clamped to the end and reported with clamped:true.`, t.stateAt)
	addTool(s, "get_engagements", `Detected fights: start/end, map position (x,y map units) and the player whose base `+
		`was nearest (within 25 units) if any, participants, and per player the units lost (by type), minerals/gas and `+
		`supply lost. Detection is a heuristic: unit deaths clustered in time (gaps under 10s) and space, total loss at least 200 resources.`, t.engagements)
	addTool(s, "get_signals", signalsDocShort+` Factual mistake signals per player: supply_blocked (magnitude = seconds; `+
		`from player-stats snapshots, so ±7s), bank_high (unspent minerals+gas above 800 for 20s+; magnitude = peak bank), `+
		`worker_gap (time with no worker in production at all, 12s+ not supply blocked, under 70 workers; magnitude = seconds; `+
		`it misses one idle town hall while another produces and has no trailing gap after the last worker), `+
		`production_idle (approximation: per minute and production structure type, idle structure-seconds of 30+ `+
		`inferred from unit build times; add-ons, queues and chrono are not modeled; WarpGate and all Zerg are skipped), `+
		`units_lost_without_trade (a fight where own losses are at least 2.5x the opponents' and 300+; magnitude = own loss), `+
		`mules (one per MULE). Chrono boost and larva injects are NOT available in replays' tracker data.`, t.signals)
	addTool(s, "get_events", `Raw-ish events in a time window, in time order: unit_init (structure placed), unit_born, `+
		`unit_died, upgrade (completed; cosmetic sprays/reward dances dropped), chat. Larva and minimap beacons are dropped `+
		`(a larva "dies" when it morphs). Filter by kinds, player and unit_types (unit type names as they appear in `+
		`outputs, e.g. "Stalker", "SiegeTankSieged"; set unit_types drops upgrades and chat). Neutral units (rocks, minerals) `+
		`are excluded. Paginated: limit default 50, max 500, offset; total and truncated tell when more exist. `+
		`from/to past the game end are clamped and reported with clamped:true.`, t.events)
}

// --- get_game_overview ---

type overviewIn struct {
	GameArgs
}

type overviewPlayer struct {
	PlayerRef
	Team   int    `json:"team"`
	Result string `json:"result"`
	MMR    int    `json:"mmr,omitempty"`
	APM    int    `json:"apm"`
	IsAI   bool   `json:"is_ai,omitempty"`
}

type overviewOut struct {
	header
	Map               string           `json:"map"`
	PlayedAt          string           `json:"played_at,omitempty" jsonschema:"UTC start time"`
	Duration          Time             `json:"duration"`
	Mode              string           `json:"mode"`
	Version           string           `json:"version"`
	Build             int              `json:"build"`
	Status            string           `json:"status" jsonschema:"parse status: ok or best_effort"`
	AnalysisAvailable bool             `json:"analysis_available" jsonschema:"false for arcade/custom games: the other single-game tools refuse them"`
	IsMine            bool             `json:"is_mine" jsonschema:"one of the configured players played"`
	IsReference       bool             `json:"is_reference" jsonschema:"the file sits in a reference (pro games) folder"`
	Indexed           bool             `json:"indexed"`
	Players           []overviewPlayer `json:"players"`
	ChatMessages      int              `json:"chat_messages" jsonschema:"number of chat messages; read them with get_events kinds [chat]"`
}

func (t *tools) overview(ctx context.Context, in overviewIn) (overviewOut, error) {
	ov, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return overviewOut{}, err
	}
	out := overviewOut{
		header: h, Map: ov.Map, Duration: timeOf(ov.Duration), Mode: string(ov.Mode), Version: ov.Version,
		Build: ov.Build, Status: string(ov.Status), AnalysisAvailable: ov.IsBlizzardMap && ov.Mode != domain.ModeArcade,
		IsMine: ov.IsMine, IsReference: ov.IsReference, Indexed: ov.Indexed, ChatMessages: len(ov.Chat),
	}
	if !ov.StartedAt.IsZero() {
		out.PlayedAt = ov.StartedAt.UTC().Format(time.RFC3339)
	}
	for _, p := range ov.Players {
		out.Players = append(out.Players, overviewPlayer{
			PlayerRef: r.of(p.ID), Team: p.Team, Result: string(p.Result), MMR: p.MMR, APM: p.APM, IsAI: p.IsAI,
		})
	}
	return out, nil
}

// --- get_build_order ---

type buildOrderIn struct {
	GameArgs
	Player       string  `json:"player,omitempty" jsonschema:"whose build order: \"me\" (the configured player), a player id (the 1-based id shown in outputs, not the lobby slot) or a player name (clan tag and case ignored); omit for all players"`
	Until        TimeArg `json:"until,omitempty" jsonschema:"only steps up to this time; m:ss or seconds; default the whole game"`
	IncludeUnits bool    `json:"include_units,omitempty" jsonschema:"also list army units and supply units (overlords); default false"`
}

type buildStep struct {
	Time   Time   `json:"time"`
	Supply int    `json:"supply" jsonschema:"supply used at that time"`
	Kind   string `json:"kind" jsonschema:"structure, morph, upgrade or unit"`
	Name   string `json:"name"`
	Approx bool   `json:"approx,omitempty" jsonschema:"time is approximate (queue time of units, research start of upgrades)"`
}

type workerSummary struct {
	Built     int   `json:"built" jsonschema:"workers produced after the game start (the starting workers excluded)"`
	Reached22 *Time `json:"reached_22,omitempty" jsonschema:"first player-stats snapshot with at least 22 workers (snapshots are about 7s apart); omitted if never reached"`
	Reached44 *Time `json:"reached_44,omitempty"`
	Reached66 *Time `json:"reached_66,omitempty"`
}

type playerBuild struct {
	Player  PlayerRef     `json:"player"`
	Steps   []buildStep   `json:"steps"`
	Workers workerSummary `json:"workers"`
}

type buildOrderOut struct {
	header
	Players []playerBuild `json:"players"`
}

func (t *tools) buildOrder(ctx context.Context, in buildOrderIn) (buildOrderOut, error) {
	ov, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return buildOrderOut{}, err
	}
	until := in.Until.loop(0)
	if in.Until.Set && until == 0 {
		until = 1 // "until 0" keeps only the opening instant rather than meaning "no limit"
	}
	bo, err := t.g.BuildOrder(ctx, in.ref(), usecase.PlayerRef(in.Player),
		domain.BuildOrderOpts{Until: until, IncludeUnits: in.IncludeUnits, IncludeWorkers: true})
	if err != nil {
		return buildOrderOut{}, err
	}
	a, err := t.g.Load(ctx, in.ref()) // cached; analysable since BuildOrder succeeded
	if err != nil {
		return buildOrderOut{}, err
	}
	reached := map[int]map[string]domain.Loop{}
	for _, m := range domain.Milestones(a.Replay, a.Tracker) {
		if strings.HasPrefix(m.Key, "workers_") && (until == 0 || m.Loop <= until) {
			if reached[m.Player] == nil {
				reached[m.Player] = map[string]domain.Loop{}
			}
			reached[m.Player][m.Key] = m.Loop
		}
	}
	out := buildOrderOut{header: h, Players: []playerBuild{}}
	for _, id := range inOrder(ov, bo) {
		pb := playerBuild{Player: r.of(id), Steps: []buildStep{}}
		for _, st := range bo[id] {
			if info, ok := domain.LookupUnit(st.Name); ok && st.Kind == "unit" && info.Category == domain.CategoryWorker {
				pb.Workers.Built++
				continue
			}
			pb.Steps = append(pb.Steps, buildStep{Time: timeOf(st.Loop), Supply: st.Supply, Kind: st.Kind, Name: st.Name, Approx: st.Approximate})
		}
		get := func(k string) *Time { l, ok := reached[id][k]; return timePtr(l, ok) }
		pb.Workers.Reached22, pb.Workers.Reached44, pb.Workers.Reached66 = get("workers_22"), get("workers_44"), get("workers_66")
		out.Players = append(out.Players, pb)
	}
	return out, nil
}

// --- get_game_state_at ---

type stateIn struct {
	GameArgs
	At     TimeArg `json:"at" jsonschema:"the time, m:ss or seconds (e.g. \"6:00\" or 360)"`
	Window TimeArg `json:"window,omitempty" jsonschema:"length of the notable-events window before at; seconds or m:ss; default 60"`
}

type playerState struct {
	Player       PlayerRef      `json:"player"`
	SupplyUsed   float64        `json:"supply_used"`
	SupplyCap    float64        `json:"supply_cap"`
	Workers      int            `json:"workers"`
	Minerals     int            `json:"minerals"`
	Gas          int            `json:"gas"`
	Bases        int            `json:"bases"`
	Army         map[string]int `json:"army" jsonschema:"completed army units alive by type"`
	Structures   map[string]int `json:"structures" jsonschema:"completed structures alive by type"`
	InProgress   []string       `json:"in_progress" jsonschema:"units and structures in production (not upgrades)"`
	UpgradesDone []string       `json:"upgrades_done" jsonschema:"completed upgrades (cosmetics dropped)"`
}

type notable struct {
	Time   Time       `json:"time"`
	Player *PlayerRef `json:"player,omitempty"`
	Kind   string     `json:"kind" jsonschema:"engagement, expansion, tech_started, upgrade_done or structure_lost"`
	Text   string     `json:"text"`
}

type stateOut struct {
	header
	Time          Time          `json:"time"`
	Clamped       bool          `json:"clamped" jsonschema:"at was outside the game and was clamped"`
	WindowSeconds float64       `json:"window_s"`
	GroundTruth   string        `json:"note"`
	Players       []playerState `json:"players"`
	Recent        []notable     `json:"recent" jsonschema:"notable events in the window before time"`
}

func (t *tools) stateAt(ctx context.Context, in stateIn) (stateOut, error) {
	if !in.At.Set {
		return stateOut{}, fmt.Errorf("at is required: %s", timeHelp)
	}
	_, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return stateOut{}, err
	}
	window := in.Window.loop(domain.LoopFromSeconds(defaultWindow))
	gs, err := t.g.StateAt(ctx, in.ref(), in.At.loop(0), window)
	if err != nil {
		return stateOut{}, err
	}
	out := stateOut{
		header: h, Time: timeOf(gs.Loop), Clamped: gs.Clamped, WindowSeconds: round(window.Seconds(), 1),
		GroundTruth: "opponent data is ground truth from the replay, not what was scouted",
		Players:     []playerState{}, Recent: []notable{},
	}
	for _, p := range gs.Players {
		out.Players = append(out.Players, playerState{
			Player: r.of(p.Player), SupplyUsed: round(p.SupplyUsed, 1), SupplyCap: round(p.SupplyCap, 1), Workers: p.Workers,
			Minerals: p.Minerals, Gas: p.Gas, Bases: p.Bases, Army: p.Army, Structures: p.Structures,
			InProgress: orEmpty(p.InProgress), UpgradesDone: withoutCosmetic(p.UpgradesDone),
		})
	}
	for _, e := range gs.Recent {
		if e.Kind == "upgrade_done" && cosmeticUpgrade(strings.TrimSuffix(e.Text, " finished")) {
			continue
		}
		out.Recent = append(out.Recent, notable{Time: timeOf(e.Loop), Player: r.ptr(e.Player), Kind: e.Kind, Text: e.Text})
	}
	return out, nil
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// --- get_engagements ---

type engagementsIn struct {
	GameArgs
}

type lossOut struct {
	Player   PlayerRef      `json:"player"`
	Units    map[string]int `json:"units" jsonschema:"units lost by type"`
	Minerals int            `json:"minerals"`
	Gas      int            `json:"gas"`
	Supply   float64        `json:"supply"`
}

type engagementOut struct {
	Start        Time        `json:"start"`
	End          Time        `json:"end"`
	X            int         `json:"x"`
	Y            int         `json:"y"`
	NearBaseOf   *PlayerRef  `json:"near_base_of,omitempty" jsonschema:"player whose town hall was within 25 map units of the fight, if any"`
	Participants []PlayerRef `json:"participants"`
	Losses       []lossOut   `json:"losses"`
}

type engagementsOut struct {
	header
	Engagements []engagementOut `json:"engagements"`
}

func (t *tools) engagements(ctx context.Context, in engagementsIn) (engagementsOut, error) {
	_, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return engagementsOut{}, err
	}
	eng, err := t.g.Engagements(ctx, in.ref())
	if err != nil {
		return engagementsOut{}, err
	}
	out := engagementsOut{header: h, Engagements: []engagementOut{}}
	for _, e := range eng {
		eo := engagementOut{Start: timeOf(e.Start), End: timeOf(e.End), X: e.X, Y: e.Y, NearBaseOf: r.ptr(e.NearBaseOf),
			Participants: r.list(e.Players), Losses: []lossOut{}}
		for _, l := range e.Losses {
			eo.Losses = append(eo.Losses, lossOut{Player: r.of(l.Player), Units: l.Units, Minerals: l.Minerals, Gas: l.Gas, Supply: round(l.Supply, 1)})
		}
		out.Engagements = append(out.Engagements, eo)
	}
	return out, nil
}

// --- get_signals ---

type signalsIn struct {
	GameArgs
	Player string   `json:"player,omitempty" jsonschema:"\"me\" (the configured player), a player id (the 1-based id shown in outputs, not the lobby slot) or a player name (clan tag and case ignored); omit for all players"`
	Kinds  []string `json:"kinds,omitempty" jsonschema:"only these kinds: supply_blocked, bank_high, worker_gap, production_idle, units_lost_without_trade, mules; default all"`
}

var signalKinds = []string{"supply_blocked", "bank_high", "worker_gap", "production_idle", "units_lost_without_trade", "mules"}

type signalOut struct {
	Kind      string  `json:"kind"`
	Start     Time    `json:"start"`
	End       Time    `json:"end"`
	Magnitude float64 `json:"magnitude" jsonschema:"seconds (supply_blocked, worker_gap, production_idle), peak bank (bank_high), own minerals+gas lost (units_lost_without_trade), 1 (mules)"`
	Detail    string  `json:"detail"`
}

type playerSignals struct {
	Player  PlayerRef   `json:"player"`
	Signals []signalOut `json:"signals"`
}

type signalsOut struct {
	header
	Players []playerSignals `json:"players"`
}

func (t *tools) signals(ctx context.Context, in signalsIn) (signalsOut, error) {
	for _, k := range in.Kinds {
		if !slices.Contains(signalKinds, k) {
			return signalsOut{}, fmt.Errorf("unknown signal kind %q (want %s)", k, strings.Join(signalKinds, ", "))
		}
	}
	ov, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return signalsOut{}, err
	}
	sigs, err := t.g.Signals(ctx, in.ref(), usecase.PlayerRef(in.Player), domain.DefaultSignalConfig())
	if err != nil {
		return signalsOut{}, err
	}
	by := map[int][]signalOut{}
	if in.Player != "" { // keep the selected player even without signals
		p, err := usecase.ResolvePlayer(replayOf(ov), usecase.PlayerRef(in.Player), t.g.Mine())
		if err != nil {
			return signalsOut{}, err
		}
		by[p.ID] = []signalOut{}
	} else {
		for _, p := range ov.Players {
			by[p.ID] = []signalOut{}
		}
	}
	for _, sg := range sigs {
		if len(in.Kinds) > 0 && !slices.Contains(in.Kinds, string(sg.Kind)) {
			continue
		}
		by[sg.Player] = append(by[sg.Player], signalOut{Kind: string(sg.Kind), Start: timeOf(sg.Start), End: timeOf(sg.End),
			Magnitude: round(sg.Magnitude, 1), Detail: sg.Detail})
	}
	out := signalsOut{header: h, Players: []playerSignals{}}
	for _, id := range inOrder(ov, by) {
		out.Players = append(out.Players, playerSignals{Player: r.of(id), Signals: by[id]})
	}
	return out, nil
}

// replayOf rebuilds the player list of an overview for player resolution.
func replayOf(ov usecase.Overview) domain.Replay {
	r := domain.Replay{}
	for _, p := range ov.Players {
		r.Players = append(r.Players, p.Player)
	}
	return r
}

// --- get_events ---

type eventsIn struct {
	GameArgs
	From      TimeArg  `json:"from,omitempty" jsonschema:"window start, m:ss or seconds; default 0:00"`
	To        TimeArg  `json:"to,omitempty" jsonschema:"window end (inclusive), m:ss or seconds; default the game end"`
	Kinds     []string `json:"kinds,omitempty" jsonschema:"only these kinds: unit_init, unit_born, unit_died, upgrade, chat; default all"`
	Player    string   `json:"player,omitempty" jsonschema:"\"me\" (the configured player), a player id (the 1-based id shown in outputs, not the lobby slot) or a player name (clan tag and case ignored); omit for all players"`
	UnitTypes []string `json:"unit_types,omitempty" jsonschema:"only events of these unit types (e.g. [\"Stalker\"]); drops upgrades and chat"`
	Limit     int      `json:"limit,omitempty" jsonschema:"page size; default 50, max 500"`
	Offset    int      `json:"offset,omitempty" jsonschema:"number of matching events to skip"`
}

var eventKinds = []string{"unit_init", "unit_born", "unit_died", "upgrade", "chat"}

type eventOut struct {
	Time   Time      `json:"time"`
	Kind   string    `json:"kind"`
	Player PlayerRef `json:"player"`
	Unit   string    `json:"unit,omitempty"`
	Detail string    `json:"detail,omitempty" jsonschema:"position, killer, upgrade name or chat text"`
}

type eventsOut struct {
	header
	Events    []eventOut `json:"events"`
	Total     int        `json:"total" jsonschema:"matching events across all pages"`
	Offset    int        `json:"offset"`
	Truncated bool       `json:"truncated" jsonschema:"more events after this page; raise offset"`
	Clamped   bool       `json:"clamped" jsonschema:"from or to lay outside the game and were clamped"`
}

func (t *tools) events(ctx context.Context, in eventsIn) (eventsOut, error) {
	for _, k := range in.Kinds {
		if !slices.Contains(eventKinds, k) {
			return eventsOut{}, fmt.Errorf("unknown event kind %q (want %s)", k, strings.Join(eventKinds, ", "))
		}
	}
	if in.Limit < 0 || in.Offset < 0 {
		return eventsOut{}, fmt.Errorf("limit and offset must not be negative")
	}
	ov, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return eventsOut{}, err
	}
	f := domain.EventFilter{From: in.From.loop(0), To: in.To.loop(0), Kinds: in.Kinds, UnitTypes: in.UnitTypes}
	if in.To.Set && f.To == 0 {
		f.To = 1 // "to 0:00" means the opening instant, not "to the end"
	}
	if in.Player != "" {
		p, err := usecase.ResolvePlayer(replayOf(ov), usecase.PlayerRef(in.Player), t.g.Mine())
		if err != nil {
			return eventsOut{}, err
		}
		f.Players = []int{p.ID}
	} else {
		for _, p := range ov.Players {
			f.Players = append(f.Players, p.ID) // excludes neutral (player 0)
		}
	}
	all, clamped, err := t.g.Events(ctx, in.ref(), f)
	if err != nil {
		return eventsOut{}, err
	}
	rows := slices.DeleteFunc(all, func(e domain.EventRow) bool {
		return noiseUnit(e.Unit) || e.Kind == "upgrade" && cosmeticUpgrade(e.Detail)
	})
	limit := in.Limit
	if limit == 0 {
		limit = defaultEvents
	}
	limit = min(limit, maxEvents)
	start := min(in.Offset, len(rows))
	end := min(start+limit, len(rows))
	out := eventsOut{header: h, Events: []eventOut{}, Total: len(rows), Offset: in.Offset, Truncated: end < len(rows), Clamped: clamped}
	for _, e := range rows[start:end] {
		out.Events = append(out.Events, eventOut{Time: timeOf(e.Loop), Kind: e.Kind, Player: r.of(e.Player), Unit: e.Unit, Detail: e.Detail})
	}
	return out, nil
}
