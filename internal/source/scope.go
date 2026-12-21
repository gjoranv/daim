package source

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gjoranv/daim/internal/config"
)

// FileScope describes repository selection and source-relative file rules.
// Materializers retain Subpath when locating content; readers apply the same
// rules beneath the resulting scope root.
type FileScope struct {
	Subpath string
	Include []string
	Exclude []string
}

func ScopeFor(sc config.Source) FileScope {
	return FileScope{Subpath: sc.Subpath, Include: slices.Clone(sc.Include), Exclude: slices.Clone(sc.Exclude)}
}

// Allows checks content paths, including contract files that are not entries.
// A caller must separately prove containment and inspect filesystem entry types.
func (s FileScope) Allows(rel string) bool {
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel ||
		rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	name := path.Base(rel)
	for _, pattern := range s.Exclude {
		if patternMatch(pattern, rel, name) {
			return false
		}
	}
	if len(s.Include) == 0 {
		return true
	}
	for _, pattern := range s.Include {
		if patternMatch(pattern, rel, name) {
			return true
		}
	}
	return false
}

// excludesTree only prunes exclusions that cover every descendant. File include
// patterns such as *.md do not decide whether a directory can be traversed.
func (s FileScope) excludesTree(rel string) bool {
	for _, pattern := range s.Exclude {
		if pattern == "*" || pattern == "**" ||
			strings.HasSuffix(pattern, "/**") && pathMatch(pattern, rel) {
			return true
		}
	}
	return false
}

// EntryAllowed adds scanner eligibility to content authorization. Structural
// bundle files can be readable under Allows without being query results.
func (s FileScope) EntryAllowed(rel string) bool {
	if !s.Allows(rel) || !strings.HasSuffix(strings.ToLower(rel), ".md") {
		return false
	}
	for _, name := range structuralExcludes {
		if strings.EqualFold(filepath.Base(rel), name) {
			return false
		}
	}
	return true
}
