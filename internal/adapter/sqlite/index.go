// Package sqlite is the SQLite-backed game index (pure Go, modernc.org/sqlite).
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

var _ usecase.GameIndex = (*Index)(nil)

// Index is the persistent game index. It is safe for concurrent use.
type Index struct {
	db *sql.DB
	ro *sql.DB // read-only connection pool for Query

	mu   sync.RWMutex
	mine []string // player names applied by the last RecomputeMine
}

const metaPlayerNames = "player_names"

// Open opens (creating it and its parent directories if needed) the index
// database at path, in WAL mode, and migrates it to the current schema.
func Open(path string) (*Index, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create index dir: %w", err)
	}
	dsn, err := fileURI(path, "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	x := &Index{db: db}
	if err := x.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate index %s: %w", path, err)
	}
	if err := x.loadMine(); err != nil {
		db.Close()
		return nil, fmt.Errorf("load index %s: %w", path, err)
	}
	if x.ro, err = openReadOnly(path); err != nil {
		db.Close()
		return nil, fmt.Errorf("open index %s read-only: %w", path, err)
	}
	return x, nil
}

// Close closes the database.
func (x *Index) Close() error { return errors.Join(x.ro.Close(), x.db.Close()) }

func (x *Index) migrate() error {
	tx, err := x.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v := 0
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='meta'`).Scan(&exists); err != nil {
		return err
	}
	if exists == 1 {
		var s string
		if err := tx.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&s); err != nil {
			return fmt.Errorf("read schema_version: %w", err)
		}
		if v, err = strconv.Atoi(s); err != nil {
			return fmt.Errorf("bad schema_version %q", s)
		}
	}
	if v > schemaVersion {
		return fmt.Errorf("index schema version %d is newer than supported %d", v, schemaVersion)
	}
	if v == schemaVersion {
		return nil
	}
	for ; v < schemaVersion; v++ {
		if _, err := tx.Exec(migrations[v]); err != nil {
			return fmt.Errorf("migration to v%d: %w", v+1, err)
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES ('schema_version', ?)`, strconv.Itoa(schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func (x *Index) loadMine() error {
	var s string
	err := x.db.QueryRow(`SELECT value FROM meta WHERE key=?`, metaPlayerNames).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(s), &x.mine)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Upsert replaces the game (matched by id or by path) and all its derived
// rows in one transaction. players.is_me is computed from the current
// player names (set by RecomputeMine, persisted across Open) and
// games.is_mine is always "any is_me player"; g.IsMine is ignored.
func (x *Index) Upsert(ctx context.Context, g usecase.GameRecord, ms []domain.Milestone, snaps []domain.Snapshot, sigs []domain.Signal, eng []domain.Engagement) error {
	x.mu.RLock()
	mine := x.mine
	x.mu.RUnlock()

	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Child rows go with the game through ON DELETE CASCADE.
	if _, err := tx.ExecContext(ctx, `DELETE FROM games WHERE id = ? OR path = ?`, g.ID, g.Path); err != nil {
		return fmt.Errorf("delete game %s: %w", g.ID, err)
	}

	r := g.Replay
	isMine := false
	isMe := make([]bool, len(r.Players))
	for i, p := range r.Players {
		isMe[i] = domain.MatchesAny(p.Name, mine)
		isMine = isMine || isMe[i]
	}
	var playedAt any
	if !r.StartedAt.IsZero() {
		playedAt = r.StartedAt.UTC().Format(time.RFC3339)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO games (id, path, size, mod_time, played_at, map, mode, duration_s, build, fallback_build,
		version, is_blizzard_map, is_mine, is_reference, parse_status, parse_error, analysis_version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.Path, g.Size, g.ModTime.UnixNano(), playedAt, r.Map, string(r.Mode), r.Duration.Seconds(), r.Build, r.FallbackBuild,
		r.Version, b2i(r.IsBlizzardMap), b2i(isMine), b2i(g.IsReference), string(r.Status), g.Error, g.AnalysisVersion); err != nil {
		return fmt.Errorf("insert game %s: %w", g.ID, err)
	}

	ins := func(query string, rows int, args func(i int) []any) error {
		if rows == 0 {
			return nil
		}
		st, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return err
		}
		defer st.Close()
		for i := range rows {
			if _, err := st.ExecContext(ctx, args(i)...); err != nil {
				return fmt.Errorf("game %s: %w", g.ID, err)
			}
		}
		return nil
	}
	if err := ins(`INSERT INTO players (game_id, player_id, slot, name, name_norm, toon, race, team, result, mmr, apm, is_ai, is_me)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, len(r.Players), func(i int) []any {
		p := r.Players[i]
		return []any{g.ID, p.ID, p.Slot, p.Name, domain.NormalizeName(p.Name), p.Toon, string(p.Race), p.Team, string(p.Result), p.MMR, p.APM, b2i(p.IsAI), b2i(isMe[i])}
	}); err != nil {
		return err
	}
	if err := ins(`INSERT INTO milestones (game_id, player_id, key, at_s) VALUES (?, ?, ?, ?)`, len(ms), func(i int) []any {
		m := ms[i]
		return []any{g.ID, m.Player, m.Key, m.Loop.Seconds()}
	}); err != nil {
		return err
	}
	if err := ins(`INSERT INTO snapshots (game_id, player_id, minute, workers, supply_used, supply_cap, bank, mineral_rate, gas_rate, army_supply, army_value)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, len(snaps), func(i int) []any {
		s := snaps[i]
		return []any{g.ID, s.Player, s.Minute, s.Workers, s.SupplyUsed, s.SupplyCap, s.Bank, s.MineralRate, s.GasRate, s.ArmySupply, s.ArmyValue}
	}); err != nil {
		return err
	}
	if err := ins(`INSERT INTO signals (game_id, player_id, kind, start_s, end_s, magnitude, detail) VALUES (?, ?, ?, ?, ?, ?, ?)`, len(sigs), func(i int) []any {
		s := sigs[i]
		return []any{g.ID, s.Player, string(s.Kind), s.Start.Seconds(), s.End.Seconds(), s.Magnitude, s.Detail}
	}); err != nil {
		return err
	}
	if err := ins(`INSERT INTO engagements (game_id, idx, start_s, end_s, x, y, near_base_of) VALUES (?, ?, ?, ?, ?, ?, ?)`, len(eng), func(i int) []any {
		e := eng[i]
		return []any{g.ID, i, e.Start.Seconds(), e.End.Seconds(), e.X, e.Y, e.NearBaseOf}
	}); err != nil {
		return err
	}
	type loss struct {
		idx int
		l   domain.Loss
	}
	var losses []loss
	for i, e := range eng {
		for _, l := range e.Losses {
			losses = append(losses, loss{i, l})
		}
	}
	if err := ins(`INSERT INTO engagement_losses (game_id, idx, player_id, minerals, gas, supply) VALUES (?, ?, ?, ?, ?, ?)`, len(losses), func(i int) []any {
		l := losses[i]
		return []any{g.ID, l.idx, l.l.Player, l.l.Minerals, l.l.Gas, l.l.Supply}
	}); err != nil {
		return err
	}
	return tx.Commit()
}

const gameCols = `g.id, g.path, g.size, g.mod_time, g.played_at, g.map, g.mode, g.duration_s, g.build, g.fallback_build,
	g.version, g.is_blizzard_map, g.is_mine, g.is_reference, g.parse_status, g.parse_error, g.analysis_version`

type scanner interface{ Scan(dest ...any) error }

func scanGame(s scanner) (usecase.GameRecord, error) {
	var (
		g                         usecase.GameRecord
		modTime                   int64
		playedAt                  sql.NullString
		mode, status              string
		duration                  float64
		blizzard, mine, reference int
	)
	if err := s.Scan(&g.ID, &g.Path, &g.Size, &modTime, &playedAt, &g.Replay.Map, &mode, &duration, &g.Replay.Build, &g.Replay.FallbackBuild,
		&g.Replay.Version, &blizzard, &mine, &reference, &status, &g.Error, &g.AnalysisVersion); err != nil {
		return g, err
	}
	g.ModTime = time.Unix(0, modTime)
	if playedAt.Valid {
		t, err := time.Parse(time.RFC3339, playedAt.String)
		if err != nil {
			return g, fmt.Errorf("game %s: bad played_at %q: %w", g.ID, playedAt.String, err)
		}
		g.Replay.StartedAt = t
	}
	g.Replay.Mode = domain.GameMode(mode)
	g.Replay.Duration = domain.LoopFromSeconds(duration)
	g.Replay.IsBlizzardMap = blizzard == 1
	g.Replay.Status = domain.ParseStatus(status)
	g.IsMine, g.IsReference = mine == 1, reference == 1
	return g, nil
}

// loadPlayers fills Replay.Players (ordered by player_id) of the given games.
func (x *Index) loadPlayers(ctx context.Context, games []usecase.GameRecord) error {
	if len(games) == 0 {
		return nil
	}
	pos := make(map[string]int, len(games))
	args := make([]any, len(games))
	for i, g := range games {
		pos[g.ID] = i
		args[i] = g.ID
	}
	rows, err := x.db.QueryContext(ctx, `SELECT game_id, player_id, slot, name, toon, race, team, result, mmr, apm, is_ai
		FROM players WHERE game_id IN (`+placeholders(len(games))+`) ORDER BY game_id, player_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id           string
			p            domain.Player
			race, result string
			ai           int
		)
		if err := rows.Scan(&id, &p.ID, &p.Slot, &p.Name, &p.Toon, &race, &p.Team, &result, &p.MMR, &p.APM, &ai); err != nil {
			return err
		}
		p.Race, p.Result, p.IsAI = domain.Race(race), domain.Result(result), ai == 1
		i := pos[id]
		games[i].Replay.Players = append(games[i].Replay.Players, p)
	}
	return rows.Err()
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// Get returns the indexed game (players included, no derived rows) or
// usecase.ErrNotFound.
func (x *Index) Get(ctx context.Context, id string) (usecase.GameRecord, error) {
	g, err := scanGame(x.db.QueryRowContext(ctx, `SELECT `+gameCols+` FROM games g WHERE g.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return usecase.GameRecord{}, usecase.ErrNotFound
	}
	if err != nil {
		return usecase.GameRecord{}, err
	}
	games := []usecase.GameRecord{g}
	if err := x.loadPlayers(ctx, games); err != nil {
		return usecase.GameRecord{}, err
	}
	return games[0], nil
}

// Known returns the state of every indexed file, keyed by path.
func (x *Index) Known(ctx context.Context) (map[string]usecase.FileState, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT path, id, size, mod_time, analysis_version FROM games`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]usecase.FileState{}
	for rows.Next() {
		var (
			path    string
			st      usecase.FileState
			modTime int64
		)
		if err := rows.Scan(&path, &st.ID, &st.Size, &modTime, &st.AnalysisVersion); err != nil {
			return nil, err
		}
		st.ModTime = time.Unix(0, modTime)
		out[path] = st
	}
	return out, rows.Err()
}

// Remove deletes the games indexed at paths, with their derived rows.
// Unknown paths are ignored.
func (x *Index) Remove(ctx context.Context, paths []string) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `DELETE FROM games WHERE path = ?`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, p := range paths {
		if _, err := st.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("remove %s: %w", p, err)
		}
	}
	return tx.Commit()
}

// RecomputeMine recomputes players.is_me and games.is_mine from the stored
// player names against mine, and remembers mine for later upserts.
func (x *Index) RecomputeMine(ctx context.Context, mine []string) error {
	x.mu.Lock()
	defer x.mu.Unlock()

	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	type key struct {
		game string
		id   int
	}
	var me, notMe []key
	rows, err := tx.QueryContext(ctx, `SELECT game_id, player_id, name, is_me FROM players`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			k    key
			name string
			was  int
		)
		if err := rows.Scan(&k.game, &k.id, &name, &was); err != nil {
			rows.Close()
			return err
		}
		switch is := domain.MatchesAny(name, mine); {
		case is && was != 1:
			me = append(me, k)
		case !is && was != 0:
			notMe = append(notMe, k)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	set := func(keys []key, v int) error {
		if len(keys) == 0 {
			return nil
		}
		st, err := tx.PrepareContext(ctx, `UPDATE players SET is_me = ? WHERE game_id = ? AND player_id = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, k := range keys {
			if _, err := st.ExecContext(ctx, v, k.game, k.id); err != nil {
				return err
			}
		}
		return nil
	}
	if err := set(me, 1); err != nil {
		return err
	}
	if err := set(notMe, 0); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE games SET is_mine = EXISTS (SELECT 1 FROM players p WHERE p.game_id = games.id AND p.is_me = 1)`); err != nil {
		return err
	}
	names, err := json.Marshal(append([]string{}, mine...))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)`, metaPlayerNames, string(names)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	x.mine = append([]string(nil), mine...)
	return nil
}

var matchupRe = regexp.MustCompile(`^([TPZR])V([TPZR])$`)

// raceInitial accepts a race name or initial ("Zerg", "z") and returns its
// upper-case initial.
func raceInitial(s string) (string, error) {
	u := strings.ToUpper(strings.TrimSpace(s))
	for _, r := range []domain.Race{domain.RaceTerran, domain.RaceProtoss, domain.RaceZerg, domain.RaceRandom} {
		if u == strings.ToUpper(string(r)) || u == string(r)[:1] {
			return string(r)[:1], nil
		}
	}
	return "", fmt.Errorf("unknown race %q (want Terran, Protoss, Zerg, Random or T/P/Z/R)", s)
}

var orders = map[string]string{
	"":              "g.played_at DESC, g.id",
	"date_desc":     "g.played_at DESC, g.id",
	"date_asc":      "g.played_at ASC, g.id",
	"duration_desc": "g.duration_s DESC, g.id",
	"duration_asc":  "g.duration_s ASC, g.id",
}

// perspectiveJoin joins, as "me", the perspective player of each game g:
// the me-player (lowest player_id with is_me) in games that are mine, else
// the lowest player_id.
const perspectiveJoin = `LEFT JOIN players me ON me.game_id = g.id AND me.player_id = COALESCE(
		(SELECT MIN(p.player_id) FROM players p WHERE p.game_id = g.id AND p.is_me = 1),
		(SELECT MIN(p.player_id) FROM players p WHERE p.game_id = g.id))`

// gameFilter translates f (except Limit and Offset) into an ORDER BY clause
// and WHERE conditions with their args, over "games g" and a joined players
// row aliased pov: the player the Matchup, Result and opponent filters are
// judged from (opponents are players on another team than pov). Find passes
// "me" (perspectiveJoin); MetricValues passes its selected player "sp".
func gameFilter(f usecase.GameFilter, pov string) (order string, conds []string, args []any, err error) {
	order, ok := orders[f.Order]
	if !ok {
		return "", nil, nil, fmt.Errorf("unknown order %q (want date_desc, date_asc, duration_desc or duration_asc)", f.Order)
	}
	add := func(cond string, a ...any) {
		conds = append(conds, cond)
		args = append(args, a...)
	}
	opponent := `EXISTS (SELECT 1 FROM players o WHERE o.game_id = g.id AND o.team <> ` + pov + `.team AND `
	if f.IsMine != nil {
		add(`g.is_mine = ?`, b2i(*f.IsMine))
	}
	if f.IsReference != nil {
		add(`g.is_reference = ?`, b2i(*f.IsReference))
	}
	if f.Matchup != "" {
		m := matchupRe.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(f.Matchup)))
		if m == nil {
			return "", nil, nil, fmt.Errorf("bad matchup %q (want e.g. PvZ: race initials T/P/Z/R)", f.Matchup)
		}
		add(`substr(`+pov+`.race, 1, 1) = ?`, m[1])
		add(opponent+`substr(o.race, 1, 1) = ?)`, m[2])
	}
	if f.Mode != "" {
		add(`g.mode = ?`, f.Mode)
	}
	if f.Map != "" {
		add(`instr(lower(g.map), lower(?)) > 0`, f.Map)
	}
	if f.Result != "" {
		add(`lower(`+pov+`.result) = lower(?)`, f.Result)
	}
	if f.OpponentName != "" {
		add(opponent+`o.name_norm = ?)`, domain.NormalizeName(f.OpponentName))
	}
	if f.OpponentRace != "" {
		r, err := raceInitial(f.OpponentRace)
		if err != nil {
			return "", nil, nil, err
		}
		add(opponent+`substr(o.race, 1, 1) = ?)`, r)
	}
	if !f.From.IsZero() {
		add(`g.played_at >= ?`, f.From.UTC().Format(time.RFC3339))
	}
	if !f.To.IsZero() {
		add(`g.played_at <= ?`, f.To.UTC().Format(time.RFC3339))
	}
	if f.MinDuration > 0 {
		add(`g.duration_s >= ?`, f.MinDuration)
	}
	if f.MaxDuration > 0 {
		add(`g.duration_s <= ?`, f.MaxDuration)
	}
	return order, conds, args, nil
}

// Find returns one page of the games matching f, and the total number of
// matches. The perspective player of a game (for Matchup, Result and the
// opponent filters) is the me-player (lowest player_id with is_me) in games
// that are mine, else the lowest player_id; opponents are players on another
// team. Map matches case-insensitively as a substring; OpponentName matches
// a normalized name exactly. Limit <= 0 means no limit.
func (x *Index) Find(ctx context.Context, f usecase.GameFilter) ([]usecase.GameRecord, int, error) {
	order, conds, args, err := gameFilter(f, "me")
	if err != nil {
		return nil, 0, err
	}
	from := `FROM games g ` + perspectiveJoin
	if len(conds) > 0 {
		from += ` WHERE ` + strings.Join(conds, ` AND `)
	}

	var total int
	if err := x.db.QueryRowContext(ctx, `SELECT COUNT(*) `+from, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count games: %w", err)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1 // SQLite: no limit
	}
	rows, err := x.db.QueryContext(ctx, `SELECT `+gameCols+` `+from+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, fmt.Errorf("find games: %w", err)
	}
	var games []usecase.GameRecord
	for rows.Next() {
		g, err := scanGame(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		games = append(games, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := x.loadPlayers(ctx, games); err != nil {
		return nil, 0, err
	}
	return games, total, nil
}
