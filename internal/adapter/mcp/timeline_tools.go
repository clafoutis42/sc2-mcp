package mcp

import (
	"context"
	"fmt"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

// --- timelines ---

type timelineIn struct {
	GameArgs
	Player string  `json:"player,omitempty" jsonschema:"\"me\" (the configured player), a player id (the 1-based id shown in outputs, not the lobby slot) or a player name (clan tag and case ignored); omit for all players"`
	Every  TimeArg `json:"every,omitempty" jsonschema:"sampling interval, seconds or m:ss; default 30, minimum 5"`
}

func (in timelineIn) every() (domain.Loop, error) {
	if !in.Every.Set {
		return domain.LoopFromSeconds(defaultEvery), nil
	}
	if in.Every.Seconds < minEvery {
		return 0, fmt.Errorf("every must be at least %d seconds", minEvery)
	}
	return domain.LoopFromSeconds(in.Every.Seconds), nil
}

type economyPoint struct {
	Time        Time    `json:"time"`
	Workers     int     `json:"workers"`
	SupplyUsed  float64 `json:"supply_used"`
	SupplyCap   float64 `json:"supply_cap"`
	Minerals    int     `json:"minerals" jsonschema:"unspent minerals"`
	Gas         int     `json:"gas" jsonschema:"unspent gas"`
	MineralRate int     `json:"mineral_rate" jsonschema:"minerals collected per minute"`
	GasRate     int     `json:"gas_rate" jsonschema:"gas collected per minute"`
	Bases       int     `json:"bases" jsonschema:"completed town halls alive"`
}

type playerEconomy struct {
	Player PlayerRef      `json:"player"`
	Points []economyPoint `json:"points"`
}

type economyOut struct {
	header
	EverySeconds float64         `json:"every_s"`
	Players      []playerEconomy `json:"players"`
}

func (t *tools) economy(ctx context.Context, in timelineIn) (economyOut, error) {
	every, err := in.every()
	if err != nil {
		return economyOut{}, err
	}
	ov, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return economyOut{}, err
	}
	eco, err := t.g.Economy(ctx, in.ref(), usecase.PlayerRef(in.Player), every)
	if err != nil {
		return economyOut{}, err
	}
	out := economyOut{header: h, EverySeconds: round(every.Seconds(), 1), Players: []playerEconomy{}}
	for _, id := range inOrder(ov, eco) {
		pe := playerEconomy{Player: r.of(id), Points: []economyPoint{}}
		for _, p := range eco[id] {
			pe.Points = append(pe.Points, economyPoint{
				Time: timeOf(p.Loop), Workers: p.Workers, SupplyUsed: round(p.SupplyUsed, 1), SupplyCap: round(p.SupplyCap, 1),
				Minerals: p.Minerals, Gas: p.Gas, MineralRate: p.MineralRate, GasRate: p.GasRate, Bases: p.Bases,
			})
		}
		out.Players = append(out.Players, pe)
	}
	return out, nil
}

type armyPoint struct {
	Time         Time           `json:"time"`
	ArmySupply   float64        `json:"army_supply"`
	ArmyMinerals int            `json:"army_minerals"`
	ArmyGas      int            `json:"army_gas"`
	Composition  map[string]int `json:"composition" jsonschema:"completed army units alive by type"`
}

type playerArmy struct {
	Player PlayerRef   `json:"player"`
	Points []armyPoint `json:"points"`
}

type armyOut struct {
	header
	EverySeconds float64      `json:"every_s"`
	Players      []playerArmy `json:"players"`
}

func (t *tools) army(ctx context.Context, in timelineIn) (armyOut, error) {
	every, err := in.every()
	if err != nil {
		return armyOut{}, err
	}
	ov, r, h, err := t.game(ctx, in.GameArgs)
	if err != nil {
		return armyOut{}, err
	}
	army, err := t.g.Army(ctx, in.ref(), usecase.PlayerRef(in.Player), every)
	if err != nil {
		return armyOut{}, err
	}
	out := armyOut{header: h, EverySeconds: round(every.Seconds(), 1), Players: []playerArmy{}}
	for _, id := range inOrder(ov, army) {
		pa := playerArmy{Player: r.of(id), Points: []armyPoint{}}
		for _, p := range army[id] {
			pa.Points = append(pa.Points, armyPoint{
				Time: timeOf(p.Loop), ArmySupply: round(p.ArmySupply, 1), ArmyMinerals: p.ArmyMinerals, ArmyGas: p.ArmyGas, Composition: p.Composition,
			})
		}
		out.Players = append(out.Players, pa)
	}
	return out, nil
}
