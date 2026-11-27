package usecase

import (
	"context"
	"errors"
	"fmt"
	stdfs "io/fs"
	"log/slog"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/clafoutis/scii-mcp/internal/domain"
)

// AnalysisVersion is bumped whenever the derived rows change shape or
// meaning; indexed games with an older version are re-analysed.
// 2: cosmetic upgrades (sprays, GameHeart) dropped from milestones, warp-ins
// dated, Disruptor supply 3, new research times, 0/0 supply not a block.
const AnalysisVersion = 2

const maxFailures = 50

// IndexFailure is a replay that could not be indexed.
type IndexFailure struct{ Path, Reason string }

// IndexStatus is a snapshot of the indexer's progress or last run.
type IndexStatus struct {
	Running                                    bool
	StartedAt, FinishedAt                      time.Time
	Total, Done, New, Updated, Removed, Failed int
	Failures                                   []IndexFailure // last 50
	Counts                                     struct{ Mine, Reference, All int }
}

// Indexer incrementally indexes replay files into a GameIndex.
type Indexer struct {
	src  ReplaySource
	p    ReplayParser
	idx  GameIndex
	mine []string
	log  *slog.Logger

	mu     sync.Mutex
	status IndexStatus
}

// NewIndexer creates an Indexer; mine are the player names that identify
// the user.
func NewIndexer(src ReplaySource, p ReplayParser, idx GameIndex, mine []string) *Indexer {
	return &Indexer{src: src, p: p, idx: idx, mine: mine, log: slog.Default()}
}

// Status returns the current (or last) run's status. Safe to call while a
// run is in progress.
func (i *Indexer) Status(ctx context.Context) IndexStatus {
	i.mu.Lock()
	st := i.status
	st.Failures = append([]IndexFailure(nil), st.Failures...)
	i.mu.Unlock()
	st.Counts.All = i.count(ctx, GameFilter{})
	st.Counts.Mine = i.count(ctx, GameFilter{IsMine: ptr(true)})
	st.Counts.Reference = i.count(ctx, GameFilter{IsReference: ptr(true)})
	return st
}

func ptr[T any](v T) *T { return &v }

func (i *Indexer) count(ctx context.Context, f GameFilter) int {
	f.Limit = 1
	_, n, err := i.idx.Find(ctx, f)
	if err != nil {
		return 0
	}
	return n
}

// job is a listed file to hash/parse; id and known are filled as the run goes.
type job struct {
	f     ReplayFile
	id    string
	isNew bool
	err   error // hash error
}

type result struct {
	j     job
	g     GameRecord
	ms    []domain.Milestone
	snaps []domain.Snapshot
	sigs  []domain.Signal
	eng   []domain.Engagement
	err   error
}

// Run indexes the configured directories (extraDir == "") or one ad-hoc
// directory. Unchanged files are skipped; only configured-dir runs remove
// rows of vanished files. It fails if a run is already in progress.
func (i *Indexer) Run(ctx context.Context, extraDir string) (IndexStatus, error) {
	i.mu.Lock()
	if i.status.Running {
		i.mu.Unlock()
		return IndexStatus{}, errors.New("index already running")
	}
	i.status = IndexStatus{Running: true, StartedAt: time.Now()}
	i.mu.Unlock()
	finished := false
	finish := func() {
		i.mu.Lock()
		i.status.Running = false
		i.status.FinishedAt = time.Now()
		i.mu.Unlock()
		finished = true
	}
	// Deferred so that a panic in run cannot leave the indexer "running"
	// (every later Run would fail).
	defer func() {
		if !finished {
			finish()
		}
	}()

	err := i.run(ctx, extraDir)
	finish()
	// The run's ctx may be cancelled (shutdown, client gone): still read
	// the game counts for the final snapshot.
	return i.Status(context.WithoutCancel(ctx)), err
}

func (i *Indexer) update(f func(s *IndexStatus)) {
	i.mu.Lock()
	f(&i.status)
	i.mu.Unlock()
}

func (i *Indexer) fail(path, reason string) {
	i.update(func(s *IndexStatus) {
		s.Failed++
		s.Failures = append(s.Failures, IndexFailure{path, reason})
		if len(s.Failures) > maxFailures {
			s.Failures = s.Failures[len(s.Failures)-maxFailures:]
		}
	})
}

func (i *Indexer) run(ctx context.Context, extraDir string) error {
	if err := i.idx.RecomputeMine(ctx, i.mine); err != nil {
		return fmt.Errorf("recompute mine: %w", err)
	}
	var files []ReplayFile
	var err error
	if extraDir == "" {
		files, err = i.src.List()
	} else {
		files, err = i.src.ListDir(extraDir, false)
	}
	if err != nil {
		return fmt.Errorf("list replays: %w", err)
	}
	known, err := i.idx.Known(ctx)
	if err != nil {
		return fmt.Errorf("read index: %w", err)
	}

	// Split unchanged files (id taken from the index) from files to hash.
	type entry struct {
		f         ReplayFile
		id        string
		unchanged bool
	}
	var entries []entry
	var toHash []*job
	jobs := map[string]*job{}
	for _, f := range files {
		k, ok := known[f.Path]
		if ok && k.Size == f.Size && k.ModTime.Equal(f.ModTime) && k.AnalysisVersion == AnalysisVersion {
			entries = append(entries, entry{f: f, id: k.ID, unchanged: true})
			continue
		}
		j := &job{f: f, isNew: !ok}
		jobs[f.Path] = j
		toHash = append(toHash, j)
		entries = append(entries, entry{f: f})
	}
	i.pool(ctx, len(toHash), func(n int) {
		j := toHash[n]
		j.id, j.err = i.src.Hash(j.f.Path)
	})
	if err := ctx.Err(); err != nil {
		return err
	}

	// Dedupe by content id: prefer reference, then smallest path.
	best := map[string]entry{}
	for _, e := range entries {
		if j, ok := jobs[e.f.Path]; ok {
			if j.err != nil {
				continue
			}
			e.id = j.id
		}
		b, ok := best[e.id]
		if !ok || e.f.IsReference && !b.f.IsReference ||
			e.f.IsReference == b.f.IsReference && e.f.Path < b.f.Path {
			best[e.id] = e
		}
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f.Path] = true
	}
	winners := map[string]bool{}
	for _, e := range best {
		winners[e.f.Path] = true
	}

	// Drop rows of vanished or duplicate-losing paths (configured runs).
	if extraDir == "" {
		var gone []string
		for p := range known {
			if j := jobs[p]; j != nil && j.err != nil {
				continue // hash error: keep the stale row
			}
			if winners[p] {
				continue
			}
			if listed[p] {
				gone = append(gone, p) // duplicate content that lost the dedupe
				continue
			}
			// Not listed: maybe indexed by an earlier extraDir run. Remove only
			// if the file is confirmed gone.
			if _, err := i.src.Hash(p); errors.Is(err, stdfs.ErrNotExist) {
				gone = append(gone, p)
			}
		}
		sort.Strings(gone)
		if len(gone) > 0 {
			if err := i.idx.Remove(ctx, gone); err != nil {
				return fmt.Errorf("remove vanished: %w", err)
			}
			i.update(func(s *IndexStatus) { s.Removed = len(gone) })
		}
	}

	// Files to parse: winners that changed. In an extra run, skip content
	// already indexed under another path.
	knownIDs := map[string]string{}
	for p, k := range known {
		knownIDs[k.ID] = p
	}
	var todo []*job
	skipped := 0
	for _, e := range entries {
		j := jobs[e.f.Path]
		switch {
		case j != nil && j.err != nil:
			i.fail(j.f.Path, j.err.Error())
			skipped++
		case !winners[e.f.Path]:
			// duplicate content; counted below via total
		case j == nil:
			skipped++
		case extraDir != "" && knownIDs[j.id] != "" && knownIDs[j.id] != j.f.Path:
			skipped++
		default:
			todo = append(todo, j)
		}
	}
	i.update(func(s *IndexStatus) {
		s.Total = skipped + len(todo)
		s.Done = skipped
	})

	// Parse + analyse in a pool; a single goroutine (this one) writes.
	results := make(chan result)
	go func() {
		defer close(results)
		i.pool(ctx, len(todo), func(n int) {
			r := i.analyse(todo[n])
			select {
			case results <- r:
			case <-ctx.Done():
			}
		})
	}()
	for r := range results {
		if ctx.Err() != nil {
			continue // drain
		}
		if r.err != nil {
			i.log.Warn("replay failed to index", "path", r.j.f.Path, "err", r.err)
			i.fail(r.j.f.Path, r.err.Error())
		}
		if err := i.idx.Upsert(ctx, r.g, r.ms, r.snaps, r.sigs, r.eng); err != nil {
			if r.err == nil {
				i.fail(r.j.f.Path, err.Error())
			}
			i.update(func(s *IndexStatus) { s.Done++ })
			continue
		}
		i.update(func(s *IndexStatus) {
			s.Done++
			if r.j.isNew {
				s.New++
			} else {
				s.Updated++
			}
		})
	}
	return ctx.Err()
}

// pool runs fn(0..n-1) on runtime.NumCPU() workers, stopping early when ctx
// is cancelled.
func (i *Indexer) pool(ctx context.Context, n int, fn func(int)) {
	workers := runtime.NumCPU()
	if workers > n {
		workers = n
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				if ctx.Err() != nil {
					continue
				}
				fn(k)
			}
		}()
	}
	for k := 0; k < n; k++ {
		next <- k
	}
	close(next)
	wg.Wait()
}

// analyse parses one file and computes its derived rows. A parse failure
// yields a failed GameRecord (and err set) so it is not retried until the
// file changes.
func (i *Indexer) analyse(j *job) (res result) {
	res.j = *j
	base := GameRecord{
		ID: j.id, Path: j.f.Path, Size: j.f.Size, ModTime: j.f.ModTime,
		IsReference: j.f.IsReference, AnalysisVersion: AnalysisVersion,
	}
	fail := func(err error) result {
		base.Replay = domain.Replay{Status: domain.StatusFailed}
		base.Error = err.Error()
		return result{j: *j, g: base, err: err}
	}
	defer func() {
		if p := recover(); p != nil {
			res = fail(fmt.Errorf("analysis panic: %v", p))
		}
	}()
	r, err := i.p.Parse(j.f.Path)
	if err != nil {
		return fail(err)
	}
	events := r.Events
	r.Events = nil
	base.Replay = r
	res.g = base
	if !r.IsBlizzardMap {
		return res
	}
	r.Events = events
	t := domain.NewUnitTracker(events)
	res.eng = domain.Engagements(r, t)
	res.ms = domain.Milestones(r, t)
	res.snaps = domain.Snapshots(r, t)
	for _, p := range r.Players {
		res.sigs = append(res.sigs, domain.Signals(r, t, p.ID, domain.DefaultSignalConfig())...)
	}
	return res
}
