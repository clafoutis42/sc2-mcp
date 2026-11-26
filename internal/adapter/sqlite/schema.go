package sqlite

import "github.com/clafoutis/scii-mcp/internal/usecase"

// schemaVersion is the current schema version, stored in meta.schema_version.
const schemaVersion = 1

// migrations[i] upgrades the schema from version i to i+1.
var migrations = []string{
	`
CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT
);

CREATE TABLE games (
	id               TEXT PRIMARY KEY,
	path             TEXT NOT NULL UNIQUE,
	size             INTEGER NOT NULL,
	mod_time         INTEGER NOT NULL,
	played_at        TEXT,
	map              TEXT NOT NULL,
	mode             TEXT NOT NULL,
	duration_s       REAL NOT NULL,
	build            INTEGER NOT NULL,
	fallback_build   INTEGER NOT NULL,
	version          TEXT NOT NULL,
	is_blizzard_map  INTEGER NOT NULL,
	is_mine          INTEGER NOT NULL,
	is_reference     INTEGER NOT NULL,
	parse_status     TEXT NOT NULL,
	parse_error      TEXT NOT NULL,
	analysis_version INTEGER NOT NULL
);
CREATE INDEX games_played_at ON games(played_at);

CREATE TABLE players (
	game_id   TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
	player_id INTEGER NOT NULL,
	slot      INTEGER NOT NULL,
	name      TEXT NOT NULL,
	name_norm TEXT NOT NULL,
	toon      TEXT NOT NULL,
	race      TEXT NOT NULL,
	team      INTEGER NOT NULL,
	result    TEXT NOT NULL,
	mmr       INTEGER NOT NULL,
	apm       INTEGER NOT NULL,
	is_ai     INTEGER NOT NULL,
	is_me     INTEGER NOT NULL,
	PRIMARY KEY (game_id, player_id)
);
CREATE INDEX players_name_norm ON players(name_norm);
CREATE INDEX players_is_me ON players(is_me);

CREATE TABLE milestones (
	game_id   TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
	player_id INTEGER NOT NULL,
	key       TEXT NOT NULL,
	at_s      REAL NOT NULL
);
CREATE INDEX milestones_game ON milestones(game_id);
CREATE INDEX milestones_key ON milestones(key);

CREATE TABLE snapshots (
	game_id      TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
	player_id    INTEGER NOT NULL,
	minute       INTEGER NOT NULL,
	workers      INTEGER NOT NULL,
	supply_used  REAL NOT NULL,
	supply_cap   REAL NOT NULL,
	bank         REAL NOT NULL,
	mineral_rate REAL NOT NULL,
	gas_rate     REAL NOT NULL,
	army_supply  REAL NOT NULL,
	army_value   INTEGER NOT NULL
);
CREATE INDEX snapshots_game ON snapshots(game_id, player_id, minute);

CREATE TABLE signals (
	game_id   TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
	player_id INTEGER NOT NULL,
	kind      TEXT NOT NULL,
	start_s   REAL NOT NULL,
	end_s     REAL NOT NULL,
	magnitude REAL NOT NULL,
	detail    TEXT NOT NULL
);
CREATE INDEX signals_game ON signals(game_id);

CREATE TABLE engagements (
	game_id      TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
	idx          INTEGER NOT NULL,
	start_s      REAL NOT NULL,
	end_s        REAL NOT NULL,
	x            INTEGER NOT NULL,
	y            INTEGER NOT NULL,
	near_base_of INTEGER NOT NULL,
	PRIMARY KEY (game_id, idx)
);

CREATE TABLE engagement_losses (
	game_id   TEXT NOT NULL,
	idx       INTEGER NOT NULL,
	player_id INTEGER NOT NULL,
	minerals  INTEGER NOT NULL,
	gas       INTEGER NOT NULL,
	supply    REAL NOT NULL,
	FOREIGN KEY (game_id, idx) REFERENCES engagements(game_id, idx) ON DELETE CASCADE
);
CREATE INDEX engagement_losses_game ON engagement_losses(game_id, idx);
`,
}

const (
	gameIDDesc   = "games.id of the game."
	playerIDDesc = "players.player_id of the player (join players ON game_id AND player_id)."
)

func col(name, typ, desc string) usecase.ColumnDoc {
	return usecase.ColumnDoc{Name: name, Type: typ, Description: desc}
}

// schemaDoc is the agent-facing description of the schema. Every column of
// every table must be described here (enforced by a test).
var schemaDoc = usecase.SchemaDoc{
	Version: schemaVersion,
	Tables: []usecase.TableDoc{
		{Name: "meta", Description: "Index metadata as key/value pairs. Keys: schema_version (this schema's version, \"1\"), player_names (JSON array of the configured names identifying \"me\", as last applied to is_me/is_mine).",
			Columns: []usecase.ColumnDoc{
				col("key", "TEXT", "Metadata key (schema_version, player_names)."),
				col("value", "TEXT", "Metadata value, as text."),
			}},
		{Name: "games", Description: "One row per indexed replay file. Failed parses are kept (parse_status='failed') with empty game data. " +
			"Matchup is not stored: derive it from players (my race initial || 'v' || an opponent's race initial; opponents are players on another team). " +
			"find_games uses the same rule: its matchup (e.g. 'PvZ') is read from the me-player's perspective (lowest player_id with is_me = 1) in my games, " +
			"and from the lowest player_id's perspective in other games; 'PvZ' matches when that player is Protoss and at least one opponent is Zerg. " +
			"Its result filter is that same player's result; its opponent_name/opponent_race filters match any opponent of that player.",
			Columns: []usecase.ColumnDoc{
				col("id", "TEXT", "Game ID: first 16 hex chars of the SHA-256 of the replay file content. Stable when the file is moved or renamed."),
				col("path", "TEXT", "Absolute path of the replay file when last indexed."),
				col("size", "INTEGER", "Replay file size in bytes (change detection)."),
				col("mod_time", "INTEGER", "Replay file modification time, Unix nanoseconds (change detection)."),
				col("played_at", "TEXT", "When the game was played, RFC3339 in UTC (e.g. '2026-11-20T21:30:05Z'); compares correctly as text and works with SQLite date functions. NULL if unknown (failed parse)."),
				col("map", "TEXT", "Map name as shown in game (e.g. 'Alcyone LE'). Empty for failed parses."),
				col("mode", "TEXT", "Game mode from the player/team layout: '1v1', '2v2', '3v3', '4v4', 'FFA', 'vsAI', 'arcade' or 'other'."),
				col("duration_s", "REAL", "Game length in game seconds (Faster speed, 22.4 loops per second)."),
				col("build", "INTEGER", "SC2 base build number the replay was recorded with."),
				col("fallback_build", "INTEGER", "Protocol build used to decode the replay when its own was unavailable; 0 when the replay's own protocol was used."),
				col("version", "TEXT", "SC2 game version string (e.g. '5.0.14.95299')."),
				col("is_blizzard_map", "INTEGER", "1 if the map is an official Blizzard (ladder/melee) map, else 0."),
				col("is_mine", "INTEGER", "1 if any player of the game is me (players.is_me = 1), else 0. Recomputed whenever the configured player names change."),
				col("is_reference", "INTEGER", "1 if the file comes from a reference directory (pro/reference games), else 0. Independent of is_mine."),
				col("parse_status", "TEXT", "'ok' (decoded with its own protocol), 'best_effort' (fallback protocol or partially decoded: data may be incomplete) or 'failed' (not decodable; no players or child rows)."),
				col("parse_error", "TEXT", "Parse error or warning text; empty when none."),
				col("analysis_version", "INTEGER", "Version of the analysis code that produced the derived rows; games are re-analysed when it increases."),
			}},
		{Name: "players", Description: "Game participants (observers excluded), one row per player per game.",
			Columns: []usecase.ColumnDoc{
				col("game_id", "TEXT", gameIDDesc),
				col("player_id", "INTEGER", "Player ID within the game, 1-based (the ID shown in tool results; also the owner ID in other tables)."),
				col("slot", "INTEGER", "Lobby slot index, 0-based."),
				col("name", "TEXT", "Display name, clan tag kept as '<CLAN>Name' when present."),
				col("name_norm", "TEXT", "Normalized name for matching: clan tag and markup removed, trimmed, lower-cased (e.g. 'clapyoutoss'). Compare against lower-case names."),
				col("toon", "TEXT", "Battle.net handle 'region-S2-realm-id', stable across name changes; empty for AI."),
				col("race", "TEXT", "Race: 'Terran', 'Protoss', 'Zerg' or 'Random'; may be empty if unknown. substr(race,1,1) gives the matchup initial (T/P/Z/R)."),
				col("team", "INTEGER", "Team number, 1-based. Opponents are players with a different team."),
				col("result", "TEXT", "Outcome for this player: 'Win', 'Loss', 'Tie' or 'Unknown'."),
				col("mmr", "INTEGER", "Matchmaking rating at game start; 0 when unknown."),
				col("apm", "INTEGER", "Average actions per minute over the game."),
				col("is_ai", "INTEGER", "1 if the player is a computer AI, else 0."),
				col("is_me", "INTEGER", "1 if the name matches one of the configured player names (clan tags and case ignored), else 0."),
			}},
		{Name: "milestones", Description: "Key timings per player. Keys: 'townhall_2', 'townhall_3', 'townhall_4' (construction START of the 2nd/3rd/4th town hall, cancelled ones included); " +
			"'first:<Type>' (first non-worker, non-town-hall unit or structure of that type born, started or morphed into, e.g. 'first:Stalker', 'first:Barracks'; structures count from construction start); " +
			"'upgrade:<Name>' (upgrade research COMPLETION, e.g. 'upgrade:WarpGateResearch'); 'workers_22', 'workers_44', 'workers_66' (first stats sample with at least that many workers). " +
			"A missing row means the milestone never happened.",
			Columns: []usecase.ColumnDoc{
				col("game_id", "TEXT", gameIDDesc),
				col("player_id", "INTEGER", playerIDDesc),
				col("key", "TEXT", "Milestone key (see table description)."),
				col("at_s", "REAL", "When the milestone happened, game seconds from game start."),
			}},
		{Name: "snapshots", Description: "Per player per game minute (minute 0 to the last full minute) economy and army sample.",
			Columns: []usecase.ColumnDoc{
				col("game_id", "TEXT", gameIDDesc),
				col("player_id", "INTEGER", playerIDDesc),
				col("minute", "INTEGER", "Game minute of the sample (at minute*60 game seconds)."),
				col("workers", "INTEGER", "Worker units alive."),
				col("supply_used", "REAL", "Supply used (food)."),
				col("supply_cap", "REAL", "Supply cap (food provided, max 200)."),
				col("bank", "REAL", "Unspent resources, minerals + gas."),
				col("mineral_rate", "REAL", "Mineral collection rate, minerals per game minute."),
				col("gas_rate", "REAL", "Vespene gas collection rate, gas per game minute."),
				col("army_supply", "REAL", "Supply of non-worker units alive."),
				col("army_value", "INTEGER", "Total cost (minerals + gas) of non-worker units alive."),
			}},
		{Name: "signals", Description: "Factual mistake signals per player (time windows with a magnitude, not advice). Kinds: 'supply_blocked', 'bank_high', 'worker_gap', 'production_idle', 'units_lost_without_trade', 'mules'.",
			Columns: []usecase.ColumnDoc{
				col("game_id", "TEXT", gameIDDesc),
				col("player_id", "INTEGER", playerIDDesc),
				col("kind", "TEXT", "Signal kind (see table description)."),
				col("start_s", "REAL", "Window start, game seconds."),
				col("end_s", "REAL", "Window end, game seconds."),
				col("magnitude", "REAL", "Size of the signal; unit depends on kind: seconds (supply_blocked, worker_gap, production_idle), peak bank minerals+gas (bank_high), minerals+gas lost (units_lost_without_trade), number of MULEs (mules)."),
				col("detail", "TEXT", "Human-readable detail (e.g. supply at the block, units lost); may be empty."),
			}},
		{Name: "engagements", Description: "Fights: clusters of unit deaths close in time and space, numbered per game.",
			Columns: []usecase.ColumnDoc{
				col("game_id", "TEXT", gameIDDesc),
				col("idx", "INTEGER", "Engagement number within the game, 0-based, in time order."),
				col("start_s", "REAL", "First death of the fight, game seconds."),
				col("end_s", "REAL", "Last death of the fight, game seconds."),
				col("x", "INTEGER", "Map X coordinate of the deaths' centroid (map cells)."),
				col("y", "INTEGER", "Map Y coordinate of the deaths' centroid (map cells)."),
				col("near_base_of", "INTEGER", "player_id owning the nearest town hall within 25 cells of the fight; 0 if none (fight in the open)."),
			}},
		{Name: "engagement_losses", Description: "What each player lost in an engagement (join engagements ON game_id AND idx).",
			Columns: []usecase.ColumnDoc{
				col("game_id", "TEXT", gameIDDesc),
				col("idx", "INTEGER", "engagements.idx of the fight."),
				col("player_id", "INTEGER", playerIDDesc),
				col("minerals", "INTEGER", "Mineral cost of the units lost."),
				col("gas", "INTEGER", "Vespene gas cost of the units lost."),
				col("supply", "REAL", "Supply of the units lost."),
			}},
	},
	Examples: []string{
		// My win rate per matchup.
		`SELECT substr(me.race,1,1) || 'v' || substr(op.race,1,1) AS matchup,
       COUNT(*) AS games, ROUND(AVG(me.result = 'Win'), 3) AS win_rate
FROM games g
JOIN players me ON me.game_id = g.id AND me.is_me = 1
JOIN players op ON op.game_id = g.id AND op.team <> me.team
WHERE g.mode = '1v1'
GROUP BY matchup ORDER BY games DESC`,
		// My average 3rd base timing per month.
		`SELECT substr(g.played_at, 1, 7) AS month, COUNT(*) AS games, ROUND(AVG(m.at_s), 1) AS avg_third_base_s
FROM games g
JOIN players me ON me.game_id = g.id AND me.is_me = 1
JOIN milestones m ON m.game_id = g.id AND m.player_id = me.player_id AND m.key = 'townhall_3'
GROUP BY month ORDER BY month`,
		// My workers at 6:00 in my last 20 games played in the last 90 days.
		`SELECT g.played_at, g.map, s.workers, s.army_value
FROM games g
JOIN players me ON me.game_id = g.id AND me.is_me = 1
JOIN snapshots s ON s.game_id = g.id AND s.player_id = me.player_id AND s.minute = 6
WHERE g.played_at >= date('now', '-90 days')
ORDER BY g.played_at DESC LIMIT 20`,
		// Total supply-blocked seconds per game, mine, worst first.
		`SELECT g.id, g.played_at, me.result, ROUND(SUM(sg.magnitude), 1) AS blocked_s
FROM games g
JOIN players me ON me.game_id = g.id AND me.is_me = 1
JOIN signals sg ON sg.game_id = g.id AND sg.player_id = me.player_id AND sg.kind = 'supply_blocked'
GROUP BY g.id ORDER BY blocked_s DESC LIMIT 10`,
		// Biggest fights I lost value in, with what the opponents lost.
		`SELECT e.game_id, e.idx, e.start_s,
       SUM(CASE WHEN l.player_id = me.player_id THEN l.minerals + l.gas ELSE 0 END) AS my_loss,
       SUM(CASE WHEN l.player_id <> me.player_id THEN l.minerals + l.gas ELSE 0 END) AS their_loss
FROM engagements e
JOIN engagement_losses l ON l.game_id = e.game_id AND l.idx = e.idx
JOIN players me ON me.game_id = e.game_id AND me.is_me = 1
GROUP BY e.game_id, e.idx ORDER BY my_loss DESC LIMIT 10`,
	},
}

// Schema documents the queryable schema (tables, columns with units and
// semantics, example queries) and how Find interprets its filters.
func (x *Index) Schema() usecase.SchemaDoc {
	doc := schemaDoc
	doc.Tables = append([]usecase.TableDoc(nil), schemaDoc.Tables...)
	doc.Examples = append([]string(nil), schemaDoc.Examples...)
	return doc
}
