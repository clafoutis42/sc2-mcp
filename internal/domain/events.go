package domain

// Event is a tracker event at a game loop.
type Event interface {
	At() Loop
}

// Unit tags are int64(index<<18 | recycle); they uniquely identify a unit
// for the whole game.

// UnitInit: a structure (or morphing unit) started construction.
type UnitInit struct {
	Loop   Loop
	Tag    int64
	Type   string
	Player int
	X, Y   int
}

// UnitBorn: a unit appeared complete (trained, spawned, or present at start).
type UnitBorn struct {
	Loop   Loop
	Tag    int64
	Type   string
	Player int
	X, Y   int
}

// UnitDone: a UnitInit'd unit finished construction.
type UnitDone struct {
	Loop Loop
	Tag  int64
}

// UnitDied: a unit died. KillerPlayer is 0 when unknown/none.
type UnitDied struct {
	Loop         Loop
	Tag          int64
	KillerPlayer int
	X, Y         int
}

// UnitTypeChange: a unit morphed (e.g. CommandCenter -> OrbitalCommand).
type UnitTypeChange struct {
	Loop    Loop
	Tag     int64
	NewType string
}

// UpgradeDone: a player completed an upgrade (includes cosmetics granted at
// loop 0: sprays, reward dances, GameHeart; see IsCosmeticUpgrade).
type UpgradeDone struct {
	Loop   Loop
	Player int
	Name   string
}

// PlayerStats is a periodic (~10 game seconds) economy snapshot.
type PlayerStats struct {
	Loop         Loop
	Player       int
	FoodUsed     float64 // supply, already divided by 4096
	FoodMade     float64 // supply cap, already divided by 4096
	Minerals     int     // current bank
	Gas          int     // current bank
	MineralRate  int     // collection rate per game minute
	GasRate      int     // collection rate per game minute
	Workers      int     // active workers
	ArmyMinerals int     // minerals in active army
	ArmyGas      int     // gas in active army
	LostMinerals int     // cumulative minerals lost (army+economy+tech)
	LostGas      int     // cumulative gas lost (army+economy+tech)
}

// ChatMessage is an in-game chat line. Player is the sender's tracker
// player ID, or 0 when the sender is not a player (e.g. an observer).
type ChatMessage struct {
	Loop   Loop
	Player int
	Text   string
}

func (e UnitInit) At() Loop       { return e.Loop }
func (e UnitBorn) At() Loop       { return e.Loop }
func (e UnitDone) At() Loop       { return e.Loop }
func (e UnitDied) At() Loop       { return e.Loop }
func (e UnitTypeChange) At() Loop { return e.Loop }
func (e UpgradeDone) At() Loop    { return e.Loop }
func (e PlayerStats) At() Loop    { return e.Loop }
