package main

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/clafoutis/scii-mcp/internal/config"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// Disconnecting the client must stop the background index run and return
// cleanly, with no use of the closed database.
func TestServe_ClientDisconnectStopsIndexerCleanly(t *testing.T) {
	logs := &syncBuf{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	cfg := config.Config{ReplayDirs: []string{"../../testdata/replays"}, DBPath: filepath.Join(t.TempDir(), "i.db")}

	ct, st := sdk.NewInMemoryTransports()
	errc := make(chan error, 1)
	go func() { errc <- serve(context.Background(), cfg, st, log) }()

	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "0"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs.Close()

	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return after client disconnect")
	}
	if out := logs.String(); strings.Contains(out, "closed") || strings.Contains(out, "level=ERROR") {
		t.Fatalf("unexpected error logs:\n%s", out)
	}
}

// -h / -help print usage to stderr and exit 0, without serving.
func TestRealMain_HelpExitsZero(t *testing.T) {
	for _, a := range []string{"-h", "-help"} {
		var stderr bytes.Buffer
		if code := realMain([]string{a}, &stderr); code != 0 {
			t.Errorf("%s: exit %d, want 0", a, code)
		}
		if !strings.Contains(stderr.String(), "-player-names") {
			t.Errorf("%s: usage not printed to stderr:\n%s", a, stderr.String())
		}
	}
	var stderr bytes.Buffer
	if code := realMain([]string{"-nope"}, &stderr); code != 2 {
		t.Errorf("bad flag: exit %d, want 2", code)
	}
}
