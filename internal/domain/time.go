// Package domain holds the stdlib-only core types of the replay analyzer.
package domain

import (
	"fmt"
	"math"
)

// LoopsPerSecond is the SC2 game-loop rate at "Faster" speed.
const LoopsPerSecond = 22.4

// Loop is a game loop (tick) index.
type Loop int64

// Seconds converts the loop to game seconds.
func (l Loop) Seconds() float64 { return float64(l) / LoopsPerSecond }

// Clock formats the loop as m:ss, flooring seconds; minutes are not capped.
func (l Loop) Clock() string {
	total := int64(math.Floor(l.Seconds()))
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// LoopFromSeconds converts game seconds to the nearest loop.
func LoopFromSeconds(s float64) Loop { return Loop(math.Round(s * LoopsPerSecond)) }
