# SC2 Replay MCP Server Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go MCP server (stdio) that parses StarCraft II replays into derived, agent-friendly data, indexes the user's history in SQLite, and exposes single-game, history and read-only SQL tools.

**Architecture:** Clean architecture. `internal/domain` holds entities, SC2 static data and pure analysis (no external imports). `internal/usecase` holds application services and owns the ports. `internal/adapter/{s2prot,sqlite,fs,mcp}` implement ports / transport. `cmd/sc2mcp` wires everything.

**Tech Stack:** Go 1.26, `github.com/icza/s2prot` (+ `github.com/icza/mpq` for the fallback path), `github.com/modelcontextprotocol/go-sdk/mcp` v1.8.0, `modernc.org/sqlite`.

**Spec:** `docs/superpowers/specs/2026-11-26-sc2-replay-mcp-design.md` — read it before any task.

## Global Constraints

- Module path: `github.com/clafoutis/scii-mcp`. Binary: `cmd/sc2mcp`.
- `internal/domain` imports only the standard library. `internal/usecase` imports only stdlib + `internal/domain`. Adapters never leak their types inward.
- No cgo: SQLite via `modernc.org/sqlite` only.
- stdout is the MCP channel: all logs go to stderr (`log/slog` with a stderr handler).
- Time everywhere = in-game clock: `seconds = gameloop / 22.4`. Tool output shows both `seconds` (float, 1 decimal) and `clock` (`m:ss`).
- Unknown build: fall back to newest known protocol, `parse_status = best_effort` carrying `build` and `fallback_build`; if decoding still fails, `parse_status = failed`, reason `unsupported replay build N`. Never panic.
- `is_me` from env `SC2MCP_PLAYER_NAMES` (comma-separated, trimmed, case-insensitive, clan tags ignored). Names never hard-coded in code.
- Env vars: `SC2MCP_REPLAY_DIRS`, `SC2MCP_REFERENCE_DIRS` (both use the OS path-list separator `:`), `SC2MCP_PLAYER_NAMES`, `SC2MCP_DB` (default `os.UserConfigDir()/sc2mcp/index.db`). Each also settable by flag of the same name lowercased without prefix (`-replay-dirs`, …); flag wins.
- Game ID = first 16 hex chars of SHA-256 of file content.
- Flags per game: `is_mine` (a `me` name played), `is_reference` (file under a reference dir). Independent.
- Arcade games (non-Blizzard map): overview + chat only; analysis tools return a clear "not available for arcade games" error.
- Every list-returning tool takes `limit` (default 50, max 500) and `offset`, and returns `truncated: bool` and `total`.
- `query_index`: read-only connection, single SELECT/WITH statement, 10s timeout, 500-row cap.
- Real-replay tests read `testdata/replays/` (gitignored) and `t.Skip` when empty.

## Review Focus

1. **Observers / referees in a replay** — they must not appear as players, and tracker `playerId`s must still map to the right player. Test in Task 2 (synthetic mapping test on `mapPlayers`).
2. **Clan tags and markup in names** (`&lt;TAG&gt;<sp/>Name`, `[TAG] Name`) and non-ASCII names — `me` matching must still work. Test in Task 7 (`TestNormalizeName`).
3. **Non-replay or corrupt files in a replay folder** (`.DS_Store`, partial download, zero-byte `.SC2Replay`) — recorded as a failure, indexing continues. Test in Task 10 (`TestIndexer_CorruptFileDoesNotAbort`).
4. **Time beyond game end / negative** in `get_game_state_at` and `get_events` windows — clamped to `[0, duration]`, with `clamped: true` in output, not an error. Test in Task 6 (`TestStateAt_ClampsTime`).
5. **Indexed file moved or deleted** — resolving its `game_id` returns a clear "replay file no longer at <path>; run index_replays" error; next index run drops rows whose file is gone. Test in Task 10 (`TestIndexer_RemovesMissingFiles`).

---

## File Structure

```
cmd/sc2mcp/main.go                 config → adapters → usecases → MCP server; background index on start
internal/config/config.go          flags + env parsing
internal/domain/
  time.go                          Loop type, Seconds(), Clock()
  replay.go                        Replay, Player, Team, GameMode, Race, Result, ParseStatus
  events.go                        typed tracker events + ChatMessage
  unitdata.go                      static SC2 tables: costs, supply, build time, category, producer
  units.go                         unit lifecycle tracker (alive/in-progress at loop)
  buildorder.go                    BuildOrder()
  timeline.go                      EconomyTimeline(), ArmyTimeline()
  engagements.go                   Engagements()
  signals.go                       Signals() + SignalConfig defaults
  state.go                         StateAt(), FilterEvents()
  milestones.go                    Milestones(), Snapshots() (per-minute, for the index)
  stats.go                         Describe() count/mean/median/p25/p75
  names.go                         NormalizeName(), MatchesAny()
internal/usecase/
  ports.go                         ReplayParser, ReplaySource, GameIndex, ReplayCache interfaces + DTOs
  resolve.go                       game resolver (id|path) + player selector (name|slot|"me")
  game_service.go                  single-game use cases
  indexer.go                       incremental indexing, status, is_me recompute
  history_service.go               find_games, history_stats, schema, query
  cache.go                         LRU ReplayCache
internal/adapter/s2prot/parser.go  ReplayParser impl incl. fallback
internal/adapter/fs/source.go      ReplaySource impl
internal/adapter/sqlite/
  schema.go                        DDL, migrations, schema docs (for describe_index_schema)
  index.go                         GameIndex impl
  metrics.go                       history metric → SQL
  readonly.go                      query_index safety
internal/adapter/mcp/
  server.go                        NewServer(services) *mcp.Server
  game_tools.go                    single-game tools
  history_tools.go                 history/index tools
  format.go                        time formatting, pagination helpers, error mapping
README.md                          install, config, MCP client snippet
```

---

### Task 1: Toolchain, module and skeleton

**Files:**
- Create: `go.mod`, `.gitignore`, `internal/domain/time.go`, `internal/domain/time_test.go`, `testdata/replays/.keep`

**Interfaces:**
- Produces: `type Loop int64`; `func (l Loop) Seconds() float64` (= l/22.4); `func (l Loop) Clock() string` (`m:ss`, minutes not capped at 59, e.g. `75:03`); `func LoopFromSeconds(s float64) Loop`.

- [ ] **Step 1: Repair goenv.** Run `goenv rehash && hash -r && go version`. Expected: a `go version go1.26.x` or newer line. If still broken, `brew reinstall goenv && goenv rehash`. If goenv cannot be fixed, use brew's go at `/opt/homebrew/bin/go` (1.27.4) and note it in the commit.
- [ ] **Step 2: Init module.** `go mod init github.com/clafoutis/scii-mcp`, set `go 1.26` in `go.mod`.
- [ ] **Step 3: `.gitignore`** with `testdata/replays/*`, `!testdata/replays/.keep`, `/sc2mcp`, `*.db`.
- [ ] **Step 4: Copy test replays.** Copy 8–12 replays from `~/Desktop/replays-sc2/` (recursively) into `testdata/replays/`, choosing to cover all three races and, if present, a team game, a vs-AI game and an arcade game (inspect with Task 2's parser later and top up if a category is missing). Verify `git status` shows none of them.
- [ ] **Step 5: Failing test** `TestLoopClock`: `Loop(0).Clock()=="0:00"`, `Loop(1344).Clock()=="1:00"`, `Loop(22.4*75*60+67).Clock()=="75:03"`; `Loop(224).Seconds()==10.0`; `LoopFromSeconds(60)==1344`.
- [ ] **Step 6:** `go test ./internal/domain/...` → FAIL (undefined).
- [ ] **Step 7: Implement** `time.go`.
- [ ] **Step 8:** `go test ./internal/domain/...` → PASS.
- [ ] **Step 9: Commit** `chore: init module, time helpers`.

### Task 2: Domain model + s2prot adapter (incl. fallback)

**Files:**
- Create: `internal/domain/replay.go`, `internal/domain/events.go`, `internal/adapter/s2prot/parser.go`, `internal/adapter/s2prot/parser_test.go`

**Interfaces:**
- Produces (domain):
  ```go
  type Race string   // "Terran","Protoss","Zerg","Random"
  type Result string // "Win","Loss","Tie","Unknown"
  type GameMode string // "1v1","2v2","3v3","4v4","FFA","vsAI","arcade","other"
  type ParseStatus string // "ok","best_effort","failed"
  type Player struct { ID int /*tracker playerId*/; Slot int; Name string; Toon string; Race Race; Team int; Result Result; MMR int /*0=unknown*/; APM int; IsAI bool; Color string }
  type Replay struct {
      Map string; StartedAt time.Time; Duration Loop; Build int; FallbackBuild int /*0 unless best_effort*/
      Version string; Mode GameMode; IsBlizzardMap bool; Status ParseStatus
      Players []Player /*observers excluded*/; Events []Event /*tracker, loop-ordered*/; Chat []ChatMessage
  }
  ```
  Events (all have `Loop Loop`): `UnitInit{Tag, Type, Player, X, Y}`, `UnitBorn{Tag, Type, Player, X, Y}`, `UnitDone{Tag}`, `UnitDied{Tag, KillerPlayer, X, Y}`, `UnitTypeChange{Tag, NewType}`, `UpgradeDone{Player, Name}`, `PlayerStats{Player, FoodUsed, FoodMade float64 /*already /4096*/, Minerals, Gas, MineralRate, GasRate, Workers, ArmyMinerals, ArmyGas, LostMinerals, LostGas int}`. `type Event interface{ At() Loop }`. `Tag = int64(index<<18 | recycle)`. `ChatMessage{Loop, Player int, Text string}`.
- Produces (adapter): `func NewParser() *Parser`; `func (p *Parser) Parse(path string) (domain.Replay, error)`; `func (p *Parser) ParseHeader(path string) (domain.Replay, error)` (no events; used for fast checks); unexported `func mapPlayers(details []detailsPlayer, setups []playerSetup) []domain.Player`.

- [ ] **Step 1: Explore the library API** before writing code: `go get github.com/icza/s2prot@latest github.com/icza/mpq@latest`, then `go doc github.com/icza/s2prot/rep`, `go doc github.com/icza/s2prot`, and read `rep/rep.go` in the module cache to find (a) how `rep.NewFromFile` picks the protocol and which error it returns for unknown builds, (b) how to decode a single MPQ file with a chosen `*s2prot.Protocol`, (c) where `IsBlizzardMap`, player control (AI), observers, MMR/APM (metadata JSON) live. Write findings as a comment block at the top of `parser.go`.
- [ ] **Step 2: Failing tests** in `parser_test.go`:
  - `TestParse_RealReplays` (skips when `testdata/replays` empty): for every file, `Parse` returns no error, `Status != "failed"`, `len(Players) >= 1`, `Duration > 0`, events are sorted by loop, every `UnitBorn.Player` in events is `0` (neutral) or one of `Players[i].ID`, every 1v1 Blizzard-map replay has exactly 2 players with non-empty `Race`.
  - `TestMapPlayers_SkipsObservers`: details with 3 entries where entry 2 is an observer (no PlayerSetup / observe flag) → 2 players, IDs taken from PlayerSetup `m_playerId` matched by slot, names preserved.
  - `TestParse_FallbackBuild`: with a parser whose protocol lookup is injected (`Parser{lookup: func(int) *s2prot.Protocol}`) returning nil for the real build and a protocol for an older build → `Status=="best_effort"`, `FallbackBuild` set, `Build` = real build. With lookup always nil → error containing `unsupported replay build`.
- [ ] **Step 3:** `go test ./internal/adapter/s2prot/...` → FAIL.
- [ ] **Step 4: Implement** domain types and parser. Normal path: s2prot's own lookup. Fallback: probe `lookup(b)` for `b` from the replay's base build downward until non-nil (stop after 50,000 steps), decode details/initData/tracker/message/metadata with it, set `best_effort`. Mode: arcade if `!IsBlizzardMap`; vsAI if any player `IsAI`; else by team sizes (`NvN`), FFA if >2 teams of 1. Divide tracker fixed-point food values by 4096. Wrap errors with the file path.
- [ ] **Step 5:** `go test ./internal/adapter/s2prot/...` → PASS. Print a one-line summary per test replay (`map, mode, players/races, status`) in a `-v` log and check that the categories from Task 1 Step 4 are covered; top up `testdata/replays` if not.
- [ ] **Step 6: Commit** `feat: domain replay model and s2prot parser with build fallback`.

### Task 3: Static unit data + unit lifecycle tracker

**Files:**
- Create: `internal/domain/unitdata.go`, `internal/domain/units.go`, `internal/domain/units_test.go`

**Interfaces:**
- Produces:
  ```go
  type Category string // "worker","army","structure","townhall","production","tech","supply","ignored"
  type UnitInfo struct { Name string; Race Race; Category Category; Minerals, Gas int; Supply float64; BuildSeconds float64; ProducedBy []string }
  func LookupUnit(name string) (UnitInfo, bool)      // unknown → false; callers treat as "army" with zero cost
  func UpgradeResearchSeconds(name string) (float64, bool)
  type UnitState struct { Tag int64; Type string; Player int; Born, Done, Died Loop /*0 = not yet*/; X, Y int; InProgress bool }
  type UnitTracker struct{ /* built once from Replay.Events */ }
  func NewUnitTracker(events []Event) *UnitTracker
  func (t *UnitTracker) AliveAt(l Loop, player int) []UnitState   // includes in-progress, flagged
  func (t *UnitTracker) All() []UnitState
  ```
- Data: current LotV units/structures of all three races with costs, supply, build time and producer, from Liquipedia values. `ignored` = Larva, Egg, Broodling, Interceptor, AdeptPhaseShift, LocustMP, MULE-as-army (MULE stays `worker`-excluded but is counted for MULE signals), creep tumors, beacons/neutral types. Morphs (`UnitTypeChange`) update `Type` in place (e.g. Hatchery→Lair, Gateway→WarpGate, SiegeTank↔SiegeTankSieged; sieged/burrowed variants map to their base `UnitInfo`).

- [ ] **Step 1: Failing tests:** `TestLookupUnit` (`Probe` = worker 50/0 supply 1; `Nexus` = townhall 400/0; `Stalker` = army 125/50 supply 2; `SiegeTankSieged` resolves to SiegeTank's info; `Larva` = ignored); `TestUnitTracker_Lifecycle`: synthetic events — Init Gateway@100, Done@1000, TypeChange→WarpGate@3000, Died@5000 → `AliveAt(500)` shows Gateway in progress, `AliveAt(2000)` Gateway done, `AliveAt(4000)` WarpGate, `AliveAt(6000)` empty; `TestUnitTracker_TagRecycle`: same index different recycle are distinct units.
- [ ] **Step 2:** `go test ./internal/domain/ -run 'Lookup|UnitTracker'` → FAIL.
- [ ] **Step 3: Implement.** Tracker: map by tag, events applied in order; `AliveAt` binary-searches nothing — linear filter is fine (≤ a few thousand units).
- [ ] **Step 4:** run → PASS; then run `TestParse_RealReplays` with an added assertion that no `UnitBorn.Type` for players is missing from the table except in arcade games (log unknowns; add them to the table until none remain).
- [ ] **Step 5: Commit** `feat: SC2 unit data and unit lifecycle tracker`.

### Task 4: Build order, economy & army timelines

**Files:**
- Create: `internal/domain/buildorder.go`, `internal/domain/timeline.go`, `internal/domain/analysis_test.go`

**Interfaces:**
- Consumes: Task 2 events, Task 3 `UnitTracker`, `LookupUnit`, `UpgradeResearchSeconds`.
- Produces:
  ```go
  type BuildStep struct { Loop Loop; Supply int; Kind string /*"structure","unit","upgrade","morph"*/; Name string; Approximate bool }
  type BuildOrderOpts struct { Player int; Until Loop /*0=end*/; IncludeUnits bool; IncludeWorkers bool }
  func BuildOrder(r Replay, t *UnitTracker, o BuildOrderOpts) []BuildStep
  type EconomyPoint struct { Loop Loop; Workers int; SupplyUsed, SupplyCap float64; Minerals, Gas, MineralRate, GasRate, Bases int }
  func EconomyTimeline(r Replay, t *UnitTracker, player int, every Loop) []EconomyPoint
  type ArmyPoint struct { Loop Loop; ArmySupply float64; ArmyMinerals, ArmyGas int; Composition map[string]int }
  func ArmyTimeline(r Replay, t *UnitTracker, player int, every Loop) []ArmyPoint
  ```
- Rules: structure step at `UnitInit` (Zerg drone-morph structures appear as Init too); units at `UnitBorn` minus `BuildSeconds` (`Approximate=true`) so the step reflects when it was queued; upgrade step at `UpgradeDone − research time` (`Approximate=true`; skip spray/reward upgrades with no research time). Supply at a step = latest `PlayerStats.FoodUsed` at or before the loop. Starting units (born at loop 0) excluded. Timelines sample at `every` (default 30s = 672 loops), using the latest `PlayerStats` at or before each sample; `Bases` = alive completed townhalls; composition = alive `army` units.

- [ ] **Step 1: Failing tests** on a synthetic replay (two players, ~12 events + stats every 224 loops): `TestBuildOrder_StructuresAndUpgrades` (pylon at 18s appears with supply 14; upgrade `WarpGateResearch` done at 5:00 shows at 5:00−100s with `Approximate`), `TestBuildOrder_ExcludesWorkersByDefault`, `TestBuildOrder_Until`, `TestEconomyTimeline_Sampling` (sample count = floor(duration/every)+1; values from preceding stats), `TestArmyTimeline_Composition` (2 Stalkers born, 1 died → composition `{Stalker:1}` after death).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS; also smoke over real replays: every 1v1 build order for each player is non-empty and starts within the first 30s.
- [ ] **Step 5: Commit** `feat: build order and economy/army timelines`.

### Task 5: Engagements and signals

**Files:**
- Create: `internal/domain/engagements.go`, `internal/domain/signals.go`, `internal/domain/engagements_test.go`, `internal/domain/signals_test.go`

**Interfaces:**
- Produces:
  ```go
  type Loss struct { Player int; Units map[string]int; Minerals, Gas int; Supply float64 }
  type Engagement struct { Start, End Loop; X, Y int; NearBaseOf int /*player id, 0 = none*/; Players []int; Losses []Loss }
  func Engagements(r Replay, t *UnitTracker) []Engagement
  type SignalKind string // "supply_blocked","bank_high","worker_gap","production_idle","units_lost_without_trade","mules"
  type Signal struct { Kind SignalKind; Player int; Start, End Loop; Magnitude float64; Detail string }
  type SignalConfig struct { BankThreshold int; BankMinSeconds float64; WorkerGapSeconds float64; WorkerCap int; IdleMinSeconds float64; BadTradeRatio float64; BadTradeMinValue int }
  func DefaultSignalConfig() SignalConfig // 800, 20, 12, 70, 30, 2.5, 300
  func Signals(r Replay, t *UnitTracker, player int, c SignalConfig) []Signal
  ```
- Engagement algorithm: take `UnitDied` of non-ignored, non-structure-under-construction units; sort by loop; a death joins the current cluster if within 10s (224 loops) of the cluster's last death and within 20 map units of the cluster centroid; else starts a new cluster. Keep clusters with total lost value (minerals+gas) ≥ 200. `NearBaseOf` = owner of the nearest townhall alive at Start within 25 units. Players = owners of dead units ∪ killers.
- Signals (all facts, `Detail` is a short factual string, no advice):
  - `supply_blocked`: runs of consecutive PlayerStats where `FoodUsed >= FoodMade && FoodMade < 200`; Start=first, End=next non-blocked sample; Magnitude=seconds.
  - `bank_high`: runs where `Minerals+Gas > BankThreshold` lasting ≥ `BankMinSeconds`; Magnitude=peak bank.
  - `worker_gap`: gaps between consecutive worker births (from the player's first worker after loop 0) ≥ `WorkerGapSeconds` while alive workers < `WorkerCap` and not supply blocked during the gap; Magnitude=seconds.
  - `production_idle`: per production structure type, for each completed structure count busy time = Σ `BuildSeconds` of units born whose `ProducedBy` includes that type, split across structures of the type; report windows of ≥ `IdleMinSeconds` per minute bucket where capacity − busy ≥ that; `Detail` says "approximation". Skip WarpGate (warp-ins are not tracked per gate) and Zerg (larva-based).
  - `units_lost_without_trade`: engagements where player's lost value ≥ `BadTradeMinValue` and ≥ `BadTradeRatio` × opponents' lost value.
  - `mules`: one signal per MULE born (Terran), Magnitude=1 — lets the agent count usage. (Chrono boost and injects are not in tracker events — not produced; document in the tool description.)

- [ ] **Step 1: Failing tests:** `TestEngagements_ClustersByTimeAndSpace` (deaths at t=0s,3s,6s near (50,50) and t=8s at (150,150) → 2 clusters, second dropped if value < 200), `TestEngagements_NearBase`, `TestSignals_SupplyBlocked` (stats 100/100 at 2:00 and 2:10, 100/108 at 2:20 → one signal 2:00–2:20, magnitude 20), `TestSignals_BankHigh`, `TestSignals_WorkerGap_IgnoresSupplyBlock`, `TestSignals_UnitsLostWithoutTrade`, `TestSignals_DefaultConfig` (exact defaults above).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS; smoke over real replays: no panic, every 1v1 longer than 5 min has ≥1 engagement.
- [ ] **Step 5: Commit** `feat: engagement detection and mistake signals`.

### Task 6: State-at-time, event filter, milestones, snapshots, stats

**Files:**
- Create: `internal/domain/state.go`, `internal/domain/milestones.go`, `internal/domain/stats.go`, tests `state_test.go`, `milestones_test.go`, `stats_test.go`

**Interfaces:**
- Produces:
  ```go
  type PlayerState struct { Player int; SupplyUsed, SupplyCap float64; Workers, Minerals, Gas, Bases int; Army map[string]int; Structures map[string]int; InProgress []string; UpgradesDone []string }
  type NotableEvent struct { Loop Loop; Player int; Kind string /*"engagement","expansion","tech_started","upgrade_done","structure_lost"*/; Text string }
  type GameState struct { Loop Loop; Clamped bool; Players []PlayerState; Recent []NotableEvent }
  func StateAt(r Replay, t *UnitTracker, eng []Engagement, at Loop, window Loop) GameState
  type EventFilter struct { From, To Loop; Kinds []string /*"unit_born","unit_died","unit_init","upgrade","chat"*/; Players []int; UnitTypes []string }
  type EventRow struct { Loop Loop; Kind string; Player int; Unit string; Detail string }
  func FilterEvents(r Replay, t *UnitTracker, f EventFilter) []EventRow
  type Milestone struct { Player int; Key string; Loop Loop } // keys: "townhall_2..4","first:<Type>","upgrade:<Name>","workers_22","workers_44","workers_66"
  func Milestones(r Replay, t *UnitTracker) []Milestone
  type Snapshot struct { Player int; Minute int; Workers int; SupplyUsed, SupplyCap float64; Bank, MineralRate, GasRate, ArmySupply float64; ArmyValue int }
  func Snapshots(r Replay, t *UnitTracker) []Snapshot     // minute 0..floor(duration)
  type Summary struct { Count int; Mean, Median, P25, P75, Min, Max float64 }
  func Describe(vals []float64) Summary   // linear-interpolated percentiles; empty → Count 0
  ```

- [ ] **Step 1: Failing tests:** `TestStateAt_ClampsTime` (at = duration+1000 → Loop=duration, Clamped=true; at<0 → 0, Clamped), `TestStateAt_RecentWindow` (engagement 30s before T appears, one 90s before doesn't with 60s window), `TestFilterEvents_KindsPlayersTypes`, `TestMilestones_TownhallsAndWorkers`, `TestSnapshots_PerMinute`, `TestDescribe` (`[1,2,3,4]` → mean 2.5, median 2.5, p25 1.75, p75 3.25).
- [ ] **Step 2:** FAIL. **Step 3:** implement (`StateAt` "Recent" uses `Engagements`, townhall inits as `expansion`, tech/production structure inits as `tech_started`). **Step 4:** PASS.
- [ ] **Step 5: Commit** `feat: game state at time, event filter, milestones, snapshots`.

### Task 7: Use case layer — ports, resolution, cache, game service

**Files:**
- Create: `internal/domain/names.go`, `internal/domain/names_test.go`, `internal/usecase/ports.go`, `internal/usecase/resolve.go`, `internal/usecase/cache.go`, `internal/usecase/game_service.go`, `internal/usecase/game_service_test.go`

**Interfaces:**
- Produces:
  ```go
  // domain/names.go
  func NormalizeName(s string) string            // strip `<...>` markup, `&lt;TAG&gt;`, `[TAG]`, `<sp/>`; trim; lower-case (unicode-aware)
  func MatchesAny(name string, mine []string) bool
  // usecase/ports.go
  type ReplayParser interface { Parse(path string) (domain.Replay, error) }
  type ReplayFile struct { Path string; Size int64; ModTime time.Time; IsReference bool }
  type ReplaySource interface { List() ([]ReplayFile, error); Hash(path string) (string, error) }
  type GameRecord struct { ID, Path string; Size int64; ModTime time.Time; IsMine, IsReference bool; Replay domain.Replay /*without events*/; AnalysisVersion int; Error string }
  type GameIndex interface {
      Upsert(ctx context.Context, g GameRecord, ms []domain.Milestone, snaps []domain.Snapshot, sigs []domain.Signal, eng []domain.Engagement) error
      Get(ctx context.Context, id string) (GameRecord, error)        // ErrNotFound
      Known(ctx context.Context) (map[string]FileState, error)       // path → {ID, Size, ModTime, AnalysisVersion}
      Remove(ctx context.Context, paths []string) error
      RecomputeMine(ctx context.Context, mine []string) error
      Find(ctx context.Context, f GameFilter) ([]GameRecord, int, error)
      MetricValues(ctx context.Context, m MetricQuery) ([]MetricValue, error)
      Schema() SchemaDoc
      Query(ctx context.Context, sql string) (QueryResult, error)
  }
  type ReplayCache interface { Get(id string) (*Analyzed, bool); Put(id string, a *Analyzed) }
  type Analyzed struct { ID string; Replay domain.Replay; Tracker *domain.UnitTracker; Engagements []domain.Engagement }
  var ErrNotFound, ErrArcade, ErrFileMissing error
  // usecase/resolve.go
  type GameRef struct { ID, Path string }        // exactly one set
  type PlayerRef string                           // "me" | slot number as string | name
  func (s *GameService) Load(ctx context.Context, ref GameRef) (*Analyzed, error)
  func ResolvePlayer(r domain.Replay, ref PlayerRef, mine []string) (domain.Player, error)
  // usecase/cache.go
  func NewLRU(size int) ReplayCache               // size 8 in main
  // usecase/game_service.go
  func NewGameService(p ReplayParser, idx GameIndex, src ReplaySource, c ReplayCache, mine []string) *GameService
  func (s *GameService) Overview(ctx, GameRef) (Overview, error)
  func (s *GameService) BuildOrder(ctx, GameRef, PlayerRef /*"" = all*/, opts domain.BuildOrderOpts) (map[int][]domain.BuildStep, error)
  func (s *GameService) Economy(ctx, GameRef, PlayerRef, every domain.Loop) (map[int][]domain.EconomyPoint, error)
  func (s *GameService) Army(ctx, GameRef, PlayerRef, every domain.Loop) (map[int][]domain.ArmyPoint, error)
  func (s *GameService) StateAt(ctx, GameRef, at, window domain.Loop) (domain.GameState, error)
  func (s *GameService) Engagements(ctx, GameRef) ([]domain.Engagement, error)
  func (s *GameService) Signals(ctx, GameRef, PlayerRef, domain.SignalConfig) ([]domain.Signal, error)
  func (s *GameService) Events(ctx, GameRef, domain.EventFilter) ([]domain.EventRow, error)
  ```
  `Overview` = Replay metadata + players with `IsMe` + `IsMine/IsReference` + status + chat.
- `ports.go` declares now every port type used later, so the interface compiles: `GameFilter`, `FileState` (Task 9), `MetricQuery`, `PlayerSelector`, `MetricValue`, `QueryResult` (Task 11), and
  `type SchemaDoc struct { Version int; Tables []TableDoc; Examples []string }`, `type TableDoc struct { Name, Description string; Columns []ColumnDoc }`, `type ColumnDoc struct { Name, Type, Description string }`.
- Load: by ID → `idx.Get` → path; file missing → `ErrFileMissing` ("replay file no longer at <path>; run index_replays"). By path → hash → cache → parse. Arcade replays: every method except `Overview` returns `ErrArcade`. Note: path-loaded games are not indexed here (the indexer owns writes); `Overview` reports `indexed: false`.

- [ ] **Step 1: Failing tests:** `TestNormalizeName` (`"&lt;ABC&gt;<sp/>TossOfACliff"`, `"[ABC] TossOfACliff"`, `" tossofacliff "` all → `"tossofacliff"`; `"정윤종"` unchanged), `TestMatchesAny`, `TestResolvePlayer` (`"me"` with two mine names, one present → that player; `"me"` none present → error naming the configured names; `"2"` → slot 2; unknown name → error listing players), `TestGameService_ArcadeOnlyOverview`, `TestGameService_FileMissing`, `TestGameService_CachesParse` (fake parser call count = 1 across two calls). Use in-memory fakes for ports.
- [ ] **Step 2:** FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `feat: use case layer for single-game analysis`.

### Task 8: Filesystem source

**Files:**
- Create: `internal/adapter/fs/source.go`, `internal/adapter/fs/source_test.go`

**Interfaces:**
- Produces: `func NewSource(replayDirs, referenceDirs []string) *Source` implementing `usecase.ReplaySource`. `List` walks dirs recursively (expanding `~` and globs like `Accounts/*/*/Replays/Multiplayer`), only `*.SC2Replay` (case-insensitive), dedupes by absolute path, `IsReference` = under any reference dir; missing dirs are skipped with a stderr warning. `Hash` = first 16 hex chars of SHA-256 of the file.
- Default replay dir when env unset: `~/Library/Application Support/Blizzard/StarCraft II/Accounts/*/*/Replays/Multiplayer`.

- [ ] **Step 1: Failing tests** with `t.TempDir()`: `TestList_RecursiveAndExtension` (nested `.SC2Replay`, `.sc2replay`, `.DS_Store` → 2 files), `TestList_ReferenceFlag`, `TestList_GlobDirs`, `TestList_MissingDirSkipped`, `TestHash_StableAcrossCopies`.
- [ ] **Step 2:** FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `feat: filesystem replay source`.

### Task 9: SQLite index — schema, upsert, find

**Files:**
- Create: `internal/adapter/sqlite/schema.go`, `internal/adapter/sqlite/index.go`, `internal/adapter/sqlite/index_test.go`
- Modify: `internal/usecase/ports.go` (add `GameFilter`, `FileState` if not done in Task 7)

**Interfaces:**
- Produces: `func Open(path string) (*Index, error)` (creates dirs, runs migrations, WAL mode); `(*Index).Close() error`; implements `Upsert`, `Get`, `Known`, `Remove`, `RecomputeMine`, `Find`, `Schema`.
- `GameFilter{ IsMine, IsReference *bool; Matchup string /*"PvZ" = my/first player race v opponent race; with IsMine uses the me-player's race first*/; Mode, Map, Result /*of me-player*/, OpponentName, OpponentRace string; From, To time.Time; MinDuration, MaxDuration float64 /*seconds*/; Limit, Offset int; Order string /*"date_desc" default*/ }`.
- Schema v1 (tables and columns are the agent contract; `Schema()` returns a description for each column, units included):
  - `meta(key TEXT PRIMARY KEY, value TEXT)` — `schema_version=1`
  - `games(id TEXT PK, path TEXT UNIQUE, size INT, mod_time INT, played_at TEXT /*RFC3339*/, map TEXT, mode TEXT, duration_s REAL, build INT, fallback_build INT, version TEXT, is_blizzard_map INT, is_mine INT, is_reference INT, parse_status TEXT, parse_error TEXT, analysis_version INT)`
  - `players(game_id, player_id INT, slot INT, name TEXT, name_norm TEXT, toon TEXT, race TEXT, team INT, result TEXT, mmr INT, apm INT, is_ai INT, is_me INT, PK(game_id, player_id))`
  - `milestones(game_id, player_id, key TEXT, at_s REAL)`
  - `snapshots(game_id, player_id, minute INT, workers INT, supply_used REAL, supply_cap REAL, bank REAL, mineral_rate REAL, gas_rate REAL, army_supply REAL, army_value INT)`
  - `signals(game_id, player_id, kind TEXT, start_s REAL, end_s REAL, magnitude REAL, detail TEXT)`
  - `engagements(game_id, idx INT, start_s REAL, end_s REAL, x INT, y INT, near_base_of INT)`; `engagement_losses(game_id, idx, player_id, minerals INT, gas INT, supply REAL)`
  - indexes on `players(name_norm)`, `players(is_me)`, `milestones(key)`, `games(played_at)`.
  - Upsert deletes child rows for the game id and reinserts in one transaction.

- [ ] **Step 1: Failing tests** on a temp DB: `TestUpsertAndGet_RoundTrip`, `TestUpsert_ReplacesChildren`, `TestFind_MatchupFromMePerspective` (me=Protoss vs Zerg game found by `PvZ`, not by `ZvP` with IsMine), `TestFind_PaginationTotal`, `TestRecomputeMine` (change names → `is_me`/`is_mine` flip without re-upsert), `TestRemove`, `TestSchema_DocumentsEveryColumn` (every column from `PRAGMA table_info` has a non-empty description).
- [ ] **Step 2:** FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `feat: sqlite game index`.

### Task 10: Indexer use case

**Files:**
- Create: `internal/usecase/indexer.go`, `internal/usecase/indexer_test.go`

**Interfaces:**
- Consumes: `ReplaySource`, `ReplayParser`, `GameIndex`, domain `Milestones/Snapshots/Signals/Engagements`.
- Produces:
  ```go
  const AnalysisVersion = 1
  type IndexStatus struct { Running bool; StartedAt, FinishedAt time.Time; Total, Done, New, Updated, Removed, Failed int; Failures []IndexFailure /*last 50*/; Counts struct{ Mine, Reference, All int } }
  type IndexFailure struct { Path, Reason string }
  func NewIndexer(src ReplaySource, p ReplayParser, idx GameIndex, mine []string) *Indexer
  func (i *Indexer) Run(ctx context.Context, extraDir string /*"" = configured*/) (IndexStatus, error) // returns error "index already running" if concurrent
  func (i *Indexer) Status(ctx context.Context) IndexStatus
  ```
- Behaviour: list files; skip unchanged (same size+mtime and `analysis_version == AnalysisVersion`); parse+analyse changed/new; failed parses are upserted as `parse_status=failed` with the error (so they're not retried until the file changes); delete rows for paths that vanished (configured-dir runs only); `RecomputeMine` at end. Sequential with a worker pool of `runtime.NumCPU()` for parse+analyse, single writer.

- [ ] **Step 1: Failing tests** with fakes: `TestIndexer_SkipsUnchanged`, `TestIndexer_ReanalysesOnVersionBump`, `TestIndexer_CorruptFileDoesNotAbort` (one fake parse error among 3 → Done=3, Failed=1, others indexed), `TestIndexer_RemovesMissingFiles`, `TestIndexer_RejectsConcurrentRun`, plus `TestIndexer_RealReplays` (real parser + real sqlite on temp DB over `testdata/replays`; skip if empty): Failed=0 for supported builds.
- [ ] **Step 2:** FAIL. **Step 3:** implement. **Step 4:** PASS (`go test -race ./internal/usecase/...`).
- [ ] **Step 5: Commit** `feat: incremental replay indexer`.

### Task 11: History service — metrics, stats, read-only SQL

**Files:**
- Create: `internal/adapter/sqlite/metrics.go`, `internal/adapter/sqlite/readonly.go`, `internal/usecase/history_service.go`, tests `internal/adapter/sqlite/metrics_test.go`, `readonly_test.go`, `internal/usecase/history_service_test.go`

**Interfaces:**
- Produces:
  ```go
  type MetricQuery struct { Metric string; Param string; Players PlayerSelector; Filter GameFilter }
  type PlayerSelector struct { Me bool; Name string; Race string } // default Me
  type MetricValue struct { GameID string; PlayedAt time.Time; Player string; Matchup, Map, Result string; Value float64 }
  type HistoryStats struct { Metric, Param string; Overall domain.Summary; Groups map[string]domain.Summary; Values []MetricValue /*capped by limit*/ ; Truncated bool }
  type QueryResult struct { Columns []string; Rows [][]any; Truncated bool }
  func NewHistoryService(idx GameIndex, ix *Indexer) *HistoryService
  func (h *HistoryService) FindGames(ctx, GameFilter) ([]GameRecord, int, error)
  func (h *HistoryService) Stats(ctx, MetricQuery, groupBy string /*"","matchup","map","month","result"*/) (HistoryStats, error)
  func (h *HistoryService) Schema() SchemaDoc
  func (h *HistoryService) Query(ctx, sql string) (QueryResult, error)
  ```
- Metrics (exact names; unknown metric → error listing these): `win_rate` (value 1/0 per game; summary mean = rate), `apm`, `duration` (s), `townhall_time` (param 2..4, s), `first_time` (param unit/structure type, s), `upgrade_time` (param upgrade name, s), `workers_at` (param minute), `army_value_at` (param minute), `bank_at` (param minute), `supply_blocked_seconds` (param minute: Σ blocked seconds starting before it), `engagement_losses` (param minute: Σ lost value in fights starting before it). Games lacking the milestone are excluded from the summary and counted in `Groups["_missing"].Count`.
- Read-only SQL: separate `sql.DB` opened with `file:<path>?mode=ro&_pragma=query_only(1)`; reject unless the statement (comments stripped, trailing `;` trimmed) starts with `SELECT` or `WITH` and contains no other `;` outside string literals; `context.WithTimeout(10s)`; stop scanning at 500 rows → `Truncated`. `[]byte` values returned as strings.

- [ ] **Step 1: Failing tests:** `TestMetric_TownhallTime`, `TestMetric_WinRateSummary`, `TestMetric_PlayerSelectorRace` (aggregates all Zerg players in reference games), `TestMetric_MissingExcluded`, `TestStats_GroupByMatchup`, `TestQuery_RejectsWrites` (`DELETE`, `SELECT 1; DROP TABLE games`, `PRAGMA writable_schema=1`, `ATTACH` → error; DB unchanged), `TestQuery_AllowsCTE`, `TestQuery_RowCap` (600-row CTE → 500 rows, Truncated), `TestQuery_SemicolonInString` (`SELECT ';'` ok).
- [ ] **Step 2:** FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `feat: history stats and read-only SQL`.

### Task 12: MCP adapter — all tools

**Files:**
- Create: `internal/adapter/mcp/server.go`, `game_tools.go`, `history_tools.go`, `format.go`, `server_test.go`

**Interfaces:**
- Consumes: `*usecase.GameService`, `*usecase.HistoryService`, `*usecase.Indexer`.
- Produces: `func NewServer(g *usecase.GameService, h *usecase.HistoryService, ix *usecase.Indexer, version string) *mcp.Server`.
- Tools (names exact, as in the spec): `get_game_overview`, `get_build_order`, `get_economy_timeline`, `get_army_timeline`, `get_game_state_at`, `get_engagements`, `get_signals`, `get_events`, `index_replays`, `get_index_status`, `find_games`, `history_stats`, `describe_index_schema`, `query_index`. Registered via `mcp.AddTool` with typed input/output structs; every field has a `jsonschema` description. Common inputs: `game_id`, `path` (exactly one), `player` (`"me"`, slot, or name; omitted = all players where meaningful), times as `"m:ss"` strings or seconds (`at`, `from`, `to`, `until`), `every` seconds, `limit`, `offset`.
- Output conventions (`format.go`): every time field becomes `{"s": 75.0, "clock": "1:15"}`; player IDs replaced by `{id, name, race, is_me}`; `best_effort` games carry `"warning": "parsed with fallback protocol <fb> for build <b>; data may be incomplete"`; use-case errors map to tool errors (`IsError` result) with the message text, never a Go panic.
- Tool descriptions state data limits from the spec ("Data limits" section) where relevant: approximations in `get_build_order`/`get_signals`, "opponent data is ground truth, not what was scouted" in `get_game_state_at`, chrono/inject not available in `get_signals`, schema contract in `describe_index_schema`/`query_index`.

- [ ] **Step 1: Failing test** `TestServer_Tools` using `mcp.NewInMemoryTransports()` + `mcp.NewClient`: `ListTools` returns exactly the 14 names; with services over a temp index built from `testdata/replays` (skip if empty) and `SC2MCP_PLAYER_NAMES` names set to one player in the first replay: each tool called once with valid args returns non-error; `get_game_state_at` with `at:"999:00"` returns `clamped:true`; `get_build_order` with both `game_id` and `path` returns an error result; `query_index` with `DELETE FROM games` returns an error result.
- [ ] **Step 2:** FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `feat: MCP tools`.

### Task 13: Config, main wiring, README, end-to-end check

**Files:**
- Create: `internal/config/config.go`, `internal/config/config_test.go`, `cmd/sc2mcp/main.go`, `README.md`

**Interfaces:**
- Produces: `type Config struct { ReplayDirs, ReferenceDirs, PlayerNames []string; DBPath string }`; `func Load(args []string, getenv func(string) string) (Config, error)`.
- main: load config → `sqlite.Open` → `fs.NewSource` → `s2prot.NewParser` → `usecase.NewLRU(8)` → services → start `Indexer.Run(ctx, "")` in a goroutine (log result to stderr) → `server.Run(ctx, &mcp.StdioTransport{})`. Warn on stderr when `PlayerNames` is empty ("`me` will not resolve").
- README: what it is, build (`go build -o sc2mcp ./cmd/sc2mcp`), env vars, a Claude Code MCP config snippet (`claude mcp add sc2 -e SC2MCP_PLAYER_NAMES=... -- /abs/path/sc2mcp`), tool list one line each, data limits.

- [ ] **Step 1: Failing tests:** `TestLoad_EnvAndFlags` (flag overrides env; `"A, b ,C"` → `[A b C]`; replay dirs split on `:`), `TestLoad_Defaults` (DB under `UserConfigDir()/sc2mcp/index.db`; default replay dir glob).
- [ ] **Step 2:** FAIL. **Step 3:** implement config, main, README. **Step 4:** PASS; `go vet ./... && go test -race ./...` all green.
- [ ] **Step 5: End-to-end.** `go build -o sc2mcp ./cmd/sc2mcp`, then run it against the full collection with `SC2MCP_REPLAY_DIRS=$HOME/Desktop/replays-sc2 SC2MCP_PLAYER_NAMES=TossOfACliff,ClapYouToss,clafoutoss SC2MCP_DB=$(mktemp -d)/i.db` driven by a throwaway Go client in the scratchpad (not committed): wait for `get_index_status.running=false`; expect ~77 games, report Failed count with reasons; call `find_games {is_mine:true}`, `history_stats {metric:"townhall_time", param:"3", group_by:"matchup"}`, and every single-game tool on one PvZ game. Paste the outputs' sizes (bytes) — any single response > 50 KB with default args is a bug to fix (lower defaults/caps).
- [ ] **Step 6: Commit** `feat: config, main and README`.
