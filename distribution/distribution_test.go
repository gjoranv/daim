package distribution

import (
	"slices"
	"strings"
	"testing"
)

// The shipped file belongs to the distribution, so its test checks only that
// it loads; the fixtures below cover the rules.
func TestEmbeddedProfileIsValid(t *testing.T) {
	if _, err := Parse(embedded); err != nil {
		t.Fatalf("embedded defaults.yaml: %v", err)
	}
	Embedded()
}

const fixture = `schema_version: 1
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
    - name: product-guides
      audience: team
      role: docs
      repo: github.com/ACME/product
      content: files
      subpath: guides
      checkout_binding: product
    - name: common
      audience: team
      role: bundle
      repo: github.com/acme/team-bundle
      content: files
      exclude: [README.md]
  suggestions:
    - name: records
      purpose: Team decision records
      audience: team
      role: records
      repo: github.com/acme/records
      content: files
      subpath: records
      exclude: [README.md]
    - name: plans
      purpose: Team plan issues
      audience: team
      role: plans
      repo: github.com/acme/records
      state: all
    - name: product-docs-all
      purpose: All product documentation, not only Markdown at the top
      audience: team
      role: docs
      repo: github.com/acme/product
      content: files
      subpath: docs
  guides:
    optional_sources: https://example.com/daim/optional-sources
formula:
  require_relative: ../lib/download_strategy
  download_strategy: Acme::AuthenticatedDownloadStrategy
`

func TestFixtureProfile(t *testing.T) {
	profile, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	setup := profile.Setup
	if len(setup.Defaults) != 3 || len(setup.Suggestions) != 3 {
		t.Fatalf("profile = %+v", setup)
	}
	docs := setup.Defaults[0]
	if docs.CheckoutBinding != "product" || docs.Source.Name != "product-docs" || docs.Source.Subpath != "docs" ||
		!slices.Equal(docs.Source.Include, []string{"*.md"}) || !docs.Source.IsRepositoryFiles() {
		t.Errorf("first default = %+v", docs)
	}
	if setup.Defaults[2].CheckoutBinding != "common" {
		t.Errorf("binding without checkout_binding = %q, want the source name", setup.Defaults[2].CheckoutBinding)
	}
	if !setup.Suggestions[1].Source.IsIssueMirror() || setup.Suggestions[1].Source.State != "all" {
		t.Errorf("issue suggestion = %+v", setup.Suggestions[1])
	}
	if got := setup.CheckoutNames(); !slices.Equal(got, []string{"common", "product"}) {
		t.Errorf("checkout names = %q", got)
	}
	if setup.Guides.OptionalSources == "" || setup.Guides.PersonalBundle != "" || setup.Guides.EditableBundle != "" {
		t.Errorf("guides = %+v", setup.Guides)
	}
	want := Formula{RequireRelative: "../lib/download_strategy", DownloadStrategy: "Acme::AuthenticatedDownloadStrategy"}
	if profile.Formula != want {
		t.Errorf("formula = %+v, want %+v", profile.Formula, want)
	}
}

func TestEmptyProfile(t *testing.T) {
	profile, err := Parse([]byte("schema_version: 1\nsetup:\n  defaults: []\n  suggestions: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Setup.Defaults) != 0 || len(profile.Setup.CheckoutNames()) != 0 {
		t.Errorf("profile = %+v", profile)
	}
	// Without a formula section, archives download without authentication.
	if profile.Formula != (Formula{}) {
		t.Errorf("formula = %+v", profile.Formula)
	}
}

func formulaWith(requireRelative, strategy string) string {
	return "schema_version: 1\nformula:\n  require_relative: " + requireRelative + "\n  download_strategy: " + strategy + "\n"
}

func TestAcceptsFormulaPolicies(t *testing.T) {
	for _, path := range []string{"download_strategy", "../lib/download_strategy", "./lib/strategy.rb", "../../vendor/acme-auth/strategy"} {
		if _, err := Parse([]byte(formulaWith(path, "Strategy"))); err != nil {
			t.Errorf("require_relative %s: %v", path, err)
		}
	}
	// Only a leading BEGIN or END is a keyword; inside a namespace, and in
	// longer names, they are constants.
	for _, strategy := range []string{"Acme::BEGIN", "Acme::END", "Acme::Begin", "Ends", "ENDPOINT", "BEGINNER::Strategy"} {
		if _, err := Parse([]byte(formulaWith("../lib/strategy", strategy))); err != nil {
			t.Errorf("download_strategy %s: %v", strategy, err)
		}
	}
}

func TestRejectsInvalidProfiles(t *testing.T) {
	const header = "schema_version: 1\nsetup:\n"
	const docs = "    - {name: docs, audience: team, role: docs, repo: github.com/acme/docs, content: files}\n"
	for _, test := range []struct {
		name, data, want string
	}{
		{"empty file", "", "declare schema_version"},
		{"missing version", "setup: {}\n", "no schema_version"},
		{"unknown version", "schema_version: 2\n", "schema_version 2"},
		{"unknown top-level field", header + "  defaults: []\nextra: true\n", "extra"},
		{"second document", "schema_version: 1\nsetup: {}\n---\nunknown_section: true\n", "single YAML document"},
		{"second valid document", "schema_version: 1\nsetup: {}\n---\nschema_version: 1\n", "single YAML document"},
		{"malformed trailing input", "schema_version: 1\nsetup: {}\n---\n[unclosed\n", "parse distribution defaults"},
		{"unknown setup field", header + "  catalog: []\n", "catalog"},
		{"issue default", header + "  defaults:\n    - {name: plans, audience: team, role: plans, repo: acme/plans}\n", "content: files"},
		{"default with a local path", header + "  defaults:\n    - {name: docs, audience: team, role: docs, path: /tmp/docs, content: files}\n", "path"},
		{"default with review override", header + "  defaults:\n    - {name: docs, audience: team, role: docs, repo: github.com/acme/docs, content: files, reviewed: false}\n", "reviewed"},
		{"default from another host", header + "  defaults:\n    - {name: docs, audience: team, role: docs, repo: git.example.com/acme/docs, content: files}\n", "github.com"},
		{"invalid declaration", header + "  defaults:\n    - {name: docs, audience: everyone, role: docs, repo: github.com/acme/docs, content: files}\n", "everyone"},
		{"invalid binding", header + "  defaults:\n    - {name: docs, audience: team, role: docs, repo: github.com/acme/docs, content: files, checkout_binding: \"a b\"}\n", "checkout_binding"},
		{"ambiguous binding", header + "  defaults:\n" + docs + "    - {name: other, audience: team, role: docs, repo: github.com/acme/other, content: files, checkout_binding: Docs}\n", "ambiguous"},
		{"bundle without its contract", header + "  defaults:\n    - {name: team, audience: team, role: bundle, repo: github.com/acme/team, content: files, include: [\"notes/**\"]}\n", "contract file index.md"},
		{"duplicate name", header + "  defaults:\n" + docs + "  suggestions:\n    - {name: docs, purpose: Again, audience: team, role: docs, repo: github.com/acme/again, content: files}\n", "duplicate source name"},
		{"suggestion repeats a default", header + "  defaults:\n" + docs + "  suggestions:\n    - {name: again, purpose: Again, audience: team, role: docs, repo: github.com/ACME/docs, content: files}\n", "same source as default"},
		{"suggestion with a binding", header + "  suggestions:\n    - {name: docs, purpose: Docs, audience: team, role: docs, repo: github.com/acme/docs, content: files, checkout_binding: docs}\n", "checkout_binding"},
		{"suggestion without purpose", header + "  suggestions:\n    - {name: docs, audience: team, role: docs, repo: github.com/acme/docs, content: files}\n", "needs a purpose"},
		{"local suggestion", header + "  suggestions:\n    - {name: notes, purpose: Notes, audience: operator, role: docs}\n", "must declare a repo"},
		{"insecure guide", header + "  guides:\n    optional_sources: http://example.com/guide\n", "https"},
		{"relative guide", header + "  guides:\n    personal_bundle: docs/bundles.md\n", "https"},
		{"insecure editable bundle guide", header + "  guides:\n    editable_bundle: http://example.com/editable\n", "guide editable_bundle"},
		{"unknown guide", header + "  guides:\n    install: https://example.com/\n", "install"},
		{"unknown formula field", "schema_version: 1\nformula:\n  tap: acme/tools\n", "tap"},
		{"strategy without its file", "schema_version: 1\nformula:\n  download_strategy: Strategy\n", "together"},
		{"file without a strategy", "schema_version: 1\nformula:\n  require_relative: ../lib/strategy\n", "together"},
		{"absolute strategy file", formulaWith("/lib/strategy", "Strategy"), "relative path"},
		{"strategy file is a directory", formulaWith("../lib/..", "Strategy"), "relative path"},
		{"empty path segment", formulaWith("../lib//strategy", "Strategy"), "relative path"},
		{"quote in strategy file", formulaWith(`'../lib/x"; system "id'`, "Strategy"), "relative path"},
		{"interpolation in strategy file", formulaWith(`"../lib/#{x}"`, "Strategy"), "relative path"},
		{"lowercase strategy", formulaWith("../lib/strategy", "strategy"), "Ruby class name"},
		{"strategy expression", formulaWith("../lib/strategy", "Strategy.new"), "Ruby class name"},
		{"empty namespace", formulaWith("../lib/strategy", "Acme::::Strategy"), "Ruby class name"},
		{"BEGIN keyword", formulaWith("../lib/strategy", "BEGIN"), "keyword BEGIN"},
		{"END keyword", formulaWith("../lib/strategy", "END"), "keyword END"},
		{"BEGIN namespace", formulaWith("../lib/strategy", "BEGIN::Strategy"), "keyword BEGIN"},
		{"END namespace", formulaWith("../lib/strategy", "END::Strategy"), "keyword END"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Parse([]byte(test.data))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want it to mention %q", err, test.want)
			}
		})
	}
}
