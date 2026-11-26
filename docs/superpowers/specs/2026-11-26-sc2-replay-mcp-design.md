# SC2 Replay MCP Server — Design

Date: 2026-11-26
Status: approved 2026-11-26

## Intent

A Go MCP server that turns StarCraft II replay files into data an AI agent can reason
about, so the agent can coach a player: what to improve in build order and strategy,
and what went wrong in a game.

This project is **the server only** — a toolbox the agent calls. The agent, its prompts
and its coaching logic are out of scope.

The server must support three kinds of questions:

1. **One game, in depth** — build order, economy, army, fights, mistakes signals, and
   "what was the situation at minute X".
2. **Reference games** — pro games or the player's own good games, analysed with the
   same tools, so the agent can contrast *situations* (not raw timing diffs).
3. **The player's history** — trends across many of their games, filtered by matchup,
   result, date, map, etc.

## Goals

- Expose rich, structured, *derived* replay data (not raw event dumps) so the agent's
  context stays small and its numbers are computed reliably by the server.
- Give context, not verdicts: the user was explicit that games are not streamlined and
  raw comparisons mislead. Tools return situations (state, what happened before, what
  the opponent had) so the agent can judge.
- Support history queries over hundreds to thousands of replays quickly.
- Support all game modes: 1v1, team games, vs AI. Metrics are per player; results per
  team; engagements may involve several players.
- Clean architecture: domain and use cases have no dependency on s2prot, SQLite or MCP.

## Non-goals

- Building the coaching agent or writing advice.
- A replay-to-replay "compare" tool that diffs timings (explicitly rejected by the user).
- Full analysis of arcade/custom maps: they get basic info only (players, map,
  duration, chat) because their units and economy don't follow melee rules. *(Claude's
  call.)*
- Live game / in-progress data, replay uploading, web UI, multi-user hosting.

## Anti-goals

- Tools that flood the agent's context (unbounded event lists, full unit dumps).
- Tools that pretend to precision the data doesn't have (see "Data limits").
- Leaking SQLite / s2prot types into the domain.

## Constraints

- Language: Go.
- Parser: `github.com/icza/s2prot` (Apache-2.0). Maintained by contributor PRs that add
  one protocol file per SC2 build; last added builds 97364/97425/97563 on 2026-09-01.
  `s2prot.GetProtocol(baseBuild)` returns nil for unknown builds. **Decided (user):**
  fall back to the newest protocol s2prot knows and mark the game
  `parse_status = best_effort` (with the real and fallback build numbers) in the
  index and in every tool output for that game. If decoding still fails, record
  `parse_status = failed, reason = "unsupported replay build N"`. Never panic.
- MCP: official SDK `github.com/modelcontextprotocol/go-sdk/mcp`, v1.8.0 (latest
  stable). Typed tools via `mcp.AddTool` with struct input/output; schemas inferred
  from `json`/`jsonschema` tags. Transport: stdio.
- Storage: embedded SQLite via pure-Go `modernc.org/sqlite` (no cgo).
- Primary platform: macOS (the user's machine), but nothing macOS-specific beyond the
  default replay path.
- The user's local Go toolchain (goenv shim) is currently broken. *(Claude's call:)*
  repairing it is the first task of the plan.

## Approaches considered

- **A. Stateless** — every call parses files from disk, in-memory cache. Simplest,
  never stale; but history questions re-parse hundreds of files and filtering requires
  opening every one.
- **B. Local index + curated tools** — parse each replay once, store per-game summaries
  in SQLite; curated tools query the index; deep questions re-parse the single file.
  Fast and guided, but the agent can only ask what the tools anticipated.
- **C. B plus a read-only SQL tool** — curated tools for common questions, plus a
  read-only SQL escape hatch over a documented schema for unanticipated questions.

**Chosen: C** (user's pick). The user expects the agent's questions to be
unpredictable; the SQL tool covers what curated tools miss. Trade-off accepted: the
index schema becomes part of the agent-facing contract and must be documented and
kept stable (versioned).

## Architecture

Clean architecture, dependencies pointing inward:

```
cmd/sc2mcp/            main: config, wiring, start stdio server
internal/domain/       entities + pure analysis (no external deps)
internal/usecase/      application services; define ports (interfaces)
internal/adapter/
  s2prot/              ReplayParser port impl: s2prot → domain types
  sqlite/              GameIndex port impl: schema, migrations, queries, read-only SQL
  fs/                  ReplaySource port impl: scan folders, file hashing, change detection
  mcp/                 MCP tool definitions; maps tool I/O ↔ use case DTOs
internal/config/       flags/env parsing
```

Ports (owned by `usecase`):

- `ReplayParser` — `Parse(path) (domain.Replay, error)`; may offer a lighter
  header-only parse for fast indexing of metadata.
- `ReplaySource` — list replay files under configured folders with size/mtime.
- `GameIndex` — upsert game summaries, find/filter games, aggregate stats, run
  read-only SQL, describe schema.
- `ReplayCache` — in-memory LRU of parsed+analysed replays (deep tools re-use it).

Domain owns: `Replay`, `Player`, `Team`, `GameMode`, `Race`, timed events (unit
born/init/died, upgrade, player-stats snapshot, command, chat), plus analysis
functions that turn a `Replay` into derived views (build order, economy timeline,
army timeline, engagements, signals, state-at-time). Static SC2 knowledge lives in the
domain as data tables: worker types, production structures, unit/structure costs and
supply, town halls, and which tracker names are noise (e.g. larva, broodlings, MULE
handling, morphs).

## Identity and configuration

- **Game ID**: SHA-256 of file content (first 16 hex chars exposed). Stable when files
  are moved/renamed. Every tool accepts `game_id` *or* `path`; a path not yet indexed
  is parsed on the fly (and indexed).
- **"Me"**: configured list of player names (multiple accounts/regions), optionally
  with toon handles for exactness. **Decided (user):** `is_me` is inferred from the
  env var `SC2MCP_PLAYER_NAMES`, a comma-separated list of usernames (whitespace
  around entries trimmed); names are never hard-coded. Matching is
  case-insensitive and ignores clan tags. The user's own value:
  `SC2MCP_PLAYER_NAMES=TossOfACliff,ClapYouToss,clafoutoss`. When the list
  changes, `is_me` / `is_mine` are recomputed from stored player names on the
  next index run (no re-parse needed). Each indexed player row gets `is_me`. Tools that
  take a `player` accept a name, a player slot id, or `"me"`.
- **Sources**: `replay_dirs` (the user's own games; default macOS path
  `~/Library/Application Support/Blizzard/StarCraft II/Accounts/*/*/Replays/Multiplayer`)
  and `reference_dirs` (pro/reference games). *(Claude's call, from builder check:)*
  a game carries two independent flags, not one `source` value:
  `is_mine` = one of the configured "me" names played in it (regardless of folder),
  `is_reference` = the file sits in a `reference_dirs` folder. So a good game of the
  user's copied into a reference folder is both, with one ID. A path outside all
  configured folders is indexed with `is_reference = false` and `is_mine` from
  player names, so a downloaded pro replay never pollutes the user's history.
- Config via flags and env vars (`SC2MCP_REPLAY_DIRS`, `SC2MCP_REFERENCE_DIRS`,
  `SC2MCP_PLAYER_NAMES`, `SC2MCP_DB`), DB defaulting to a file in the user config dir.

## Time

All times are exposed as both seconds and `m:ss`, in **in-game clock time**
(game loops / 22.4, i.e. "Faster" speed), matching what the player sees in the replay.

## MCP tools

All list-returning tools take `limit` (sane default, hard max) and a cursor/offset,
and say when results were truncated.

### Single game

| Tool | Returns |
|------|---------|
| `get_game_overview` | map, date, duration, mode, version/build, players (name, race, team, result, MMR if present, APM), is_me, source, parse status |
| `get_build_order` | per player: ordered list of structures, units, upgrades started, with time and supply at the time; options `player`, `until`, `include_units` (workers excluded by default, summarised separately) |
| `get_economy_timeline` | per player, sampled (default every 30s, configurable): workers, supply used/cap, minerals/gas bank, collection rate, bases |
| `get_army_timeline` | per player, sampled: army supply, army value (min/gas), composition by unit type |
| `get_game_state_at` | snapshot at time T for all players: supply, workers, bank, bases, army composition, structures, in-progress production/upgrades, plus notable events in the preceding window (default 60s): fights, losses, expansions, tech started |
| `get_engagements` | detected fights: start/end, location (rough map area), participants, units and resource value lost per player |
| `get_signals` | factual mistake signals for a player: supply-blocked periods, bank above thresholds over time, worker-production gaps, idle production structures (where derivable), larva/inject/chrono/MULE usage where derivable, units lost without trades. Facts with times and magnitudes, no advice |
| `get_events` | filtered raw-ish events in a time window: kinds (`unit_born`, `unit_died`, `upgrade`, `chat`, `structure_started`, …), players, unit types; paginated |

### History and reference

| Tool | Returns |
|------|---------|
| `index_replays` | trigger (re)indexing of configured dirs or a given dir; returns counts: new, updated, failed (with reasons, e.g. unsupported build) |
| `get_index_status` | totals per source, last indexed time, failures |
| `find_games` | filter by source, matchup (e.g. `TvZ`), mode, result, map, date range, opponent name/race, duration range; returns game summaries |
| `history_stats` | for a player selector (default `"me"`; or a name, or "all players of race X" — *Claude's call*: milestones are indexed for every player, so reference pros can be aggregated too) a metric across filtered games (e.g. `time_of_3rd_base`, `supply_blocked_seconds_before_6m`, `workers_at_6m`, `apm`, `win_rate`), with optional group_by (matchup, map, month, result) → count/mean/median/p25/p75 plus per-game values |
| `describe_index_schema` | tables, columns, meanings, units, example queries |
| `query_index` | read-only SQL over the index; one statement, SELECT/WITH only, row cap, timeout |

### Read-only SQL safety

Separate connection opened read-only (`mode=ro` + `PRAGMA query_only=ON`), single
statement enforced, statement timeout, row cap with truncation flag. Schema carries a
`schema_version`; changes are migrations, and `describe_index_schema` documents
the current version.

## Index content (per game)

Enough for `find_games`, `history_stats` and most SQL questions without re-parsing:

- `games`: id, path, source, file size/mtime, date, map, mode, duration, build,
  parse status/error.
- `players`: game id, slot, name, toon, race, team, result, MMR, APM, is_me.
- `milestones`: per player key timings — 2nd/3rd/4th town hall, first of each
  structure type, each upgrade started/finished, first of each unit type, worker
  count reached 22/44/66.
- `snapshots`: per player per minute — workers, supply used/cap, bank, collection
  rate, army supply/value.
- `signals`: per player — kind, start, end, magnitude.
- `engagements` / `engagement_losses`: per fight, per player losses.

Exact table/column naming is left to the builder; what's listed is the required
content.

## Indexing behaviour

- On startup, an incremental index runs in the background (new or changed files by
  size+mtime, content hash as identity). Tools stay usable; `get_index_status` shows
  progress.
- `index_replays` triggers the same thing on demand.
- Parse failures are recorded with a reason and never abort the run.
- Analysis code version is stored per game; bumping it re-analyses on next index.

## Data limits (be honest in tool output)

- Tracker events give unit births/deaths, upgrades and player-stats snapshots
  (~every 10s game time); they give no vision and no exact resource spending per
  action. Some metrics are approximations — tool descriptions and outputs must say so
  (e.g. supply-block detection from snapshots + unit timing, idle production inferred
  from production gaps).
- "Opponent had" in state snapshots is ground truth from the replay, not what the
  player scouted. Label it as such.
- Engagement detection is a clustering heuristic over deaths in time and space.

## Testing

- Domain analysis: unit tests with synthetic event streams.
- s2prot adapter: tests against real replays. Source: the user's collection at
  `~/Desktop/replays-sc2/` (mixed own and others' games; PvT/PvZ/PvP subfolders,
  tournament packs). *(Claude's call:)* a handful are copied to
  `testdata/replays/`, which is gitignored (don't commit other people's games);
  replay-dependent tests skip when the folder is empty. Cover each race, and
  team/vs-AI/arcade if any exist in the collection. The unsupported-build path is
  tested with a fake protocol lookup.
- SQLite adapter: tests on a temp DB, including read-only enforcement.
- MCP layer: in-process client/server test calling each tool.

## Left to the builder

- Exact package names inside the layout, DTO shapes, and SQL schema naming.
- Default thresholds (bank levels, worker-gap length, engagement clustering params),
  documented in tool descriptions.
- Unit data tables: source and format (hand-written Go tables are fine).
- Logging (stderr only, since stdout is the MCP channel).
