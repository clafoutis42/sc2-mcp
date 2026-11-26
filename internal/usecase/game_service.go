package usecase

import (
	"context"
	"time"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// GameService answers single-game analysis questions.
type GameService struct {
	parser ReplayParser
	idx    GameIndex
	src    ReplaySource
	cache  ReplayCache
	mine   []string
}

// NewGameService builds a GameService. mine are the user's configured player
// names ("me").
func NewGameService(p ReplayParser, idx GameIndex, src ReplaySource, c ReplayCache, mine []string) *GameService {
	return &GameService{parser: p, idx: idx, src: src, cache: c, mine: mine}
}

// Mine returns a copy of the user's configured player names ("me").
func (s *GameService) Mine() []string { return append([]string(nil), s.mine...) }

// OverviewPlayer is a player plus whether it is the user.
type OverviewPlayer struct {
	domain.Player
	IsMe bool
}

// Overview is a game's metadata.
type Overview struct {
	ID            string
	Map           string
	StartedAt     time.Time
	Duration      domain.Loop
	Version       string
	Build         int
	FallbackBuild int
	Mode          domain.GameMode
	IsBlizzardMap bool
	Status        domain.ParseStatus
	Players       []OverviewPlayer
	IsMine        bool // any player is the user
	IsReference   bool // from the index; false when not indexed
	Indexed       bool
	Chat          []domain.ChatMessage
}

// Overview returns the game's metadata; it is available for arcade games.
func (s *GameService) Overview(ctx context.Context, ref GameRef) (Overview, error) {
	a, err := s.Load(ctx, ref)
	if err != nil {
		return Overview{}, err
	}
	r := a.Replay
	ov := Overview{
		ID: a.ID, Map: r.Map, StartedAt: r.StartedAt, Duration: r.Duration, Version: r.Version,
		Build: r.Build, FallbackBuild: r.FallbackBuild, Mode: r.Mode, IsBlizzardMap: r.IsBlizzardMap,
		Status: r.Status, Chat: r.Chat,
	}
	for _, p := range r.Players {
		me := domain.MatchesAny(p.Name, s.mine)
		ov.IsMine = ov.IsMine || me
		ov.Players = append(ov.Players, OverviewPlayer{Player: p, IsMe: me})
	}
	if s.idx != nil {
		if rec, err := s.idx.Get(ctx, a.ID); err == nil {
			ov.Indexed, ov.IsReference = true, rec.IsReference
		}
	}
	return ov, nil
}

func isArcade(r domain.Replay) bool { return !r.IsBlizzardMap || r.Mode == domain.ModeArcade }

// analyzable loads a non-arcade game.
func (s *GameService) analyzable(ctx context.Context, ref GameRef) (*Analyzed, error) {
	a, err := s.Load(ctx, ref)
	if err != nil {
		return nil, err
	}
	if isArcade(a.Replay) {
		return nil, ErrArcade
	}
	return a, nil
}

// players resolves ref to player IDs; "" means every player.
func (s *GameService) players(r domain.Replay, ref PlayerRef) ([]int, error) {
	if ref == "" {
		ids := make([]int, len(r.Players))
		for i, p := range r.Players {
			ids[i] = p.ID
		}
		return ids, nil
	}
	p, err := ResolvePlayer(r, ref, s.mine)
	if err != nil {
		return nil, err
	}
	return []int{p.ID}, nil
}

// perPlayer runs f for each selected player, keyed by player ID.
func perPlayer[T any](s *GameService, ctx context.Context, ref GameRef, pr PlayerRef, f func(a *Analyzed, id int) T) (map[int]T, error) {
	a, err := s.analyzable(ctx, ref)
	if err != nil {
		return nil, err
	}
	ids, err := s.players(a.Replay, pr)
	if err != nil {
		return nil, err
	}
	out := make(map[int]T, len(ids))
	for _, id := range ids {
		out[id] = f(a, id)
	}
	return out, nil
}

// BuildOrder returns build orders keyed by player ID (pr "" = all players).
// opts.Player is ignored.
func (s *GameService) BuildOrder(ctx context.Context, ref GameRef, pr PlayerRef, opts domain.BuildOrderOpts) (map[int][]domain.BuildStep, error) {
	return perPlayer(s, ctx, ref, pr, func(a *Analyzed, id int) []domain.BuildStep {
		o := opts
		o.Player = id
		return domain.BuildOrder(a.Replay, a.Tracker, o)
	})
}

// Economy returns economy timelines keyed by player ID (pr "" = all players).
func (s *GameService) Economy(ctx context.Context, ref GameRef, pr PlayerRef, every domain.Loop) (map[int][]domain.EconomyPoint, error) {
	return perPlayer(s, ctx, ref, pr, func(a *Analyzed, id int) []domain.EconomyPoint {
		return domain.EconomyTimeline(a.Replay, a.Tracker, id, every)
	})
}

// Army returns army timelines keyed by player ID (pr "" = all players).
func (s *GameService) Army(ctx context.Context, ref GameRef, pr PlayerRef, every domain.Loop) (map[int][]domain.ArmyPoint, error) {
	return perPlayer(s, ctx, ref, pr, func(a *Analyzed, id int) []domain.ArmyPoint {
		return domain.ArmyTimeline(a.Replay, a.Tracker, id, every)
	})
}

// StateAt reconstructs the game at a loop.
func (s *GameService) StateAt(ctx context.Context, ref GameRef, at, window domain.Loop) (domain.GameState, error) {
	a, err := s.analyzable(ctx, ref)
	if err != nil {
		return domain.GameState{}, err
	}
	return domain.StateAt(a.Replay, a.Tracker, a.Engagements, at, window), nil
}

// Engagements returns the game's fights.
func (s *GameService) Engagements(ctx context.Context, ref GameRef) ([]domain.Engagement, error) {
	a, err := s.analyzable(ctx, ref)
	if err != nil {
		return nil, err
	}
	return a.Engagements, nil
}

// Signals returns mistake signals for the selected player(s) (pr "" = all),
// in player order.
func (s *GameService) Signals(ctx context.Context, ref GameRef, pr PlayerRef, c domain.SignalConfig) ([]domain.Signal, error) {
	a, err := s.analyzable(ctx, ref)
	if err != nil {
		return nil, err
	}
	ids, err := s.players(a.Replay, pr)
	if err != nil {
		return nil, err
	}
	var out []domain.Signal
	for _, id := range ids {
		out = append(out, domain.Signals(a.Replay, a.Tracker, id, c)...)
	}
	return out, nil
}

// Events returns filtered events; clamped reports that From or To lay
// outside the game and were clamped.
func (s *GameService) Events(ctx context.Context, ref GameRef, f domain.EventFilter) ([]domain.EventRow, bool, error) {
	a, err := s.analyzable(ctx, ref)
	if err != nil {
		return nil, false, err
	}
	_, cf := domain.ClampLoop(f.From, a.Replay.Duration)
	_, ct := domain.ClampLoop(f.To, a.Replay.Duration) // To 0 = end, never clamped
	return domain.FilterEvents(a.Replay, a.Tracker, f), cf || ct, nil
}
