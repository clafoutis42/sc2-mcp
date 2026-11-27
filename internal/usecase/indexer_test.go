package usecase

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

type idxSource struct {
	mu       sync.Mutex
	files    []ReplayFile
	dirFiles []ReplayFile
	ids      map[string]string // path -> id (default: "id-"+path)
	hashes   int
	missing  map[string]bool // paths whose Hash reports not-exist
}

func (s *idxSource) List() ([]ReplayFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ReplayFile(nil), s.files...), nil
}
func (s *idxSource) ListDir(string, bool) ([]ReplayFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ReplayFile(nil), s.dirFiles...), nil
}
func (s *idxSource) Hash(p string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hashes++
	if s.missing[p] {
		return "", fmt.Errorf("hash %s: %w", p, os.ErrNotExist)
	}
	if id, ok := s.ids[p]; ok {
		return id, nil
	}
	return "id-" + p, nil
}

type idxParser struct {
	mu      sync.Mutex
	parsed  []string
	failOn  map[string]bool
	status  domain.ParseStatus
	block   chan struct{} // if set, Parse waits on it
	started chan struct{}
}

func (p *idxParser) Parse(path string) (domain.Replay, error) {
	p.mu.Lock()
	p.parsed = append(p.parsed, path)
	p.mu.Unlock()
	if p.started != nil {
		select {
		case p.started <- struct{}{}:
		default:
		}
	}
	if p.block != nil {
		<-p.block
	}
	if p.failOn[path] {
		return domain.Replay{}, errors.New("corrupt " + path)
	}
	st := p.status
	if st == "" {
		st = domain.StatusOK
	}
	return domain.Replay{
		Map: path, IsBlizzardMap: true, Status: st, Duration: 100,
		Players: []domain.Player{{ID: 1, Name: "Me"}, {ID: 2, Name: "Foe"}},
		Events:  []domain.Event{},
	}, nil
}
func (p *idxParser) count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.parsed) }

type upsertCall struct {
	g    GameRecord
	nMs  int
	nSig int
}

type memIndex struct {
	mu          sync.Mutex
	rows        map[string]GameRecord // by path
	calls       []string
	mine        []string
	upserts     []upsertCall
	removed     []string
	recomputeAt int // number of upserts seen when RecomputeMine ran
}

func newMemIndex() *memIndex { return &memIndex{rows: map[string]GameRecord{}} }

func (m *memIndex) Upsert(_ context.Context, g GameRecord, ms []domain.Milestone, _ []domain.Snapshot, sigs []domain.Signal, _ []domain.Engagement) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for p, r := range m.rows {
		if r.ID == g.ID && p != g.Path {
			delete(m.rows, p)
		}
	}
	m.rows[g.Path] = g
	m.upserts = append(m.upserts, upsertCall{g, len(ms), len(sigs)})
	return nil
}
func (m *memIndex) Get(context.Context, string) (GameRecord, error) { return GameRecord{}, ErrNotFound }
func (m *memIndex) Known(context.Context) (map[string]FileState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]FileState{}
	for p, r := range m.rows {
		out[p] = FileState{ID: r.ID, Size: r.Size, ModTime: r.ModTime, AnalysisVersion: r.AnalysisVersion}
	}
	return out, nil
}
func (m *memIndex) Remove(_ context.Context, paths []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range paths {
		delete(m.rows, p)
		m.removed = append(m.removed, p)
	}
	return nil
}
func (m *memIndex) RecomputeMine(_ context.Context, mine []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mine = mine
	m.recomputeAt = len(m.upserts)
	return nil
}
func (m *memIndex) Find(_ context.Context, f GameFilter) ([]GameRecord, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.rows {
		if f.IsReference != nil && r.IsReference != *f.IsReference {
			continue
		}
		if f.IsMine != nil && r.IsMine != *f.IsMine {
			continue
		}
		n++
	}
	return nil, n, nil
}
func (m *memIndex) MetricValues(context.Context, MetricQuery) ([]MetricValue, error) { return nil, nil }
func (m *memIndex) Schema() SchemaDoc                                                { return SchemaDoc{} }
func (m *memIndex) Query(context.Context, string) (QueryResult, error)               { return QueryResult{}, nil }

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func rf(path string) ReplayFile { return ReplayFile{Path: path, Size: 10, ModTime: t0} }

func newTestIndexer(src *idxSource, p *idxParser, idx *memIndex) *Indexer {
	ix := NewIndexer(src, p, idx, []string{"Me"})
	ix.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	return ix
}

func TestIndexer_SkipsUnchanged(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a"), rf("b")}}
	p, idx := &idxParser{}, newMemIndex()
	ix := newTestIndexer(src, p, idx)
	st, err := ix.Run(context.Background(), "")
	if err != nil || st.New != 2 || st.Done != 2 || st.Total != 2 {
		t.Fatalf("first run: %+v %v", st, err)
	}
	st, err = ix.Run(context.Background(), "")
	if err != nil || p.count() != 2 || st.New != 0 || st.Updated != 0 {
		t.Fatalf("second run parsed %d: %+v %v", p.count(), st, err)
	}
	if st.Counts.All != 2 {
		t.Errorf("counts %+v", st.Counts)
	}
	// changed mtime -> updated
	src.files[0].ModTime = t0.Add(time.Hour)
	st, _ = ix.Run(context.Background(), "")
	if st.Updated != 1 || st.New != 0 || p.count() != 3 {
		t.Fatalf("third run: %+v parsed=%d", st, p.count())
	}
}

func TestIndexer_ReanalysesOnVersionBump(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a")}}
	p, idx := &idxParser{}, newMemIndex()
	ix := newTestIndexer(src, p, idx)
	if _, err := ix.Run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	r := idx.rows["a"]
	r.AnalysisVersion = AnalysisVersion - 1
	idx.rows["a"] = r
	st, _ := ix.Run(context.Background(), "")
	if p.count() != 2 || st.Updated != 1 || idx.rows["a"].AnalysisVersion != AnalysisVersion {
		t.Fatalf("%+v parsed=%d v=%d", st, p.count(), idx.rows["a"].AnalysisVersion)
	}
}

func TestIndexer_CorruptFileDoesNotAbort(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a"), rf("bad"), rf("c")}}
	p, idx := &idxParser{failOn: map[string]bool{"bad": true}}, newMemIndex()
	ix := newTestIndexer(src, p, idx)
	st, err := ix.Run(context.Background(), "")
	if err != nil || st.Done != 3 || st.Failed != 1 || len(st.Failures) != 1 || st.Failures[0].Path != "bad" {
		t.Fatalf("%+v %v", st, err)
	}
	bad := idx.rows["bad"]
	if bad.Replay.Status != domain.StatusFailed || !strings.Contains(bad.Error, "corrupt") || bad.AnalysisVersion != AnalysisVersion {
		t.Errorf("bad row %+v", bad)
	}
	if len(idx.rows) != 3 {
		t.Errorf("rows %d", len(idx.rows))
	}
	// failed file is not retried while unchanged
	if _, err := ix.Run(context.Background(), ""); err != nil || p.count() != 3 {
		t.Errorf("retried: parsed=%d err=%v", p.count(), err)
	}
}

func TestIndexer_RemovesMissingFiles(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a"), rf("b")}}
	p, idx := &idxParser{}, newMemIndex()
	ix := newTestIndexer(src, p, idx)
	ix.Run(context.Background(), "")
	src.files = src.files[:1]
	src.missing = map[string]bool{"b": true}
	st, _ := ix.Run(context.Background(), "")
	if st.Removed != 1 || len(idx.rows) != 1 || idx.removed[0] != "b" {
		t.Fatalf("%+v rows=%d removed=%v", st, len(idx.rows), idx.removed)
	}
	// extraDir run never removes
	src.dirFiles = []ReplayFile{rf("x")}
	st, _ = ix.Run(context.Background(), "/some/dir")
	if st.Removed != 0 || st.New != 1 || len(idx.rows) != 2 {
		t.Fatalf("extra: %+v rows=%d", st, len(idx.rows))
	}
}

func TestIndexer_RejectsConcurrentRun(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a")}}
	p := &idxParser{block: make(chan struct{}), started: make(chan struct{}, 1)}
	idx := newMemIndex()
	ix := newTestIndexer(src, p, idx)
	done := make(chan error, 1)
	go func() { _, err := ix.Run(context.Background(), ""); done <- err }()
	<-p.started
	if st := ix.Status(context.Background()); !st.Running {
		t.Errorf("status not running: %+v", st)
	}
	if _, err := ix.Run(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("want already running, got %v", err)
	}
	close(p.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if st := ix.Status(context.Background()); st.Running || st.Done != 1 {
		t.Errorf("after: %+v", st)
	}
}

func TestIndexer_RecomputeMineBeforeUpserts(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a"), rf("b")}}
	idx := newMemIndex()
	ix := newTestIndexer(src, &idxParser{}, idx)
	ix.Run(context.Background(), "")
	if idx.recomputeAt != 0 || len(idx.mine) != 1 || idx.mine[0] != "Me" {
		t.Fatalf("recompute after %d upserts, mine=%v", idx.recomputeAt, idx.mine)
	}
}

func TestIndexer_DedupesByContentID(t *testing.T) {
	a := rf("/z/a")
	b := rf("/a/b")
	c := ReplayFile{Path: "/r/c", Size: 10, ModTime: t0, IsReference: true}
	src := &idxSource{files: []ReplayFile{a, b, c}, ids: map[string]string{"/z/a": "same", "/a/b": "same", "/r/c": "same"}}
	idx := newMemIndex()
	ix := newTestIndexer(src, &idxParser{}, idx)
	for i := 0; i < 2; i++ {
		ix.Run(context.Background(), "")
		if len(idx.rows) != 1 || idx.rows["/r/c"].Path == "" || !idx.rows["/r/c"].IsReference {
			t.Fatalf("run %d rows=%v", i, idx.rows)
		}
	}
	// no reference: lexically smallest path wins
	src.files = []ReplayFile{a, b}
	idx2 := newMemIndex()
	ix = newTestIndexer(src, &idxParser{}, idx2)
	ix.Run(context.Background(), "")
	if _, ok := idx2.rows["/a/b"]; len(idx2.rows) != 1 || !ok {
		t.Fatalf("rows=%v", idx2.rows)
	}
}

func TestIndexer_BestEffortAndArcade(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a")}}
	idx := newMemIndex()
	ix := newTestIndexer(src, &idxParser{status: domain.StatusBestEffort}, idx)
	st, _ := ix.Run(context.Background(), "")
	g := idx.rows["a"]
	if st.Failed != 0 || g.Replay.Status != domain.StatusBestEffort || g.Replay.Events != nil || g.Error != "" {
		t.Fatalf("%+v %+v", st, g)
	}
}

func TestIndexer_CancelledContext(t *testing.T) {
	var files []ReplayFile
	for i := 0; i < 20; i++ {
		files = append(files, rf(fmt.Sprintf("f%02d", i)))
	}
	src := &idxSource{files: files}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ix := newTestIndexer(src, &idxParser{}, newMemIndex())
	if _, err := ix.Run(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if ix.Status(context.Background()).Running {
		t.Error("still running")
	}
}

func TestIndexer_ConfiguredRunKeepsExtraDirRows(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a")}, dirFiles: []ReplayFile{rf("x"), rf("y")}}
	idx := newMemIndex()
	ix := newTestIndexer(src, &idxParser{}, idx)
	ctx := context.Background()
	ix.Run(ctx, "")
	ix.Run(ctx, "/extra")
	st, _ := ix.Run(ctx, "")
	if st.Removed != 0 || len(idx.rows) != 3 {
		t.Fatalf("extra rows lost: %+v rows=%d", st, len(idx.rows))
	}
	// an extra file deleted from disk is removed, the other kept
	src.missing = map[string]bool{"x": true}
	st, _ = ix.Run(ctx, "")
	if _, ok := idx.rows["x"]; st.Removed != 1 || ok || len(idx.rows) != 2 {
		t.Fatalf("%+v rows=%v", st, idx.rows)
	}
	// a configured file deleted is removed too
	src.files = nil
	src.missing["a"] = true
	st, _ = ix.Run(ctx, "")
	if _, ok := idx.rows["a"]; ok {
		t.Fatalf("a not removed: %+v", st)
	}
}

type panicSource struct{ *idxSource }

func (panicSource) List() ([]ReplayFile, error) { panic("boom") }

// A panic during a run must not leave the indexer stuck "running".
func TestIndexer_PanicResetsRunning(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a")}}
	p, idx := &idxParser{}, newMemIndex()
	ix := NewIndexer(panicSource{src}, p, idx, []string{"Me"})
	ix.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	func() {
		defer func() { _ = recover() }()
		_, _ = ix.Run(context.Background(), "")
	}()
	st := ix.Status(context.Background())
	if st.Running || st.FinishedAt.IsZero() {
		t.Fatalf("after panic: %+v", st)
	}
	ix.src = src
	if _, err := ix.Run(context.Background(), ""); err != nil {
		t.Fatalf("second run: %v", err)
	}
}

// ctxIndex fails Find once its context is done, like a real database.
type ctxIndex struct{ *memIndex }

func (c ctxIndex) Find(ctx context.Context, f GameFilter) ([]GameRecord, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	return c.memIndex.Find(ctx, f)
}

// The status a cancelled run returns still carries the game counts.
func TestIndexer_CancelledRunStatusHasCounts(t *testing.T) {
	src := &idxSource{files: []ReplayFile{rf("a"), rf("b")}}
	p, idx := &idxParser{}, newMemIndex()
	ix := NewIndexer(src, p, ctxIndex{idx}, []string{"Me"})
	ix.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := ix.Run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st, _ := ix.Run(ctx, "")
	if st.Counts.All != 2 {
		t.Fatalf("cancelled run counts = %+v, want All 2", st.Counts)
	}
}
