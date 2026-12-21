// Package distributiontest supplies a fictional organization profile for
// tests, so that setup is exercised without any real organization's data.
package distributiontest

import (
	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/internal/config"
)

// Fixture has one documentation default whose checkout binding differs from
// its source name, one shared bundle default, and suggestions of each content
// kind.
const Fixture = `schema_version: 1
setup:
  defaults:
    - name: product-docs
      audience: team
      role: docs
      repo: github.com/acme/product
      content: files
      subpath: docs
      include: ["*.md"]
      checkout_binding: product
    - name: common
      audience: team
      role: bundle
      repo: github.com/acme/team-bundle
      content: files
      exclude: [README.md]
  suggestions:
    - name: decisions
      purpose: Team decision and work records
      audience: team
      role: records
      repo: github.com/acme/decisions
      content: files
      subpath: records
      exclude: [README.md]
    - name: decisions-plans
      purpose: Team plan issues
      audience: team
      role: plans
      repo: github.com/acme/decisions
      content: issues
      state: all
    - name: operations-docs
      purpose: Operations documentation
      audience: team
      role: docs
      repo: github.com/acme/handbook
      content: files
      subpath: documentation/operations
      exclude: ["runbooks/**"]
    - name: tools-docs
      purpose: Tooling documentation
      audience: team
      role: docs
      repo: github.com/acme/tools
      content: files
      include: ["**/README.md", "**/REFERENCE.md", "**/docs/**/*.md", "**/reference/**/*.md"]
      exclude: [AGENTS.md, "CLAUDE*.md", "**/test/**", "**/tests/**", "**/testdata/**", "**/fixtures/**"]
  guides:
    optional_sources: https://example.com/daim/sources#optional-sources
`

// Setup returns a fresh copy of the fixture's setup profile.
func Setup() distribution.Setup {
	profile, err := distribution.Parse([]byte(Fixture))
	if err != nil {
		panic("invalid distributiontest fixture: " + err.Error())
	}
	return profile.Setup
}

// Defaults returns fresh copies of the fixture's default sources.
func Defaults() []config.Source {
	var sources []config.Source
	for _, d := range Setup().Defaults {
		sources = append(sources, d.Source)
	}
	return sources
}
