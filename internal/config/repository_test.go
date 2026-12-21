package config

import (
	"strings"
	"testing"
)

func TestRepositoryDeclarationsPreserveExistingLocations(t *testing.T) {
	cfg, err := Load(writeConfig(t, `
checkouts:
  cloud: /not-created/cloud
sources:
  - {name: local, audience: team, role: docs, checkout: cloud, subpath: docs}
  - {name: issues, audience: team, role: plans, repo: acme/notes}
  - {name: explicit-issues, audience: team, role: records, repo: github.com/acme/notes, content: issues, state: closed}
  - name: cached
    audience: team
    role: docs
    repo: github.com/acme/notes
    content: files
    subpath: docs
    include: ["*.md"]
    exclude:
      - "README.md"
      - "CONVENTIONS.md"
  - {name: cached-bundle, audience: team, role: bundle, repo: acme/bundle, content: files}
`))
	if err != nil {
		t.Fatal(err)
	}
	local, legacy, explicit, cached := cfg.Sources[0], cfg.Sources[1], cfg.Sources[2], cfg.Sources[3]
	if local.Content != "" || local.Path != "/not-created/cloud/docs" || local.Repo != "" {
		t.Fatalf("local declaration changed: %+v", local)
	}
	if !legacy.IsIssueMirror() || legacy.Repo != "acme/notes" || legacy.State != "all" {
		t.Fatalf("legacy issue declaration changed: %+v", legacy)
	}
	if !explicit.IsIssueMirror() || explicit.Repo != "github.com/acme/notes" || explicit.State != "closed" {
		t.Fatalf("explicit issue declaration = %+v", explicit)
	}
	if !cached.IsRepositoryFiles() || cached.IsIssueMirror() || cached.Path != "" || cached.State != "" || len(cached.Exclude) != 2 {
		t.Fatalf("cached declaration = %+v", cached)
	}
}

func TestRepositoryIdentityAliasesDoNotRewriteDeclarations(t *testing.T) {
	for _, spelling := range []string{"acme/notes", "github.com/acme/notes", "GITHUB.COM/Acme/Notes"} {
		identity, err := ParseRepository(spelling)
		if err != nil || identity.Canonical() != "github.com/acme/notes" {
			t.Fatalf("identity for %q = %+v, %v", spelling, identity, err)
		}
		cfg, err := Load(writeConfig(t, "sources:\n  - {name: issues, audience: team, role: plans, repo: "+spelling+"}\n"))
		if err != nil || cfg.Sources[0].Repo != spelling {
			t.Fatalf("configured issue prefix changed for %q: %+v, %v", spelling, cfg, err)
		}
	}
}

func TestEnterpriseIssueDeclarationsPreserveHost(t *testing.T) {
	for _, content := range []string{"", ", content: issues"} {
		cfg, err := Load(writeConfig(t, "sources:\n  - {name: issues, audience: team, role: plans, repo: GitHub.acme.test/Acme/Notes"+content+"}\n"))
		if err != nil {
			t.Fatal(err)
		}
		sc := cfg.Sources[0]
		if sc.Repo != "GitHub.acme.test/Acme/Notes" || !sc.IsIssueMirror() || sc.State != "all" {
			t.Fatalf("Enterprise declaration changed: %+v", sc)
		}
		for _, alias := range sc.RepositoryAliases() {
			if alias == "Acme/Notes" || strings.HasPrefix(alias, "github.com/") {
				t.Fatalf("Enterprise mirror acquired a public GitHub alias: %v", sc.RepositoryAliases())
			}
		}
	}
}

func TestRepositoryContentValidation(t *testing.T) {
	for _, test := range []struct{ source, want string }{
		{`path: /tmp/docs, content: files`, "content is only valid with repo"},
		{`repo: acme/docs, content: trees`, "unknown content"},
		{`repo: gitlab.com/acme/docs, content: files`, "unsupported repository host"},
		{`repo: github.com/acme/docs/extra, content: files`, "invalid repository"},
		{`repo: acme/.., content: files`, "invalid repository"},
		{`repo: acme/docs, content: files, path: /tmp/docs`, "cannot be combined with repo"},
		{`repo: acme/docs, content: files, checkout: cloud`, "choose exactly one location"},
		{`repo: acme/docs, content: files, state: all`, "state are only valid for a plan-mirror"},
		{`repo: acme/docs, content: issues, subpath: docs`, "subpath is only valid"},
		{`repo: acme/docs, include: ['*.md']`, "only valid for a file-tree source"},
		{`repo: acme/docs, content: files, subpath: ../private`, "must not escape"},
		{`repo: acme/docs, content: files, subpath: /etc`, "must be relative"},
		{`repo: acme/docs, content: files, editable: true`, "not a recognized source field"},
	} {
		t.Run(test.source, func(t *testing.T) {
			_, err := Load(writeConfig(t, "checkouts: {cloud: /tmp/cloud}\nsources:\n  - {name: source, audience: team, role: docs, "+test.source+"}\n"))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("validation error = %v; want %q", err, test.want)
			}
		})
	}
}
