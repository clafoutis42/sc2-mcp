// Package s2prot adapts github.com/icza/s2prot replay decoding to the domain
// model. No s2prot type escapes this package.
//
// Library findings (s2prot master @ 2026-09-01, mpq @ 2023-03-30):
//
//   - rep.NewFromFile opens the MPQ, decodes the header with the newest
//     protocol (s2prot.DecodeHeader always uses MaxBaseBuild), then calls
//     s2prot.GetProtocol(header.BaseBuild()). Unknown build -> nil protocol ->
//     rep.ErrUnsupportedRepVersion. There is no hook to choose another
//     protocol, so this adapter drives mpq + s2prot itself: every
//     (*s2prot.Protocol).DecodeXxx(contents []byte) takes the raw bytes of one
//     MPQ file (m.FileByName("replay.details"), ...), so decoding with any
//     chosen protocol needs nothing beyond github.com/icza/mpq.
//   - The rep.* wrappers (rep.Details{Struct: ...}, rep.NewInitData, rep.Header,
//     rep.Metadata) are plain views over decoded s2prot.Struct values and are
//     reused here for field access.
//   - DecodeHeader/DecodeDetails/DecodeInitData panic on malformed data;
//     DecodeTrackerEvts/DecodeMessageEvts recover internally, return the
//     events decoded so far plus an error, and log.Println the error (stderr).
//   - IsBlizzardMap: details "isBlizzardMap". AI: details player "control"
//     == 3 (rep.ControlComputer). Observers: details player / lobby slot
//     "observe" != 0; in practice details.playerList already omits them, and a
//     participant always has a tracker PlayerSetup event (playerId, slotId,
//     userId), so "no PlayerSetup for its slot" also marks a non-player.
//   - Slot matching: details player "workingSetSlotId" == lobby slot
//     "workingSetSlotId"; the lobby slot index is PlayerSetup "slotId".
//     Lobby slot "teamId" is the reliable team (details teamId is not).
//   - MMR/APM: replay.gamemetadata.json "Players"[{PlayerID, MMR, APM,
//     Result, AssignedRace}], PlayerID == tracker playerId. MMR is often absent.
//   - Names: details name is HTML-escaped with "<sp/>" between clan tag and
//     name ("&lt;CLAN&gt;<sp/>Name"); kept here as "<CLAN>Name".
//   - Tracker food values are fixed point (x4096). Tags: index<<18 | recycle.
package s2prot

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"sort"

	"github.com/icza/mpq"
	"github.com/icza/s2prot"
	"github.com/icza/s2prot/rep"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// maxFallbackProbe bounds the downward search for an older protocol.
const maxFallbackProbe = 50000

// Parser decodes .SC2Replay files. It is safe for concurrent use.
type Parser struct {
	// lookup returns the protocol for a base build, nil if unknown.
	lookup func(baseBuild int) *s2prot.Protocol
}

// NewParser returns a Parser using s2prot's built-in protocols.
func NewParser() *Parser { return &Parser{lookup: s2prot.GetProtocol} }

// Parse decodes the whole replay, including tracker events and chat.
func (p *Parser) Parse(path string) (domain.Replay, error) { return p.parse(path, true) }

// ParseHeader decodes metadata and players only (no events, no chat).
func (p *Parser) ParseHeader(path string) (domain.Replay, error) { return p.parse(path, false) }

func (p *Parser) parse(path string, withEvents bool) (r domain.Replay, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			r, err = domain.Replay{}, fmt.Errorf("parse replay %s: decoder panic: %v", path, rec)
		}
	}()

	m, err := mpq.NewFromFile(path)
	if err != nil {
		return domain.Replay{}, fmt.Errorf("open replay %s: %w", path, err)
	}
	defer m.Close()

	if len(m.UserData()) < 4 {
		return domain.Replay{}, fmt.Errorf("parse replay %s: missing replay header", path)
	}
	hdr := rep.Header{Struct: s2prot.DecodeHeader(m.UserData())}
	if hdr.Struct == nil {
		return domain.Replay{}, fmt.Errorf("parse replay %s: invalid replay header", path)
	}
	build := int(hdr.BaseBuild())

	proto, fallback := p.protocol(build)
	if proto == nil {
		return domain.Replay{}, fmt.Errorf("parse replay %s: unsupported replay build %d", path, build)
	}

	r, err = decode(m, proto, withEvents)
	if err != nil {
		if fallback != 0 {
			return domain.Replay{}, fmt.Errorf("parse replay %s: unsupported replay build %d (fallback protocol %d: %v)", path, build, fallback, err)
		}
		return domain.Replay{}, fmt.Errorf("parse replay %s: %w", path, err)
	}

	r.Build = build
	r.Version = hdr.VersionString()
	r.Duration = domain.Loop(hdr.Loops())
	if fallback != 0 {
		r.FallbackBuild = fallback
		r.Status = domain.StatusBestEffort
	}
	return r, nil
}

// protocol returns the protocol for build, or the nearest older known one
// (with its build number as fallback). nil when none is found.
func (p *Parser) protocol(build int) (proto *s2prot.Protocol, fallback int) {
	if pr := p.lookup(build); pr != nil {
		return pr, 0
	}
	for b := build - 1; b > 0 && build-b <= maxFallbackProbe; b-- {
		if pr := p.lookup(b); pr != nil {
			return pr, b
		}
	}
	return nil, 0
}

// decode reads every needed MPQ file with proto. Status is ok unless an
// event stream was only partially decoded. Panics become errors.
func decode(m *mpq.MPQ, proto *s2prot.Protocol, withEvents bool) (r domain.Replay, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			r, err = domain.Replay{}, fmt.Errorf("decoding failed: %v", rec)
		}
	}()

	detailsData, err := mpqFile(m, "replay.details", "replay.details.backup")
	if err != nil {
		return r, err
	}
	initData, err := mpqFile(m, "replay.initData", "replay.initData.backup")
	if err != nil {
		return r, err
	}
	det := rep.Details{Struct: proto.DecodeDetails(detailsData)}
	if det.Struct == nil {
		return r, errors.New("cannot decode replay.details")
	}
	ini := rep.NewInitData(proto.DecodeInitData(initData))

	var meta rep.Metadata
	if data, _ := m.FileByName("replay.gamemetadata.json"); len(data) > 0 {
		// Optional (added around 3.7); ignore if unreadable.
		_ = json.Unmarshal(data, &meta.Struct)
	}

	r.Status = domain.StatusOK
	r.Map = det.Title()
	if r.Map == "" {
		r.Map = meta.Title()
	}
	r.StartedAt = det.Time().UTC()
	r.IsBlizzardMap = det.IsBlizzardMap()

	var tracker []s2prot.Event
	var setups []playerSetup
	if withEvents {
		data, err := m.FileByName("replay.tracker.events")
		if err != nil || len(data) == 0 {
			return r, errors.New("missing replay.tracker.events")
		}
		var terr error
		tracker, terr = proto.DecodeTrackerEvts(data)
		if terr != nil {
			r.Status = domain.StatusBestEffort
		}
		setups = playerSetups(tracker)
	}

	r.Players = mapPlayers(detailsPlayers(&det, &ini), setups)
	applyMetadata(r.Players, &meta)
	r.Mode = gameMode(r.IsBlizzardMap, r.Players)

	if !withEvents {
		return r, nil
	}
	r.Events = trackerEvents(tracker)

	if data, _ := m.FileByName("replay.message.events"); len(data) > 0 {
		msgs, merr := proto.DecodeMessageEvts(data)
		if merr != nil {
			r.Status = domain.StatusBestEffort
		}
		r.Chat = chat(msgs, setups)
	}
	return r, nil
}

func mpqFile(m *mpq.MPQ, names ...string) ([]byte, error) {
	for _, n := range names {
		if data, err := m.FileByName(n); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	return nil, fmt.Errorf("missing %s", names[0])
}

// detailsPlayer is a details.playerList entry joined with its lobby slot.
type detailsPlayer struct {
	Name    string
	Toon    string
	Race    string // English race name from s2prot, "Unknown" if unrecognised
	Slot    int    // lobby slot index, -1 if not found
	Team    int    // 1-based
	Result  int    // 0 unknown, 1 victory, 2 defeat, 3 tie
	Observe int    // 0 = participant
	IsAI    bool
	Color   string
}

// playerSetup is a tracker PlayerSetup event.
type playerSetup struct {
	PlayerID int
	Slot     int
	UserID   int // -1 when absent (AI players have no user)
}

func detailsPlayers(det *rep.Details, ini *rep.InitData) []detailsPlayer {
	slots := ini.LobbyState.Slots
	var out []detailsPlayer
	for _, pl := range det.Players() {
		d := detailsPlayer{
			Name:    html.UnescapeString(pl.Name),
			Toon:    pl.Toon.String(),
			Race:    pl.Race().Name,
			Slot:    -1,
			Team:    int(pl.TeamID()) + 1,
			Result:  int(pl.Int("result")),
			Observe: int(pl.Int("observe")),
			IsAI:    pl.Control() == rep.ControlComputer,
			Color:   fmt.Sprintf("#%02x%02x%02x", pl.Color[1], pl.Color[2], pl.Color[3]),
		}
		for i, s := range slots {
			if s.Int("workingSetSlotId") == pl.WorkingSetSlotID() {
				d.Slot = i
				d.Team = int(s.Int("teamId")) + 1
				if s.Int("observe") != 0 {
					d.Observe = int(s.Int("observe"))
				}
				if s.Int("control") == 3 {
					d.IsAI = true
				}
				break
			}
		}
		out = append(out, d)
	}
	return out
}

// mapPlayers turns details entries into domain players, skipping observers.
// With PlayerSetup events, IDs come from the setup matching the entry's slot
// and entries without one are skipped; without them (header-only parse), the
// SC2 convention ID = playerList index + 1 applies.
func mapPlayers(details []detailsPlayer, setups []playerSetup) []domain.Player {
	bySlot := make(map[int]playerSetup, len(setups))
	for _, s := range setups {
		bySlot[s.Slot] = s
	}
	var out []domain.Player
	for i, d := range details {
		if d.Observe != 0 {
			continue
		}
		id := i + 1
		if len(setups) > 0 {
			s, ok := bySlot[d.Slot]
			if !ok || d.Slot < 0 {
				continue
			}
			id = s.PlayerID
		}
		out = append(out, domain.Player{
			ID:     id,
			Slot:   d.Slot,
			Name:   d.Name,
			Toon:   d.Toon,
			Race:   race(d.Race),
			Team:   d.Team,
			Result: result(d.Result),
			IsAI:   d.IsAI,
			Color:  d.Color,
		})
	}
	return out
}

func race(name string) domain.Race {
	switch r := domain.Race(name); r {
	case domain.RaceTerran, domain.RaceProtoss, domain.RaceZerg, domain.RaceRandom:
		return r
	}
	return ""
}

func result(id int) domain.Result {
	switch id {
	case 1:
		return domain.ResultWin
	case 2:
		return domain.ResultLoss
	case 3:
		return domain.ResultTie
	}
	return domain.ResultUnknown
}

// applyMetadata fills MMR/APM, and result/race when details lacked them.
func applyMetadata(players []domain.Player, meta *rep.Metadata) {
	if meta.Struct == nil {
		return
	}
	for _, mp := range meta.Players() {
		for i := range players {
			pl := &players[i]
			if int64(pl.ID) != mp.PlayerID() {
				continue
			}
			pl.MMR = max(0, int(math.Round(mp.MMR())))
			pl.APM = int(math.Round(mp.APM()))
			if pl.Result == domain.ResultUnknown {
				switch mp.Result() {
				case "Win":
					pl.Result = domain.ResultWin
				case "Loss":
					pl.Result = domain.ResultLoss
				case "Tie":
					pl.Result = domain.ResultTie
				}
			}
			if pl.Race == "" {
				switch mp.AssignedRace() {
				case "Terr":
					pl.Race = domain.RaceTerran
				case "Prot":
					pl.Race = domain.RaceProtoss
				case "Zerg":
					pl.Race = domain.RaceZerg
				}
			}
		}
	}
}

// gameMode classifies the game: arcade (non-Blizzard map), vsAI (any AI),
// NvN for two equal teams of 1..4, FFA for >2 teams of one, else other.
func gameMode(isBlizzardMap bool, players []domain.Player) domain.GameMode {
	if !isBlizzardMap {
		return domain.ModeArcade
	}
	teams := map[int]int{}
	for _, p := range players {
		if p.IsAI {
			return domain.ModeVsAI
		}
		teams[p.Team]++
	}
	switch {
	case len(teams) == 2:
		var sizes []int
		for _, n := range teams {
			sizes = append(sizes, n)
		}
		if sizes[0] == sizes[1] && sizes[0] >= 1 && sizes[0] <= 4 {
			return domain.GameMode(fmt.Sprintf("%dv%d", sizes[0], sizes[0]))
		}
	case len(teams) > 2 && len(teams) == len(players):
		return domain.ModeFFA
	}
	return domain.ModeOther
}

func playerSetups(evts []s2prot.Event) []playerSetup {
	var out []playerSetup
	for _, e := range evts {
		if e.EvtType.Name == "PlayerSetup" {
			// userId is optional: Int would turn a missing one into 0, which
			// is a real user ID (usually the first human).
			uid := -1
			if v, ok := e.Value("userId").(int64); ok {
				uid = int(v)
			}
			out = append(out, playerSetup{
				PlayerID: int(e.Int("playerId")),
				Slot:     int(e.Int("slotId")),
				UserID:   uid,
			})
		}
	}
	return out
}

func tag(e s2prot.Event) int64 {
	return e.Int("unitTagIndex")<<18 | e.Int("unitTagRecycle")
}

func trackerEvents(evts []s2prot.Event) []domain.Event {
	out := make([]domain.Event, 0, len(evts))
	for _, e := range evts {
		loop := domain.Loop(e.Loop())
		switch e.EvtType.Name {
		case "UnitInit":
			out = append(out, domain.UnitInit{Loop: loop, Tag: tag(e), Type: e.Stringv("unitTypeName"),
				Player: int(e.Int("controlPlayerId")), X: int(e.Int("x")), Y: int(e.Int("y"))})
		case "UnitBorn":
			out = append(out, domain.UnitBorn{Loop: loop, Tag: tag(e), Type: e.Stringv("unitTypeName"),
				Player: int(e.Int("controlPlayerId")), X: int(e.Int("x")), Y: int(e.Int("y"))})
		case "UnitDone":
			out = append(out, domain.UnitDone{Loop: loop, Tag: tag(e)})
		case "UnitDied":
			out = append(out, domain.UnitDied{Loop: loop, Tag: tag(e), KillerPlayer: int(e.Int("killerPlayerId")),
				X: int(e.Int("x")), Y: int(e.Int("y"))})
		case "UnitTypeChange":
			out = append(out, domain.UnitTypeChange{Loop: loop, Tag: tag(e), NewType: e.Stringv("unitTypeName")})
		case "Upgrade":
			out = append(out, domain.UpgradeDone{Loop: loop, Player: int(e.Int("playerId")), Name: e.Stringv("upgradeTypeName")})
		case "PlayerStats":
			out = append(out, playerStats(loop, e))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At() < out[j].At() })
	return out
}

func playerStats(loop domain.Loop, e s2prot.Event) domain.PlayerStats {
	s := e.Structv("stats")
	v := func(k string) int { return int(s.Int("scoreValue" + k)) }
	return domain.PlayerStats{
		Loop:         loop,
		Player:       int(e.Int("playerId")),
		FoodUsed:     float64(s.Int("scoreValueFoodUsed")) / 4096,
		FoodMade:     float64(s.Int("scoreValueFoodMade")) / 4096,
		Minerals:     v("MineralsCurrent"),
		Gas:          v("VespeneCurrent"),
		MineralRate:  v("MineralsCollectionRate"),
		GasRate:      v("VespeneCollectionRate"),
		Workers:      v("WorkersActiveCount"),
		ArmyMinerals: v("MineralsUsedActiveForces"),
		ArmyGas:      v("VespeneUsedActiveForces"),
		LostMinerals: v("MineralsLostArmy") + v("MineralsLostEconomy") + v("MineralsLostTechnology"),
		LostGas:      v("VespeneLostArmy") + v("VespeneLostEconomy") + v("VespeneLostTechnology"),
	}
}

func chat(msgs []s2prot.Event, setups []playerSetup) []domain.ChatMessage {
	byUser := make(map[int]int, len(setups))
	for _, s := range setups {
		if s.UserID >= 0 {
			byUser[s.UserID] = s.PlayerID
		}
	}
	var out []domain.ChatMessage
	for _, e := range msgs {
		if e.EvtType.Name != "Chat" {
			continue
		}
		out = append(out, domain.ChatMessage{
			Loop:   domain.Loop(e.Loop()),
			Player: byUser[int(e.UserID())], // 0 when not a player
			Text:   e.Stringv("string"),
		})
	}
	return out
}
