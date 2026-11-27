package config

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoad_EnvAndFlags(t *testing.T) {
	e := env(map[string]string{
		"SC2MCP_REPLAY_DIRS":    "/a:/b",
		"SC2MCP_REFERENCE_DIRS": "/r1:/r2",
		"SC2MCP_PLAYER_NAMES":   "A, b ,C,, ",
		"SC2MCP_DB":             "/env.db",
	})
	c, err := Load(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		ReplayDirs: []string{"/a", "/b"}, ReferenceDirs: []string{"/r1", "/r2"},
		PlayerNames: []string{"A", "b", "C"}, DBPath: "/env.db",
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("env: got %+v want %+v", c, want)
	}

	c, err = Load([]string{"-replay-dirs", "/x", "-reference-dirs", "/y:/z", "-player-names", "Z", "-db", "/flag.db"}, e)
	if err != nil {
		t.Fatal(err)
	}
	want = Config{ReplayDirs: []string{"/x"}, ReferenceDirs: []string{"/y", "/z"}, PlayerNames: []string{"Z"}, DBPath: "/flag.db"}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("flags: got %+v want %+v", c, want)
	}

	if _, err := Load([]string{"-bogus"}, e); err == nil {
		t.Fatal("unknown flag must return an error")
	}
}

func TestLoad_Defaults(t *testing.T) {
	c, err := Load(nil, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cfgDir, "sc2mcp", "index.db"); c.DBPath != want {
		t.Errorf("DBPath = %q, want %q", c.DBPath, want)
	}
	if len(c.ReplayDirs) != 1 || c.ReplayDirs[0] != DefaultReplayDir {
		t.Errorf("ReplayDirs = %v, want [%s]", c.ReplayDirs, DefaultReplayDir)
	}
	if len(c.ReferenceDirs) != 0 || len(c.PlayerNames) != 0 {
		t.Errorf("unexpected non-empty defaults: %+v", c)
	}
}

func TestLoad_HelpReturnsErrHelp(t *testing.T) {
	for _, a := range []string{"-h", "-help", "--help"} {
		if _, err := Load([]string{a}, env(nil)); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("Load(%s) err = %v, want flag.ErrHelp", a, err)
		}
	}
	var b bytes.Buffer
	Usage(&b)
	for _, f := range []string{"-replay-dirs", "-reference-dirs", "-player-names", "-db", "SC2MCP_PLAYER_NAMES"} {
		if !bytes.Contains(b.Bytes(), []byte(f)) {
			t.Errorf("usage lacks %s:\n%s", f, b.String())
		}
	}
}
