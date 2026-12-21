package config

import (
	"fmt"
	"regexp"
	"strings"
)

// RepositoryIdentity separates a repository's identity from declaration
// spelling, issue-ID prefixes, and legacy cache directory names.
type RepositoryIdentity struct {
	Host  string
	Owner string
	Name  string
}

var repositoryOwner = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*$`)
var repositoryName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
var repositoryHost = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(?::[0-9]+)?$`)

// ParseRepository accepts [HOST/]OWNER/REPO declarations. Remote URL
// discovery is separate; a configured repository is not a URL or local path.
func ParseRepository(value string) (RepositoryIdentity, error) {
	parts := strings.Split(value, "/")
	host := "github.com"
	if len(parts) == 3 {
		host, parts = strings.ToLower(parts[0]), parts[1:]
		if !repositoryHost.MatchString(host) {
			return RepositoryIdentity{}, fmt.Errorf("invalid repository host %q", host)
		}
	}
	if len(parts) != 2 || !repositoryOwner.MatchString(parts[0]) ||
		!repositoryName.MatchString(parts[1]) || parts[1] == "." || parts[1] == ".." {
		return RepositoryIdentity{}, fmt.Errorf("invalid repository %q; use owner/name or HOST/owner/name", value)
	}
	return RepositoryIdentity{Host: host, Owner: parts[0], Name: parts[1]}, nil
}

// Canonical is the case-insensitive GitHub identity used for matching. It must
// not replace a configured issue-ID prefix or an existing cache path.
func (r RepositoryIdentity) Canonical() string {
	return r.Host + "/" + strings.ToLower(r.Slug())
}

// Slug is the owner/name accepted by GitHub API and issue commands.
func (r RepositoryIdentity) Slug() string { return r.Owner + "/" + r.Name }

func (s Source) IsIssueMirror() bool {
	return s.Repo != "" && (s.Content == "" || s.Content == "issues")
}

func (s Source) IsRepositoryFiles() bool {
	return s.Repo != "" && s.Content == "files"
}

// RepositoryAliases keeps the configured spelling first for compatibility.
// Other spellings recognize the same repository without creating new IDs.
func (s Source) RepositoryAliases() []string {
	result := []string{s.Repo}
	identity, err := ParseRepository(s.Repo)
	if err != nil {
		return result
	}
	aliases := []string{identity.Host + "/" + identity.Slug()}
	if identity.Host == "github.com" {
		aliases = append([]string{identity.Slug()}, aliases...)
	}
	for _, alias := range aliases {
		found := false
		for _, previous := range result {
			found = found || previous == alias
		}
		if !found {
			result = append(result, alias)
		}
	}
	return result
}
