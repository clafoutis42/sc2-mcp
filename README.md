> [!WARNING]
> **Prototype.** This project is an early prototype: expect rough edges, approximate
> metrics, and breaking changes to tools and the index schema without notice. Not
> intended for production use.

# sc2mcp

An MCP server that exposes StarCraft II replay data so an AI agent can coach you.
It is a toolbox, not a coach: the server returns facts (build orders, economy and
army timelines, fights, mistake signals, history statistics) and never advice.
The agent does the reasoning.

Replays are parsed locally and indexed into a SQLite database, so questions across
many games ("how fast do I take my third in PvZ?") are cheap.

![Simple Analysis Example:](./docs/gifs/example.gif)

## Build

```
go build -o sc2mcp ./cmd/sc2mcp
```

## Configuration

Each setting is an environment variable with a command-line flag; the flag wins.

| Env var | Flag | Meaning |
|---|---|---|
| `SC2MCP_REPLAY_DIRS` | `-replay-dirs` | Folders of your replays, separated by `:`. `~` and globs are allowed. Default: `~/Library/Application Support/Blizzard/StarCraft II/Accounts/*/*/Replays/Multiplayer` |
| `SC2MCP_REFERENCE_DIRS` | `-reference-dirs` | Folders of reference (pro) replays, separated by `:`. Their games are flagged `is_reference`. That is independent of `is_mine`: a game is mine when one of my player names played in it, so a game of mine stored in a reference folder is both. Default: none |
| `SC2MCP_PLAYER_NAMES` | `-player-names` | Your player names, comma-separated (clan tags and case are ignored). They define "me" and `is_mine`. Without them `me` does not resolve |
| `SC2MCP_DB` | `-db` | Index database path. Default: `<user config dir>/sc2mcp/index.db` |

An index run starts in the background at startup (incremental: only new or changed
files are parsed); the server answers requests meanwhile. Logs go to stderr.

## Claude Code

```
claude mcp add sc2 -e SC2MCP_PLAYER_NAMES=YourName,OldName -- /abs/path/sc2mcp
```

## Tools

- `get_index_status`: indexer progress or last run, and how many games are indexed.
- `index_replays`: (re)index replays incrementally, optionally an extra folder.
- `find_games`: search indexed games (matchup, map, result, opponent, dates...), paginated.
- `history_stats`: a metric across games (win rate, APM, town hall timings, workers/army/bank at a minute...) with summaries and per-group breakdowns.
- `describe_index_schema`: tables and columns of the index, for `query_index`.
- `query_index`: read-only SQL over the index.
- `get_game_overview`: metadata of one game: map, date, players, results, parse status.
- `get_build_order`: structures, morphs and upgrades (optionally units) with time and supply.
- `get_economy_timeline`: workers, supply, unspent resources, collection rates and town halls sampled over time.
- `get_army_timeline`: army supply, value and composition sampled over time.
- `get_game_state_at`: snapshot of every player at one moment.
- `get_engagements`: detected fights with location, duration and losses.
- `get_signals`: factual mistake signals (supply blocks, floating bank, worker gaps, idle production...).
- `get_events`: raw events in a time window.

Single-game tools take a `game_id` (from `find_games`) or the `path` of a replay file.
List-returning tools are paginated (`limit`, `offset`).

## Data limits

- Many values are approximations derived from tracker events (e.g. army value, idle production, engagement positions); tool descriptions flag them.
- Chrono boost and inject larva are not available in replay data, so they cannot be analysed.
- Replays from builds the parser does not fully support are parsed `best_effort`: data may be incomplete, and the output carries a warning.
- Arcade and custom games only have an overview; the analysis tools are unavailable for them.
- Opponent data is ground truth from the replay, not what you scouted: it tells what the opponent did, not what you knew.
