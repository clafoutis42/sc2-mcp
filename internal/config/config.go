// Package config resolves the server configuration from flags and environment.
package config

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DefaultReplayDir is the macOS location of multiplayer replays; the "~" and
// globs are expanded by the replay source.
const DefaultReplayDir = "~/Library/Application Support/Blizzard/StarCraft II/Accounts/*/*/Replays/Multiplayer"

// Config is the resolved server configuration.
type Config struct {
	ReplayDirs, ReferenceDirs, PlayerNames []string
	DBPath                                 string
}

// Load resolves the configuration from args (flags) and getenv (environment);
// a flag wins over its environment variable.
func Load(args []string, getenv func(string) string) (Config, error) {
	fs := flag.NewFlagSet("sc2mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	replay := fs.String("replay-dirs", getenv("SC2MCP_REPLAY_DIRS"), "replay folders, separated by the OS path-list separator")
	ref := fs.String("reference-dirs", getenv("SC2MCP_REFERENCE_DIRS"), "reference (pro) replay folders, separated by the OS path-list separator")
	names := fs.String("player-names", getenv("SC2MCP_PLAYER_NAMES"), "your player names, comma-separated")
	db := fs.String("db", getenv("SC2MCP_DB"), "index database path")
	if err := fs.Parse(args); err != nil {
		return Config{}, fmt.Errorf("parse flags: %w", err)
	}

	c := Config{
		ReplayDirs:    filepath.SplitList(*replay),
		ReferenceDirs: filepath.SplitList(*ref),
		PlayerNames:   splitNames(*names),
		DBPath:        *db,
	}
	if len(c.ReplayDirs) == 0 {
		c.ReplayDirs = []string{DefaultReplayDir}
	}
	if c.DBPath == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return Config{}, fmt.Errorf("locate config dir (set SC2MCP_DB): %w", err)
		}
		c.DBPath = filepath.Join(dir, "sc2mcp", "index.db")
	}
	return c, nil
}

func splitNames(s string) []string {
	var out []string
	for _, n := range strings.Split(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}
