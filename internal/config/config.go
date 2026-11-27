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

type flagValues struct{ replay, ref, names, db *string }

func newFlagSet(getenv func(string) string) (*flag.FlagSet, flagValues) {
	fs := flag.NewFlagSet("sc2mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs, flagValues{
		replay: fs.String("replay-dirs", getenv("SC2MCP_REPLAY_DIRS"), "replay folders, separated by the OS path-list separator (env SC2MCP_REPLAY_DIRS)"),
		ref:    fs.String("reference-dirs", getenv("SC2MCP_REFERENCE_DIRS"), "reference (pro) replay folders, separated by the OS path-list separator (env SC2MCP_REFERENCE_DIRS)"),
		names:  fs.String("player-names", getenv("SC2MCP_PLAYER_NAMES"), "your player names, comma-separated (env SC2MCP_PLAYER_NAMES)"),
		db:     fs.String("db", getenv("SC2MCP_DB"), "index database path (env SC2MCP_DB)"),
	}
}

// Usage writes the command-line usage to w.
func Usage(w io.Writer) {
	fs, _ := newFlagSet(func(string) string { return "" })
	fmt.Fprintln(w, "Usage: sc2mcp [flags]  (MCP server over stdio; flags override environment)")
	fs.SetOutput(w)
	fs.PrintDefaults()
}

// Load resolves the configuration from args (flags) and getenv (environment);
// a flag wins over its environment variable. For -h/-help it returns an
// error wrapping flag.ErrHelp (print Usage and exit 0).
func Load(args []string, getenv func(string) string) (Config, error) {
	fs, v := newFlagSet(getenv)
	replay, ref, names, db := v.replay, v.ref, v.names, v.db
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
