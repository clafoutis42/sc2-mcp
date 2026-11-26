package domain

import "time"

// Race is a player's (assigned) race.
type Race string

const (
	RaceTerran  Race = "Terran"
	RaceProtoss Race = "Protoss"
	RaceZerg    Race = "Zerg"
	RaceRandom  Race = "Random"
)

// Result is a player's game outcome.
type Result string

const (
	ResultWin     Result = "Win"
	ResultLoss    Result = "Loss"
	ResultTie     Result = "Tie"
	ResultUnknown Result = "Unknown"
)

// GameMode classifies a game by its player/team layout.
type GameMode string

const (
	Mode1v1    GameMode = "1v1"
	Mode2v2    GameMode = "2v2"
	Mode3v3    GameMode = "3v3"
	Mode4v4    GameMode = "4v4"
	ModeFFA    GameMode = "FFA"
	ModeVsAI   GameMode = "vsAI"
	ModeArcade GameMode = "arcade"
	ModeOther  GameMode = "other"
)

// ParseStatus tells how trustworthy the decoded replay is.
type ParseStatus string

const (
	// StatusOK means the replay was decoded with its own protocol.
	StatusOK ParseStatus = "ok"
	// StatusBestEffort means decoding used a fallback protocol (see
	// Replay.FallbackBuild) or some event stream was only partially decoded.
	StatusBestEffort ParseStatus = "best_effort"
	// StatusFailed means the replay could not be decoded.
	StatusFailed ParseStatus = "failed"
)

// Player is a game participant. Observers are never Players.
type Player struct {
	ID     int    // tracker-event player ID (1-based; 0 is neutral)
	Slot   int    // lobby slot index
	Name   string // display name, clan tag kept as "<CLAN>Name" when present
	Toon   string // "region-S2-realm-id" handle
	Race   Race
	Team   int // 1-based team number
	Result Result
	MMR    int // 0 = unknown
	APM    int
	IsAI   bool
	Color  string // "#rrggbb"
}

// Replay is a decoded game.
type Replay struct {
	Map           string
	StartedAt     time.Time
	Duration      Loop
	Build         int // the replay's base build
	FallbackBuild int // protocol build used instead of Build; 0 unless best_effort via fallback
	Version       string
	Mode          GameMode
	IsBlizzardMap bool
	Status        ParseStatus
	Players       []Player      // observers excluded
	Events        []Event       // tracker events, loop-ordered
	Chat          []ChatMessage // loop-ordered
}
