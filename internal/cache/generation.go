package cache

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Generation is an unpublished generation being written by a Writer. All of
// its writes go through a handle on its own directory.
type Generation struct {
	id     string
	root   *os.Root
	parent *os.Root
	// names maps each case-folded path written so far to its spelling.
	names map[string]string
	dirs  []string
	files []string
}

func (g *Generation) ID() string { return g.id }

// CollisionError reports two paths that differ only by case. They would share
// one file or directory on a case-insensitive filesystem, so a generation
// rejects them on every platform.
type CollisionError struct {
	Path, Existing string
}

func (e *CollisionError) Error() string {
	return fmt.Sprintf("paths %q and %q differ only by case", e.Existing, e.Path)
}

// WriteFile stores one file at a slash-separated relative path. The file is
// created exclusively and flushed before publication can reference it.
func (g *Generation) WriteFile(rel string, data []byte) error {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || rel == ".." ||
		strings.HasPrefix(rel, "../") || strings.ContainsAny(rel, "\x00\\") {
		return fmt.Errorf("unsafe cache path %q", rel)
	}
	// The published file list is JSON, which cannot hold other bytes, so such
	// a name would publish a generation that never verifies.
	if !utf8.ValidString(rel) {
		return fmt.Errorf("cache path %q is not valid UTF-8", rel)
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		spelled := strings.Join(parts[:i+1], "/")
		folded := foldCase(spelled)
		existing, seen := g.names[folded]
		if seen && existing != spelled {
			return &CollisionError{Path: spelled, Existing: existing}
		}
		if seen && i == len(parts)-1 {
			return fmt.Errorf("duplicate cache path %q", rel)
		}
		if !seen && i < len(parts)-1 {
			if err := g.root.Mkdir(spelled, 0o755); err != nil {
				return err
			}
			g.dirs = append(g.dirs, spelled)
		}
		g.names[folded] = spelled
	}
	file, err := g.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscallNoFollow, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	g.files = append(g.files, rel)
	return nil
}

// written lists the files written so far, sorted, as publication records them.
func (g *Generation) written() []string {
	files := slices.Clone(g.files)
	sort.Strings(files)
	return files
}

// Discard removes an unpublished generation after a failed refresh.
func (g *Generation) Discard() error {
	g.root.Close()
	return g.parent.RemoveAll(g.id)
}

// seal flushes every directory the generation created, so a published state
// never names entries that a crash could lose.
func (g *Generation) seal() error {
	for _, dir := range g.dirs {
		if err := syncDirectory(g.root, dir); err != nil {
			return err
		}
	}
	return syncDirectory(g.parent, ".")
}

// foldCase maps each rune to one canonical member of its Unicode case-folding
// orbit, so paths that compare equal under simple case folding, such as Σ, σ,
// and ς, get the same key. Case-insensitive filesystems treat such names as one
// file; strings.ToLower does not, because it leaves ς distinct from σ.
func foldCase(s string) string {
	return strings.Map(func(r rune) rune {
		canonical := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			canonical = min(canonical, f)
		}
		return canonical
	}, s)
}

func randomSuffix() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}
