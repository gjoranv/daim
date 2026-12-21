// Package source turns local file trees and cached repository declarations
// into queryable entry providers. Provider mechanics and scope checks live
// here; deployment-specific source selection stays in configuration and setup.
package source

import (
	"fmt"
	"path"
	"strings"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

// Source is a queryable provider of entries.
type Source interface {
	// Name is the configured source name.
	Name() string
	// CheckAvailability verifies that the source can be read. It does not scan
	// entries. Validation commands use it to require all configured sources.
	CheckAvailability() error
	// Scan returns all entries the source currently exposes.
	Scan() ([]entry.Entry, error)
	// Owns reports whether the given entry id belongs to this source.
	Owns(id string) bool
	// Get returns the full entry for an owned id.
	Get(id string) (entry.Entry, bool, error)
}

// CheckAll verifies every provider before a command uses their entries.
func CheckAll(sources []Source) error {
	for _, s := range sources {
		if err := s.CheckAvailability(); err != nil {
			return err
		}
	}
	return nil
}

// Build constructs the sources declared in the config, in order.
func Build(cfg *config.Config) ([]Source, error) {
	var out []Source
	prefixes := issuePrefixes(cfg.Sources)
	for i := range cfg.Sources {
		sc := cfg.Sources[i]
		switch {
		case sc.IsRepositoryFiles():
			out = append(out, newCachedFilesSource(sc, cfg.CacheDir))
		case sc.Path != "" || sc.Glob != "":
			out = append(out, newFilesSource(sc))
		case sc.IsIssueMirror():
			provider := newPlanSource(sc, cfg.CacheDir)
			provider.claimedPrefixes = prefixes
			out = append(out, provider)
		default:
			return nil, fmt.Errorf("source %q: no recognized location shape", sc.Name)
		}
	}
	return out, nil
}

// Roots returns the directories a files source scans, symlinks resolved: its
// single configured path, or every directory its glob currently matches. Plan
// mirrors have no filesystem root and return nothing.
//
// It exists for the checks that are properties of a tree rather than of an entry
// (which `index.md` files it holds, whether a relative link escapes it). Those
// cannot be derived from the entry list, and a glob source has several roots, so
// the caller cannot just read `path` from the config and be right.
func Roots(sc config.Source) ([]string, error) {
	if sc.Path == "" && sc.Glob == "" {
		return nil, nil
	}
	rs, err := newFilesSource(sc).roots()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.walkDir)
	}
	return out, nil
}

// ExpandID resolves issue aliases and unambiguous short "repo#..." IDs to their
// configured prefixes. Exact configured prefixes take precedence over aliases.
//
// It lives here, with the id grammar, because two callers need the same
// resolution: `daim get`, which accepts the short form a human copies out of a
// hit list, and `daim lint`, which must not report a short form as a dangling
// reference when it names a real entry.
func ExpandID(cfg *config.Config, id string) string {
	h := strings.IndexByte(id, '#')
	if h < 0 {
		return id
	}
	repo, rest := id[:h], id[h:]
	if strings.ContainsRune(repo, '/') {
		prefixes := issuePrefixes(cfg.Sources)
		for _, sc := range cfg.Sources {
			if resolved, ok := configuredIssueID(sc, prefixes, id); ok {
				return resolved
			}
		}
		return id
	}
	if strings.ContainsRune(repo, ':') {
		return id
	}
	var match string
	n := 0
	for _, sc := range cfg.Sources {
		if sc.IsIssueMirror() && path.Base(sc.Repo) == repo {
			match = sc.Repo
			n++
		}
	}
	if n == 1 {
		return match + rest
	}
	return id
}

func issuePrefixes(sources []config.Source) map[string]bool {
	prefixes := map[string]bool{}
	for _, sc := range sources {
		if sc.IsIssueMirror() {
			prefixes[sc.Repo] = true
		}
	}
	return prefixes
}

// configuredIssueID shares get and lint resolution without changing emitted IDs.
func configuredIssueID(sc config.Source, claimed map[string]bool, id string) (string, bool) {
	if !sc.IsIssueMirror() {
		return id, false
	}
	prefix, rest, ok := strings.Cut(id, "#")
	if !ok {
		return id, false
	}
	if prefix == sc.Repo {
		return id, true
	}
	if claimed[prefix] {
		return id, false
	}
	for _, alias := range sc.RepositoryAliases() {
		if prefix == alias {
			return sc.Repo + "#" + rest, true
		}
	}
	return id, false
}
