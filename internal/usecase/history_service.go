package usecase

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// Paging defaults of list results.
const (
	DefaultLimit = 50
	MaxLimit     = 500
)

// MissingGroup is the HistoryStats.Groups key counting the selected
// player-games that lack the metric (excluded from every other summary).
const MissingGroup = "_missing"

var metricNames = []string{
	"win_rate", "apm", "duration", "townhall_time", "first_time", "upgrade_time",
	"workers_at", "army_value_at", "bank_at", "supply_blocked_seconds", "engagement_losses",
}

// MetricNames lists the metrics MetricQuery.Metric accepts:
//   - win_rate: 1 for a Win, 0 for a Loss (Tie/Unknown missing); the mean is the rate.
//   - apm: average actions per minute. duration: game length, seconds.
//   - townhall_time (param 2, 3 or 4): construction start of that town hall, seconds.
//   - first_time (param unit/structure type), upgrade_time (param upgrade
//     name): first of that type / upgrade completion, seconds.
//   - workers_at, army_value_at, bank_at (param minute): snapshot at that minute.
//   - supply_blocked_seconds (param minute): supply-blocked seconds before that minute.
//   - engagement_losses (param minute): minerals+gas lost in fights starting before that minute.
func MetricNames() []string { return slices.Clone(metricNames) }

var groupBys = []string{"matchup", "map", "month", "result"}

// HistoryStats is a metric summarized across games. Values (newest first
// by default) are one page of the non-missing values, paged by the query's
// Filter.Limit/Offset; Truncated reports more values after the page.
type HistoryStats struct {
	Metric, Param string
	Overall       domain.Summary
	Groups        map[string]domain.Summary
	Values        []MetricValue
	Truncated     bool
}

// HistoryService answers cross-game questions over the index.
type HistoryService struct {
	idx GameIndex
	ix  *Indexer // reserved for index status passthrough; may be nil
}

// NewHistoryService creates a HistoryService over idx.
func NewHistoryService(idx GameIndex, ix *Indexer) *HistoryService {
	return &HistoryService{idx: idx, ix: ix}
}

// clampLimit applies the default (<= 0) and maximum page size.
func clampLimit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	return min(n, MaxLimit)
}

// FindGames returns one page (default 50, max 500 games) of the games
// matching f and the total number of matches.
func (h *HistoryService) FindGames(ctx context.Context, f GameFilter) ([]GameRecord, int, error) {
	f.Limit = clampLimit(f.Limit)
	return h.idx.Find(ctx, f)
}

// Stats computes q.Metric for the selected players of the games matching
// q.Filter and summarizes it overall and, when groupBy is set ("matchup",
// "map", "month" (YYYY-MM, UTC) or "result"), per group. Missing values are
// only counted, in Groups[MissingGroup].
func (h *HistoryService) Stats(ctx context.Context, q MetricQuery, groupBy string) (HistoryStats, error) {
	if !slices.Contains(metricNames, q.Metric) {
		return HistoryStats{}, fmt.Errorf("unknown metric %q (want one of: %s)", q.Metric, strings.Join(metricNames, ", "))
	}
	if groupBy != "" && !slices.Contains(groupBys, groupBy) {
		return HistoryStats{}, fmt.Errorf("unknown group_by %q (want one of: %s, or empty)", groupBy, strings.Join(groupBys, ", "))
	}
	limit, offset := clampLimit(q.Filter.Limit), max(q.Filter.Offset, 0)
	q.Filter.Limit, q.Filter.Offset = 0, 0
	vals, err := h.idx.MetricValues(ctx, q)
	if err != nil {
		return HistoryStats{}, err
	}

	var (
		present []MetricValue
		all     []float64
		groups  = map[string][]float64{}
		missing int
	)
	for _, v := range vals {
		if math.IsNaN(v.Value) {
			missing++
			continue
		}
		present = append(present, v)
		all = append(all, v.Value)
		if groupBy != "" {
			k := groupKey(v, groupBy)
			groups[k] = append(groups[k], v.Value)
		}
	}
	st := HistoryStats{Metric: q.Metric, Param: q.Param, Overall: domain.Describe(all), Groups: map[string]domain.Summary{}}
	for k, g := range groups {
		st.Groups[k] = domain.Describe(g)
	}
	if missing > 0 {
		st.Groups[MissingGroup] = domain.Summary{Count: missing}
	}
	if offset < len(present) {
		end := min(offset+limit, len(present))
		st.Values = present[offset:end]
		st.Truncated = end < len(present)
	}
	return st, nil
}

func groupKey(v MetricValue, groupBy string) string {
	var k string
	switch groupBy {
	case "matchup":
		k = v.Matchup
	case "map":
		k = v.Map
	case "month":
		if !v.PlayedAt.IsZero() {
			k = v.PlayedAt.UTC().Format("2006-01")
		}
	case "result":
		k = v.Result
	}
	if k == "" {
		return "unknown"
	}
	return k
}

// Schema documents the queryable index schema.
func (h *HistoryService) Schema() SchemaDoc { return h.idx.Schema() }

// Query runs one read-only SQL statement over the index (see GameIndex.Query).
func (h *HistoryService) Query(ctx context.Context, sql string) (QueryResult, error) {
	return h.idx.Query(ctx, sql)
}
