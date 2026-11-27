// Package usecase holds the application services and the ports (interfaces)
// that adapters implement. It depends only on the stdlib and domain.
package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// Sentinel errors; match with errors.Is.
var (
	ErrNotFound    = errors.New("game not found")
	ErrArcade      = errors.New("arcade game: only the overview is available")
	ErrFileMissing = errors.New("replay file missing")
)

// ReplayParser decodes a replay file.
type ReplayParser interface {
	Parse(path string) (domain.Replay, error)
}

// ReplayFile is a replay found by a ReplaySource.
type ReplayFile struct {
	Path        string
	Size        int64
	ModTime     time.Time
	IsReference bool
}

// ReplaySource lists replay files and computes their game ID (first 16 hex
// chars of the SHA-256 of the file content).
type ReplaySource interface {
	List() ([]ReplayFile, error)
	// ListDir lists one ad-hoc directory, flagging every file with isReference.
	ListDir(dir string, isReference bool) ([]ReplayFile, error)
	Hash(path string) (string, error)
}

// GameRecord is an indexed game. Replay is stored without events. IsMine is
// output only (computed by the index from its player names).
type GameRecord struct {
	ID, Path            string
	Size                int64
	ModTime             time.Time
	IsMine, IsReference bool
	Replay              domain.Replay
	AnalysisVersion     int
	Error               string
}

// FileState is what the index knows about a file, to detect changes.
type FileState struct {
	ID              string
	Size            int64
	ModTime         time.Time
	AnalysisVersion int
}

// GameFilter selects indexed games. Nil bools and empty strings/zero values
// do not filter.
type GameFilter struct {
	IsMine, IsReference                           *bool
	Matchup                                       string
	Mode, Map, Result, OpponentName, OpponentRace string
	From, To                                      time.Time
	MinDuration, MaxDuration                      float64 // seconds
	Limit, Offset                                 int
	Order                                         string // "date_desc" default
}

// PlayerSelector picks the player(s) a metric is read for, in every game
// matching the filter (one value per selected player per game). The zero
// value means Me. Set fields combine (AND):
//   - Me: players whose name matches a configured player name (is_me).
//   - Name: players with that name (clan tags and case ignored).
//   - Race: players of that race ("Zerg" or its initial "Z"), e.g. every
//     Zerg player of the reference games.
type PlayerSelector struct {
	Me   bool
	Name string
	Race string
}

// MetricQuery asks for one metric (one of MetricNames, with its Param)
// across the games matching Filter, failed parses excluded. Filter's
// Matchup, Result and opponent conditions are judged from each selected
// player (not from the game's perspective player as in Find).
type MetricQuery struct {
	Metric  string
	Param   string
	Players PlayerSelector
	Filter  GameFilter
}

// MetricValue is one metric value for one player in one game. Matchup and
// Result are from that player's perspective (Matchup is their race initial,
// 'v', and the race initial of the lowest player_id on another team). Value
// is NaN when the player lacks the data (milestone never reached, no
// snapshot at that minute, game shorter than the minute, Tie/Unknown result
// for win_rate).
type MetricValue struct {
	GameID               string
	PlayedAt             time.Time
	Player               string
	Matchup, Map, Result string
	Value                float64
}

// QueryResult is the result of a read-only SQL query.
type QueryResult struct {
	Columns   []string
	Rows      [][]any
	Truncated bool
}

// SchemaDoc documents the queryable index schema.
type SchemaDoc struct {
	Version  int
	Tables   []TableDoc
	Examples []string
}

// TableDoc documents one table.
type TableDoc struct {
	Name, Description string
	Columns           []ColumnDoc
}

// ColumnDoc documents one column.
type ColumnDoc struct {
	Name, Type, Description string
}

// GameIndex is the persistent game index.
type GameIndex interface {
	// Upsert replaces the game and its derived rows. Player is_me flags and
	// the game's IsMine are computed from the index's current player names
	// (the last RecomputeMine call); g.IsMine is ignored.
	Upsert(ctx context.Context, g GameRecord, ms []domain.Milestone, snaps []domain.Snapshot, sigs []domain.Signal, eng []domain.Engagement) error
	Get(ctx context.Context, id string) (GameRecord, error)  // ErrNotFound
	Known(ctx context.Context) (map[string]FileState, error) // path → state
	Remove(ctx context.Context, paths []string) error
	// RecomputeMine makes mine the index's current player names (persisted)
	// and recomputes is_me/IsMine of every stored game. Call it with the
	// configured names at the start of each index run, before any Upsert.
	RecomputeMine(ctx context.Context, mine []string) error
	Find(ctx context.Context, f GameFilter) ([]GameRecord, int, error)
	// MetricValues returns the metric for every selected player of every
	// game matching m.Filter (Limit/Offset ignored), in m.Filter.Order, NaN
	// values included. Unknown metric or bad param → error.
	MetricValues(ctx context.Context, m MetricQuery) ([]MetricValue, error)
	Schema() SchemaDoc
	// Query runs one read-only SELECT/WITH statement over the documented
	// schema, capped in rows and time; anything else is rejected.
	Query(ctx context.Context, sql string) (QueryResult, error)
}

// Analyzed is a fully decoded game ready for analysis.
type Analyzed struct {
	ID          string
	Replay      domain.Replay
	Tracker     *domain.UnitTracker
	Engagements []domain.Engagement
}

// ReplayCache keeps recently analyzed games. Implementations must be safe
// for concurrent use.
type ReplayCache interface {
	Get(id string) (*Analyzed, bool)
	Put(id string, a *Analyzed)
}
