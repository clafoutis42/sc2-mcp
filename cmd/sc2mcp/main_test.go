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
