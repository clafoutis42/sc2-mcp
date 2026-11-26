package usecase_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/clafoutis/scii-mcp/internal/adapter/fs"
	"github.com/clafoutis/scii-mcp/internal/adapter/s2prot"
	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

func TestIndexer_RealReplays(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "replays")
	replays, _ := filepath.Glob(filepath.Join(dir, "*.SC2Replay"))
	if len(replays) == 0 {
		t.Skip("no real replays in testdata/replays")
	}
	idx, err := sqlite.Open(filepath.Join(t.TempDir(), "idx.db"))
	if err != nil {
		t.Fatal(err)
	}
	src := fs.NewSource([]string{dir}, nil, fs.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ix := usecase.NewIndexer(src, s2prot.NewParser(), idx, nil)

	start := time.Now()
	st, err := ix.Run(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("indexed %d files in %v: %+v", st.Done, time.Since(start), st)
	if st.Failed != 0 || st.Total != len(replays) || st.New != len(replays) || st.Counts.All != len(replays) {
		t.Fatalf("unexpected status %+v", st)
	}

	st, err = ix.Run(context.Background(), "")
	if err != nil || st.New != 0 || st.Updated != 0 || st.Failed != 0 {
		t.Fatalf("second run %+v %v", st, err)
	}
}
