package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

// MetricValues returns m.Metric for every player selected by m.Players in
// every parsed game matching m.Filter (Limit and Offset ignored), ordered by
// m.Filter.Order then player_id. The filter's matchup, result and opponent
// conditions are judged from each selected player (not the game's
// perspective player), consistent with the values' Matchup and Result. Value is NaN when the player lacks the
// data. Minute metrics (…_at, supply_blocked_seconds, engagement_losses)
// are missing for games shorter than the minute.
func (x *Index) MetricValues(ctx context.Context, m usecase.MetricQuery) ([]usecase.MetricValue, error) {
	expr, args, err := metricExpr(m.Metric, m.Param)
	if err != nil {
		return nil, err
	}
	// Matchup, Result and opponent filters are judged from the selected
	// player sp, the player each value belongs to.
	order, conds, fargs, err := gameFilter(m.Filter, "sp")
	if err != nil {
		return nil, err
	}
	args = append(args, fargs...)
	conds = append(conds, `g.parse_status <> 'failed'`)
	sel := m.Players
	if sel.Me || sel.Name == "" && sel.Race == "" {
		conds = append(conds, `sp.is_me = 1`)
	}
	if sel.Name != "" {
		conds = append(conds, `sp.name_norm = ?`)
		args = append(args, domain.NormalizeName(sel.Name))
	}
	if sel.Race != "" {
		r, err := raceInitial(sel.Race)
		if err != nil {
			return nil, err
		}
		conds = append(conds, `substr(sp.race, 1, 1) = ?`)
		args = append(args, r)
	}

	q := `SELECT g.id, g.played_at, g.map, sp.name, sp.race, sp.result,
		COALESCE((SELECT o.race FROM players o WHERE o.game_id = g.id AND o.team <> sp.team ORDER BY o.player_id LIMIT 1), ''),
		` + expr + `
		FROM games g
		JOIN players sp ON sp.game_id = g.id
		WHERE ` + strings.Join(conds, ` AND `) + `
		ORDER BY ` + order + `, sp.player_id`
	rows, err := x.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("metric %s: %w", m.Metric, err)
	}
	defer rows.Close()
	var out []usecase.MetricValue
	for rows.Next() {
		var (
			v                     usecase.MetricValue
			playedAt              sql.NullString
			race, oppRace, result string
			value                 sql.NullFloat64
		)
		if err := rows.Scan(&v.GameID, &playedAt, &v.Map, &v.Player, &race, &result, &oppRace, &value); err != nil {
			return nil, err
		}
		if playedAt.Valid {
			t, err := time.Parse(time.RFC3339, playedAt.String)
			if err != nil {
				return nil, fmt.Errorf("game %s: bad played_at %q: %w", v.GameID, playedAt.String, err)
			}
			v.PlayedAt = t
		}
		if race != "" && oppRace != "" {
			v.Matchup = race[:1] + "v" + oppRace[:1]
		}
		v.Result = result
		v.Value = math.NaN()
		if value.Valid {
			v.Value = value.Float64
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// metricExpr returns the SQL expression (over games g and the selected
// player sp) computing the metric, NULL when missing, with its args.
func metricExpr(metric, param string) (string, []any, error) {
	param = strings.TrimSpace(param)
	milestone := func(key string) (string, []any, error) {
		return `(SELECT MIN(m.at_s) FROM milestones m WHERE m.game_id = g.id AND m.player_id = sp.player_id AND m.key = ? COLLATE NOCASE)`, []any{key}, nil
	}
	named := func(prefix, what string) (string, []any, error) {
		if param == "" {
			return "", nil, fmt.Errorf("metric %s needs param: the %s name", metric, what)
		}
		return milestone(prefix + param)
	}
	// minute parses param as a whole game minute.
	minute := func() (int, error) {
		n, err := strconv.Atoi(param)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("metric %s needs param: a whole game minute >= 0 (e.g. \"6\"), got %q", metric, param)
		}
		return n, nil
	}
	snapshot := func(col string) (string, []any, error) {
		n, err := minute()
		if err != nil {
			return "", nil, err
		}
		return `(SELECT s.` + col + ` FROM snapshots s WHERE s.game_id = g.id AND s.player_id = sp.player_id AND s.minute = ?)`, []any{n}, nil
	}

	switch metric {
	case "win_rate":
		return `CASE sp.result WHEN 'Win' THEN 1.0 WHEN 'Loss' THEN 0.0 END`, nil, nil
	case "apm":
		return `sp.apm`, nil, nil
	case "duration":
		return `g.duration_s`, nil, nil
	case "townhall_time":
		if param != "2" && param != "3" && param != "4" {
			return "", nil, fmt.Errorf("metric townhall_time needs param 2, 3 or 4 (which town hall), got %q", param)
		}
		return milestone("townhall_" + param)
	case "first_time":
		return named("first:", "unit or structure type (e.g. Stalker, Barracks)")
	case "upgrade_time":
		return named("upgrade:", "upgrade (e.g. WarpGateResearch)")
	case "workers_at":
		return snapshot("workers")
	case "army_value_at":
		return snapshot("army_value")
	case "bank_at":
		return snapshot("bank")
	case "supply_blocked_seconds":
		n, err := minute()
		if err != nil {
			return "", nil, err
		}
		s := float64(n * 60)
		return `CASE WHEN g.duration_s >= ? THEN COALESCE((SELECT SUM(MIN(s.end_s, ?) - s.start_s) FROM signals s
			WHERE s.game_id = g.id AND s.player_id = sp.player_id AND s.kind = 'supply_blocked' AND s.start_s < ?), 0) END`, []any{s, s, s}, nil
	case "engagement_losses":
		n, err := minute()
		if err != nil {
			return "", nil, err
		}
		s := float64(n * 60)
		return `CASE WHEN g.duration_s >= ? THEN COALESCE((SELECT SUM(l.minerals + l.gas) FROM engagement_losses l
			JOIN engagements e ON e.game_id = l.game_id AND e.idx = l.idx
			WHERE l.game_id = g.id AND l.player_id = sp.player_id AND e.start_s < ?), 0) END`, []any{s, s}, nil
	}
	return "", nil, fmt.Errorf("unknown metric %q (want one of: %s)", metric, strings.Join(usecase.MetricNames(), ", "))
}
