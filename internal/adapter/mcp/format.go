package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

// Time is an in-game clock time: seconds (1 decimal) and "m:ss".
type Time struct {
	S     float64 `json:"s" jsonschema:"in-game seconds"`
	Clock string  `json:"clock" jsonschema:"in-game clock m:ss"`
}

func timeOf(l domain.Loop) Time { return Time{S: round(l.Seconds(), 1), Clock: l.Clock()} }

// timePtr is timeOf for optional times; ok false gives nil.
func timePtr(l domain.Loop, ok bool) *Time {
	if !ok {
		return nil
	}
	t := timeOf(l)
	return &t
}

const timeHelp = `use "m:ss" (e.g. "5:30") or seconds (e.g. 330)`

// TimeArg is a time input: an "m:ss" string or a number of seconds
// (also as a string). Set is false when the argument was omitted or null.
type TimeArg struct {
	Set     bool
	Seconds float64
}

// UnmarshalJSON accepts a non-negative number, a numeric string or "m:ss"
// (seconds may have decimals).
func (a *TimeArg) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if string(b) == "null" {
		*a = TimeArg{}
		return nil
	}
	var secs float64
	var err error
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err = json.Unmarshal(b, &s); err == nil {
			secs, err = parseClock(s)
		}
	} else if err = json.Unmarshal(b, &secs); err == nil && (secs < 0 || math.IsInf(secs, 0)) {
		err = errors.New("negative")
	}
	if err != nil {
		return fmt.Errorf("bad time %s: %s", b, timeHelp)
	}
	*a = TimeArg{Set: true, Seconds: secs}
	return nil
}

// parseClock parses "m:ss[.f]" or plain seconds.
func parseClock(s string) (float64, error) {
	s = strings.TrimSpace(s)
	num := func(p string) (float64, bool) {
		v, err := strconv.ParseFloat(p, 64)
		return v, err == nil && v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) && !strings.ContainsAny(p, "+-eE")
	}
	m, sec, found := strings.Cut(s, ":")
	if !found {
		if v, ok := num(s); ok {
			return v, nil
		}
		return 0, errors.New("not a number")
	}
	mins, err := strconv.Atoi(m)
	secs, ok := num(sec)
	if err != nil || mins < 0 || !ok || secs >= 60 || len(sec) < 2 || strings.HasPrefix(m, "+") {
		return 0, errors.New("not m:ss")
	}
	return float64(mins)*60 + secs, nil
}

// loop converts the argument, or def when unset.
func (a TimeArg) loop(def domain.Loop) domain.Loop {
	if !a.Set {
		return def
	}
	return domain.LoopFromSeconds(a.Seconds)
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// PlayerRef identifies a player in outputs.
type PlayerRef struct {
	ID   int    `json:"id" jsonschema:"player id (1-based tracker id; what the player argument takes as a number)"`
	Name string `json:"name"`
	Race string `json:"race"`
	IsMe bool   `json:"is_me" jsonschema:"true when the name matches a configured player name (SC2MCP_PLAYER_NAMES)"`
}

// roster maps player IDs of one game to their references.
type roster map[int]PlayerRef

func rosterOf(ov usecase.Overview) roster {
	r := roster{}
	for _, p := range ov.Players {
		r[p.ID] = PlayerRef{ID: p.ID, Name: p.Name, Race: string(p.Race), IsMe: p.IsMe}
	}
	return r
}

func (r roster) of(id int) PlayerRef {
	if p, ok := r[id]; ok {
		return p
	}
	if id == 0 {
		return PlayerRef{ID: 0, Name: "neutral"}
	}
	return PlayerRef{ID: id}
}

// ptr is of for optional references: 0 (no player) gives nil.
func (r roster) ptr(id int) *PlayerRef {
	if id == 0 {
		return nil
	}
	p := r.of(id)
	return &p
}

func (r roster) list(ids []int) []PlayerRef {
	out := make([]PlayerRef, len(ids))
	for i, id := range ids {
		out[i] = r.of(id)
	}
	return out
}

// cosmeticUpgrade reports upgrades that are cosmetics, not research
// (sprays, reward dances, the GameHeart marker).
func cosmeticUpgrade(name string) bool {
	return strings.HasPrefix(name, "Spray") || strings.HasPrefix(name, "Reward") || strings.HasPrefix(name, "GameHeart")
}

// noiseUnit reports unit types that are replay bookkeeping, not gameplay:
// minimap beacons and larva (whose "death" is a morph).
func noiseUnit(name string) bool { return strings.HasPrefix(name, "Beacon") || name == "Larva" }

func withoutCosmetic(ups []string) []string {
	out := []string{}
	for _, u := range ups {
		if !cosmeticUpgrade(u) {
			out = append(out, u)
		}
	}
	return out
}

// warning is the best_effort caveat every single-game output carries.
func warning(ov usecase.Overview) string {
	if ov.Status != domain.StatusBestEffort {
		return ""
	}
	if ov.FallbackBuild == 0 {
		return fmt.Sprintf("parsed best-effort for build %d; data may be incomplete", ov.Build)
	}
	return fmt.Sprintf("parsed with fallback protocol %d for build %d; data may be incomplete", ov.FallbackBuild, ov.Build)
}

// toolError turns a use-case error into the message the agent sees.
func toolError(tool string, err error) error {
	if errors.Is(err, usecase.ErrArcade) {
		return fmt.Errorf("%s is not available for arcade games; only get_game_overview", tool)
	}
	return err
}

// Summary is a rounded domain.Summary.
type Summary struct {
	Count  int     `json:"count"`
	Mean   float64 `json:"mean"`
	Median float64 `json:"median"`
	P25    float64 `json:"p25"`
	P75    float64 `json:"p75"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
}

func summaryOf(s domain.Summary) Summary {
	r := func(v float64) float64 { return round(v, 3) }
	return Summary{Count: s.Count, Mean: r(s.Mean), Median: r(s.Median), P25: r(s.P25), P75: r(s.P75), Min: r(s.Min), Max: r(s.Max)}
}

// MetricValueOut is one non-missing metric value.
type MetricValueOut struct {
	GameID   string  `json:"game_id"`
	PlayedAt string  `json:"played_at,omitempty"`
	Player   string  `json:"player"`
	Matchup  string  `json:"matchup,omitempty"`
	Map      string  `json:"map,omitempty"`
	Result   string  `json:"result,omitempty"`
	Value    float64 `json:"value"`
}

type historyStatsOut struct {
	Metric    string             `json:"metric"`
	Param     string             `json:"param,omitempty"`
	Unit      string             `json:"unit"`
	Overall   Summary            `json:"overall" jsonschema:"summary over all non-missing values"`
	Groups    map[string]Summary `json:"groups,omitempty" jsonschema:"summary per group_by value"`
	Missing   int                `json:"missing" jsonschema:"selected player-games without a value (excluded from every summary)"`
	Values    []MetricValueOut   `json:"values" jsonschema:"one page of the non-missing values"`
	Total     int                `json:"total" jsonschema:"non-missing values across all pages"`
	Offset    int                `json:"offset"`
	Truncated bool               `json:"truncated" jsonschema:"more values after this page; raise offset"`
}

var metricUnits = map[string]string{
	"win_rate": "1 = win, 0 = loss (mean = win rate)", "apm": "actions per minute",
	"duration": "seconds", "townhall_time": "seconds", "first_time": "seconds", "upgrade_time": "seconds",
	"supply_blocked_seconds": "seconds", "workers_at": "workers",
	"army_value_at": "minerals+gas", "bank_at": "minerals+gas", "engagement_losses": "minerals+gas",
}

// statsOut formats HistoryStats; NaN values never reach JSON.
func statsOut(st usecase.HistoryStats) historyStatsOut {
	out := historyStatsOut{
		Metric: st.Metric, Param: st.Param, Unit: metricUnits[st.Metric],
		Overall: summaryOf(st.Overall), Total: st.Overall.Count, Truncated: st.Truncated, Values: []MetricValueOut{},
	}
	for k, g := range st.Groups {
		if k == usecase.MissingGroup {
			out.Missing = g.Count
			continue
		}
		if out.Groups == nil {
			out.Groups = map[string]Summary{}
		}
		out.Groups[k] = summaryOf(g)
	}
	for _, v := range st.Values {
		if math.IsNaN(v.Value) || math.IsInf(v.Value, 0) {
			continue
		}
		mv := MetricValueOut{GameID: v.GameID, Player: v.Player, Matchup: v.Matchup, Map: v.Map, Result: v.Result, Value: round(v.Value, 3)}
		if !v.PlayedAt.IsZero() {
			mv.PlayedAt = v.PlayedAt.UTC().Format("2006-01-02T15:04Z")
		}
		out.Values = append(out.Values, mv)
	}
	return out
}

// pageArgs is the paging input of every list-returning tool.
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

// page is the paging output of every list-returning tool.
type page struct {
	Total     int  `json:"total" jsonschema:"matching results across all pages"`
	Offset    int  `json:"offset"`
	Truncated bool `json:"truncated" jsonschema:"more results after this page; raise offset"`
}

// paginate returns one page of items (limit default 50, max 500).
func paginate[T any](items []T, p pageArgs) ([]T, page) {
	limit := p.Limit
	if limit == 0 {
		limit = usecase.DefaultLimit
	}
	limit = min(limit, usecase.MaxLimit)
	start := min(p.Offset, len(items))
	end := min(start+limit, len(items))
	return orEmpty(items[start:end]), page{Total: len(items), Offset: p.Offset, Truncated: end < len(items)}
}
