package fs_test

import (
	"bytes"
	"errors"
	"io"
	stdfs "io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/clafoutis/scii-mcp/internal/adapter/fs"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

var _ usecase.ReplaySource = (*fs.Source)(nil)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func quiet() fs.Option { return fs.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))) }

func paths(files []usecase.ReplayFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

func TestList_RecursiveAndExtension(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.SC2Replay"), "a")
	write(t, filepath.Join(dir, "sub", "deep", "b.sc2replay"), "b")
	write(t, filepath.Join(dir, ".DS_Store"), "x")
	files, err := fs.NewSource([]string{dir}, nil, quiet()).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("got %v", paths(files))
	}
	for _, f := range files {
		if !filepath.IsAbs(f.Path) || f.Size != 1 || f.ModTime.IsZero() || f.IsReference {
			t.Errorf("bad file %+v", f)
		}
	}
}

func TestList_ReferenceFlag(t *testing.T) {
	mine, ref := t.TempDir(), t.TempDir()
	write(t, filepath.Join(mine, "m.SC2Replay"), "m")
	write(t, filepath.Join(ref, "r.SC2Replay"), "r")
	files, err := fs.NewSource([]string{mine}, []string{ref}, quiet()).List()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range files {
		got[filepath.Base(f.Path)] = f.IsReference
	}
	if len(got) != 2 || got["m.SC2Replay"] || !got["r.SC2Replay"] {
		t.Fatalf("got %v", got)
	}
}

func TestList_OverlapDedupedAsReference(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "x.SC2Replay"), "x")
	files, err := fs.NewSource([]string{dir}, []string{dir}, quiet()).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || !files[0].IsReference {
		t.Fatalf("got %+v", files)
	}
}

func TestList_GlobDirs(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "Accounts", "1", "2-S2-1", "Replays", "Multiplayer", "g.SC2Replay"), "g")
	write(t, filepath.Join(root, "Accounts", "3", "4-S2-1", "Replays", "Multiplayer", "h.SC2Replay"), "h")
	write(t, filepath.Join(root, "Accounts", "3", "4-S2-1", "Replays", "Other", "no.SC2Replay"), "n")
	files, err := fs.NewSource([]string{filepath.Join(root, "Accounts/*/*/Replays/Multiplayer")}, nil, quiet()).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("got %v", paths(files))
	}
}

func TestList_TildeExpansion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, "Replays", "t.SC2Replay"), "t")
	files, err := fs.NewSource([]string{"~/Replays"}, nil, quiet()).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("got %v", paths(files))
	}
}

func TestList_MissingDirSkipped(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.SC2Replay"), "a")
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	files, err := fs.NewSource([]string{filepath.Join(dir, "nope"), dir}, nil, fs.WithLogger(log)).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("got %v", paths(files))
	}
	if !strings.Contains(buf.String(), "nope") {
		t.Errorf("expected warning, got %q", buf.String())
	}
}

func TestHash_StableAcrossCopies(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.SC2Replay"), "same content")
	write(t, filepath.Join(dir, "copy", "b.SC2Replay"), "same content")
	write(t, filepath.Join(dir, "c.SC2Replay"), "different")
	s := fs.NewSource([]string{dir}, nil, quiet())
	a, _ := s.Hash(filepath.Join(dir, "a.SC2Replay"))
	b, _ := s.Hash(filepath.Join(dir, "copy", "b.SC2Replay"))
	c, _ := s.Hash(filepath.Join(dir, "c.SC2Replay"))
	if a != b || a == c || len(a) != 16 {
		t.Fatalf("a=%q b=%q c=%q", a, b, c)
	}
	if a != "a636bd7cd42060a4" { // sha256("same content")[:16]
		t.Fatalf("unexpected hash %q", a)
	}
}

func TestHash_MissingFileWrapsNotExist(t *testing.T) {
	_, err := fs.NewSource(nil, nil, quiet()).Hash(filepath.Join(t.TempDir(), "gone.SC2Replay"))
	if !errors.Is(err, stdfs.ErrNotExist) {
		t.Fatalf("got %v", err)
	}
}

func TestListDir_OneDirWithFlag(t *testing.T) {
	configured, other := t.TempDir(), t.TempDir()
	write(t, filepath.Join(configured, "c.SC2Replay"), "c")
	write(t, filepath.Join(other, "sub", "o.SC2Replay"), "o")
	files, err := fs.NewSource([]string{configured}, nil, quiet()).ListDir(other, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(files[0].Path) != "o.SC2Replay" || !files[0].IsReference {
		t.Fatalf("got %+v", files)
	}
}

// A symlinked replay or reference dir is followed, and reference flags are
// compared on resolved paths whichever spelling each root uses.
func TestList_SymlinkedDirs(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	write(t, filepath.Join(real, "mine.SC2Replay"), "a")
	write(t, filepath.Join(real, "pros", "pro.SC2Replay"), "b")
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	for _, tc := range []struct{ name, replay, ref string }{
		{"replay via link, ref real", link, filepath.Join(real, "pros")},
		{"replay real, ref via link", real, filepath.Join(link, "pros")},
		{"both via link", link, filepath.Join(link, "pros")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, err := fs.NewSource([]string{tc.replay}, []string{tc.ref}, quiet()).List()
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 2 {
				t.Fatalf("got %v, want 2 files", paths(files))
			}
			for _, f := range files {
				if want := filepath.Base(f.Path) == "pro.SC2Replay"; f.IsReference != want {
					t.Errorf("%s: IsReference = %v, want %v", f.Path, f.IsReference, want)
				}
			}
		})
	}
	files, err := fs.NewSource(nil, nil, quiet()).ListDir(link, true)
	if err != nil || len(files) != 2 {
		t.Fatalf("ListDir(link) = %v, %v", paths(files), err)
	}
}
