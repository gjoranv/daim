package source

import (
	"os"
	"path/filepath"
	"strings"
)

// claudeProject derives a project label for a Claude Code memory directory.
//
// Migrated projects have their memory dir symlinked into a shared memory repo
// (e.g. ~/.claude/projects/<sanitized>/memory -> .../memory-repo/widget); the
// clean project name is then the symlink target's basename. Unmigrated
// projects are real directories named after a sanitized absolute path
// (/home/u/git/widget -> -home-u-git-widget); the fallback de-sanitizes that
// name. The fallback cannot recover dashes in the original repo name, which is
// why the symlink path is preferred.
func claudeProject(memDir string) string {
	if target, err := os.Readlink(memDir); err == nil {
		t := strings.TrimRight(target, string(os.PathSeparator))
		if base := filepath.Base(t); base != "" && base != "." {
			return base
		}
	}
	// Fallback: de-sanitize the parent (the <sanitized> project dir name).
	parent := filepath.Base(filepath.Dir(memDir))
	return deSanitize(parent)
}

// deSanitize converts a sanitized Claude project directory name back to a
// best-effort project label: leading separators are dropped and the final
// path segment is returned.
func deSanitize(name string) string {
	name = strings.TrimLeft(name, "-")
	path := strings.ReplaceAll(name, "-", "/")
	base := filepath.Base(path)
	if base == "" || base == "." || base == "/" {
		return name
	}
	return base
}
