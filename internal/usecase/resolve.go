package usecase

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// GameRef identifies a game by index ID or by file path; exactly one is set.
type GameRef struct {
	ID, Path string
}

// PlayerRef designates a player: "me", a player number (the 1-based player
// ID shown in results) as a string, or a name (matched with
// domain.NormalizeName).
type PlayerRef string

// Load returns the analyzed game, from the cache when possible.
func (s *GameService) Load(ctx context.Context, ref GameRef) (*Analyzed, error) {
	switch {
	case ref.ID != "" && ref.Path != "":
		return nil, errors.New("give either a game id or a path, not both")
	case ref.ID != "":
		if a, ok := s.cache.Get(ref.ID); ok {
			return a, nil
		}
		rec, err := s.idx.Get(ctx, ref.ID)
		if err != nil {
			return nil, fmt.Errorf("game %s: %w", ref.ID, err)
		}
		if _, err := os.Stat(rec.Path); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: replay file no longer at %s; run index_replays", ErrFileMissing, rec.Path)
		}
		return s.parse(ref.ID, rec.Path)
	case ref.Path != "":
		id, err := s.src.Hash(ref.Path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%w: no replay at %s", ErrFileMissing, ref.Path)
			}
			return nil, fmt.Errorf("hash %s: %w", ref.Path, err)
		}
		if a, ok := s.cache.Get(id); ok {
			return a, nil
		}
		return s.parse(id, ref.Path)
	}
	return nil, errors.New("a game id or a path is required")
}

func (s *GameService) parse(id, path string) (*Analyzed, error) {
	r, err := s.parser.Parse(path)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	t := domain.NewUnitTracker(r.Events)
	a := &Analyzed{ID: id, Replay: r, Tracker: t, Engagements: domain.Engagements(r, t)}
	s.cache.Put(id, a)
	return a, nil
}

// ResolvePlayer finds the player designated by ref in r.
func ResolvePlayer(r domain.Replay, ref PlayerRef, mine []string) (domain.Player, error) {
	want := strings.TrimSpace(string(ref))
	if strings.EqualFold(want, "me") {
		var found []domain.Player
		for _, p := range r.Players {
			if domain.MatchesAny(p.Name, mine) {
				found = append(found, p)
			}
		}
		switch len(found) {
		case 1:
			return found[0], nil
		case 0:
			if len(mine) == 0 {
				return domain.Player{}, fmt.Errorf(`"me" is unset: no player names configured (SC2MCP_PLAYER_NAMES); players are %s`, playerList(r))
			}
			return domain.Player{}, fmt.Errorf(`"me" (configured names: %s) is not in this game; players are %s`, strings.Join(mine, ", "), playerList(r))
		default:
			return domain.Player{}, fmt.Errorf(`"me" is ambiguous: several players match the configured names; players are %s`, playerList(r))
		}
	}
	if n, err := strconv.Atoi(want); err == nil {
		for _, p := range r.Players {
			if p.ID == n {
				return p, nil
			}
		}
		return domain.Player{}, fmt.Errorf("no player %d; players are %s", n, playerList(r))
	}
	norm := domain.NormalizeName(want)
	for _, p := range r.Players {
		if norm != "" && domain.NormalizeName(p.Name) == norm {
			return p, nil
		}
	}
	return domain.Player{}, fmt.Errorf("no player named %q; players are %s", want, playerList(r))
}

func playerList(r domain.Replay) string {
	parts := make([]string, len(r.Players))
	for i, p := range r.Players {
		parts[i] = fmt.Sprintf("%d=%s (%s)", p.ID, p.Name, p.Race)
	}
	return strings.Join(parts, ", ")
}
