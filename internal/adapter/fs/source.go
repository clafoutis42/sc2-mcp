// Package fs is the filesystem adapter that lists and hashes SC2 replay files.
package fs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	stdfs "io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/clafoutis/scii-mcp/internal/usecase"
)

var _ usecase.ReplaySource = (*Source)(nil)

// Source lists replay files under configured directories.
type Source struct {
	replayDirs, referenceDirs []string
	log                       *slog.Logger
}

// Option customises a Source.
type Option func(*Source)

// WithLogger sets the logger used for warnings (default: slog.Default, stderr).
func WithLogger(l *slog.Logger) Option { return func(s *Source) { s.log = l } }

// NewSource creates a Source. Dirs may contain "~" and glob patterns.
func NewSource(replayDirs, referenceDirs []string, opts ...Option) *Source {
	s := &Source{replayDirs: replayDirs, referenceDirs: referenceDirs, log: slog.Default()}
	for _, o := range opts {
		o(s)
	}
	return s
}

// List walks all dirs recursively and returns each *.SC2Replay once.
// Files under a reference dir are flagged IsReference. Missing dirs are
// skipped with a warning.
func (s *Source) List() ([]usecase.ReplayFile, error) {
	refRoots := s.expand(s.referenceDirs)
	roots := append(append([]string{}, refRoots...), s.expand(s.replayDirs)...)
	return s.walk(roots, func(p string) bool { return underAny(p, refRoots) })
}

// ListDir walks one directory (may contain "~" and globs) and returns its
// replays, all flagged with isReference.
func (s *Source) ListDir(dir string, isReference bool) ([]usecase.ReplayFile, error) {
	return s.walk(s.expand([]string{dir}), func(string) bool { return isReference })
}

func (s *Source) walk(roots []string, isRef func(string) bool) ([]usecase.ReplayFile, error) {
	seen := map[string]bool{}
	var out []usecase.ReplayFile
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d stdfs.DirEntry, err error) error {
			if err != nil {
				s.log.Warn("replay path unreadable", "path", p, "err", err)
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || !strings.EqualFold(filepath.Ext(p), ".SC2Replay") || seen[p] {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				s.log.Warn("replay file unreadable", "path", p, "err", err)
				return nil
			}
			seen[p] = true
			out = append(out, usecase.ReplayFile{
				Path: p, Size: info.Size(), ModTime: info.ModTime(),
				IsReference: isRef(p),
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Hash returns the first 16 hex chars of the SHA-256 of the file content.
func (s *Source) Hash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// expand resolves "~", globs and symlinks into existing absolute
// directories (listed paths are therefore under the resolved roots).
func (s *Source) expand(patterns []string) []string {
	var dirs []string
	for _, pat := range patterns {
		pat = expandHome(pat)
		matches, err := filepath.Glob(pat)
		if err != nil || len(matches) == 0 {
			s.log.Warn("replay directory not found, skipping", "dir", pat)
			continue
		}
		for _, m := range matches {
			abs, err := filepath.Abs(m)
			if err != nil {
				continue
			}
			// Resolve symlinks: WalkDir does not descend into a symlinked
			// root, and reference roots must compare with replay roots
			// (and listed paths) in one spelling.
			if r, err := filepath.EvalSymlinks(abs); err == nil {
				abs = r
			}
			if info, err := os.Stat(abs); err != nil || !info.IsDir() {
				s.log.Warn("replay directory not found, skipping", "dir", abs)
				continue
			}
			dirs = append(dirs, filepath.Clean(abs))
		}
	}
	return dirs
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

func underAny(p string, roots []string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
