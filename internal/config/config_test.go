package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAndDefaults(t *testing.T) {
	path := writeConfig(t, `
sources:
  - name: common
    audience: team
    role: bundle
    path: /tmp/common
    reviewed: true
    catalogs: generated
  - name: inbox
    audience: operator
    role: staging
    glob: /tmp/projects/*/memory
  - name: plans
    audience: team
    role: plans
    repo: acme/notes
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 3 {
		t.Fatalf("want 3 sources, got %d", len(cfg.Sources))
	}
	if cfg.CacheDir == "" || cfg.QueryLog == "" {
		t.Error("defaults for cache_dir/query_log not applied")
	}
	if cfg.Sources[1].Attribution != "basename" {
		t.Errorf("attribution default = %q, want basename", cfg.Sources[1].Attribution)
	}
	if cfg.Sources[2].State != "all" {
		t.Errorf("plan state default = %q, want all", cfg.Sources[2].State)
	}
}

func TestLoadEmptyConfig(t *testing.T) {
	for _, contents := range []string{"", "# comments only\n"} {
		cfg, err := Load(writeConfig(t, contents))
		if err != nil {
			t.Fatalf("Load(%q): %v", contents, err)
		}
		if cfg.CacheDir == "" || cfg.QueryLog == "" || len(cfg.Sources) != 0 {
			t.Errorf("empty config defaults = %+v", cfg)
		}
	}
}

func TestCheckoutBindingResolvesSourcePathWithoutFilesystemAccess(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-created")
	cfg, err := Load(writeConfig(t, "checkouts:\n  service: "+root+"\nsources:\n  - {name: docs, audience: team, role: docs, checkout: service, subpath: docs}\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Sources[0]
	if s.Checkout != "service" || s.Subpath != "docs" {
		t.Errorf("binding metadata = checkout %q, subpath %q", s.Checkout, s.Subpath)
	}
	if s.CheckoutRoot != root || s.Path != filepath.Join(root, "docs") {
		t.Errorf("resolved source = root %q, path %q", s.CheckoutRoot, s.Path)
	}
}

func TestCheckoutBindingExpandsHome(t *testing.T) {
	cfg, err := Load(writeConfig(t, "checkouts: {home: ~/repo}\nsources:\n  - {name: docs, audience: team, role: docs, checkout: home}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Sources[0].Path, ExpandHome("~/repo"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
}

func TestCheckoutBindingRejectsRelativeRoot(t *testing.T) {
	_, err := Load(writeConfig(t, "checkouts: {service: repos/service}\nsources:\n  - {name: docs, audience: team, role: docs, checkout: service, subpath: docs}\n"))
	if err == nil || !strings.Contains(err.Error(), `checkout "service"`) || !strings.Contains(err.Error(), "must be absolute") || !strings.Contains(err.Error(), "~/") {
		t.Fatalf("want actionable relative-root error, got %v", err)
	}
}

func TestCheckoutValidation(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   string
	}{
		{"unknown alias", "sources:\n  - {name: docs, audience: team, role: docs, checkout: missing}\n", "unknown checkout"},
		{"blank binding", "checkouts: {repo: \"\"}\nsources: []\n", "path is required"},
		{"checkout and path", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, path: /tmp/docs, checkout: repo}\n", "choose exactly one location"},
		{"checkout and glob", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, glob: /tmp/*, checkout: repo}\n", "choose exactly one location"},
		{"checkout and repo", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, repo: acme/docs, checkout: repo}\n", "choose exactly one location"},
		{"subpath without checkout", "sources:\n  - {name: docs, audience: team, role: docs, path: /tmp/docs, subpath: sub}\n", "subpath is only valid with checkout"},
		{"absolute subpath", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, checkout: repo, subpath: /etc}\n", "must be relative"},
		{"dot subpath", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, checkout: repo, subpath: .}\n", "omit it"},
		{"escaping subpath", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, checkout: repo, subpath: ../outside}\n", "must not escape"},
		{"unclean subpath", "checkouts: {repo: /tmp/repo}\nsources:\n  - {name: docs, audience: team, role: docs, checkout: repo, subpath: docs/../notes}\n", "must be clean"},
		{"bundle checkout", "checkouts: {bundle: /tmp/bundle}\nsources:\n  - {name: bundle, audience: team, role: bundle, checkout: bundle, catalogs: generated}\n", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, test.config))
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestRejectDuplicateNames(t *testing.T) {
	path := writeConfig(t, `
sources:
  - {name: x, audience: team, role: docs, path: /tmp/a}
  - {name: x, audience: operator, role: bundle, path: /tmp/b}
`)
	if _, err := Load(path); err == nil {
		t.Error("expected duplicate-name error")
	}
}

func TestRejectCachedNamesDifferingOnlyByCase(t *testing.T) {
	path := writeConfig(t, `
sources:
  - {name: Docs, audience: team, role: docs, repo: github.com/acme/a, content: files}
  - {name: docs, audience: operator, role: plans, repo: acme/b}
`)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "only by case") {
		t.Errorf("err = %v, want a case-collision error", err)
	}
	// Local sources keep a directory of their own, so their names may differ
	// only by case.
	path = writeConfig(t, `
sources:
  - {name: Docs, audience: team, role: docs, path: /tmp/a}
  - {name: docs, audience: operator, role: plans, repo: acme/b}
`)
	if _, err := Load(path); err != nil {
		t.Errorf("local and cached names differing by case: %v", err)
	}
}

// Filesystems may treat Unicode case or normalization variants as one
// directory, so names that select a cache directory are limited to ASCII.
func TestCachedSourceNamesAreASCII(t *testing.T) {
	for _, name := range []string{"Σ", "caf\u00e9", "cafe\u0301", ".hidden"} {
		path := writeConfig(t, `
sources:
  - {name: "`+name+`", audience: team, role: docs, repo: github.com/acme/a, content: files}
`)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "ASCII") {
			t.Errorf("name %q: err = %v, want an ASCII-name error", name, err)
		}
	}
	path := writeConfig(t, `
sources:
  - {name: product-docs_2.x, audience: team, role: docs, repo: github.com/acme/a, content: files}
  - {name: café, audience: team, role: docs, path: /tmp/local}
`)
	if _, err := Load(path); err != nil {
		t.Errorf("ASCII cached name and non-ASCII local name: %v", err)
	}
}

// A source name is embedded verbatim in every id it mints, so a name carrying an
// id delimiter is rejected at load rather than producing unparseable ids. The
// error names the offending character so the fix is obvious.
func TestRejectNamesCarryingIDDelimiters(t *testing.T) {
	tests := []struct {
		name   string
		source string
		wants  []string
	}{
		{"colon", `{name: "a:b", audience: team, role: docs, path: /tmp/a}`, []string{`"a:b"`, `":"`, "delimiter"}},
		{"hash", `{name: "a#b", audience: team, role: docs, path: /tmp/a}`, []string{`"a#b"`, `"#"`, "delimiter"}},
		{"colon in plan source", `{name: "p:q", audience: team, role: plans, repo: acme/notes}`, []string{`"p:q"`, `":"`}},
		{"leading whitespace", `{name: " x", audience: team, role: docs, path: /tmp/a}`, []string{"whitespace"}},
		{"trailing whitespace", `{name: "x ", audience: team, role: docs, path: /tmp/a}`, []string{"whitespace"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, "sources:\n  - "+test.source+"\n"))
			if err == nil {
				t.Fatal("expected validation error")
			}
			for _, want := range test.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q should mention %q", err, want)
				}
			}
		})
	}
}

// Names that merely look odd stay legal: only the id delimiters are forbidden, so
// a slash-bearing or dotted name still loads.
func TestAcceptsUnusualButDelimiterFreeNames(t *testing.T) {
	for _, name := range []string{"team/docs", "a.b-c_d", "Bundle2"} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, "sources:\n  - {name: \""+name+"\", audience: team, role: docs, path: /tmp/a}\n")
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("name %q should be accepted: %v", name, err)
			}
			if cfg.Sources[0].Name != name {
				t.Errorf("name = %q, want %q", cfg.Sources[0].Name, name)
			}
		})
	}
}

func TestRejectUnknownAndMissingAudienceRole(t *testing.T) {
	tests := []struct {
		name   string
		source string
		wants  []string
	}{
		{"unknown audience", `{name: x, audience: company, role: docs, path: /tmp/a}`, []string{`"company"`, "operator", "team", "world"}},
		{"missing audience", `{name: x, role: docs, path: /tmp/a}`, []string{"audience is required"}},
		{"unknown role", `{name: x, audience: team, role: record, path: /tmp/a}`, []string{`"record"`, "bundle", "records", "staging"}},
		{"missing role", `{name: x, audience: team, path: /tmp/a}`, []string{"role is required"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, "sources:\n  - "+test.source+"\n"))
			if err == nil {
				t.Fatal("expected validation error")
			}
			for _, want := range test.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q should mention %q", err, want)
				}
			}
		})
	}
}

func TestLegacyLayerGetsMigrationHint(t *testing.T) {
	path := writeConfig(t, `
sources:
  - {name: records, layer: repo-docs, path: /tmp/records}
`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected legacy-layer error")
	}
	for _, want := range []string{`source "records"`, `field "layer" was removed`, "audience", "role: docs", "role: records"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestStrictYAMLKeys(t *testing.T) {
	path := writeConfig(t, `
sources:
  - {name: x, audience: team, role: docs, path: /tmp/a, reviewd: true}
`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "reviewd") || strings.Contains(err.Error(), "config.Source") {
		t.Fatalf("unknown key should fail with its name, got %v", err)
	}
}

func TestRejectInvalidCombinations(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"team staging", `{name: x, audience: team, role: staging, path: /tmp/a}`, `staging" requires audience "operator`},
		{"path and glob", `{name: x, audience: team, role: docs, path: /tmp/a, glob: /tmp/*}`, "only one of path or glob"},
		{"malformed glob", `{name: x, audience: team, role: docs, glob: "["}`, "malformed glob"},
		{"both location shapes", `{name: x, audience: team, role: docs, path: /tmp/a, repo: acme/notes}`, "cannot be combined with repo"},
		{"missing location", `{name: x, audience: team, role: docs}`, "one location is required"},
		{"bad attribution", `{name: x, audience: team, role: docs, path: /tmp/a, attribution: magic}`, "unknown attribution"},
		{"bad state", `{name: x, audience: team, role: plans, repo: acme/notes, state: merged}`, "unknown state"},
		{"catalog non-bundle", `{name: x, audience: team, role: records, path: /tmp/a, catalogs: generated}`, "requires a single-path source with role bundle"},
		{"catalog cached bundle", `{name: x, audience: team, role: bundle, repo: github.com/acme/notes, content: files, catalogs: generated}`, "requires a single-path source with role bundle"},
		{"plan bundle", `{name: x, audience: team, role: bundle, repo: acme/notes}`, `role "bundle" requires a single path`},
		{"glob bundle", `{name: x, audience: operator, role: bundle, glob: /tmp/*}`, `role "bundle" requires a single path`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, "sources:\n  - "+test.source+"\n"))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want error containing %q, got %v", test.want, err)
			}
		})
	}
}

// Only bundle constrains location shape, so every other role pairs with either scanner: a
// plan mirror may be read as records, docs, or a staging inbox, and plan
// documents in a checkout may be read as plans. The rejection table above cannot
// see this, since a guard banning repo locations in every role but plans satisfies it
// just as well, which is how one shipped.
func TestLocationShapeAndRoleStayIndependentOutsideBundle(t *testing.T) {
	tests := []struct {
		name   string
		source string
		role   string
	}{
		{"plan records", `{name: p, audience: team, role: records, repo: acme/notes}`, "records"},
		{"plan docs", `{name: p, audience: team, role: docs, repo: acme/notes}`, "docs"},
		{"plan staging", `{name: p, audience: operator, role: staging, repo: acme/notes}`, "staging"},
		{"files plans", `{name: p, audience: team, role: plans, path: /tmp/a}`, "plans"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, "sources:\n  - "+test.source+"\n"))
			if err != nil {
				t.Fatalf("the pairing should load: %v", err)
			}
			if cfg.Sources[0].Role != test.role {
				t.Errorf("role = %q, want %q", cfg.Sources[0].Role, test.role)
			}
		})
	}
}

func TestRejectsRemovedGlobalEntryTypes(t *testing.T) {
	_, err := Load(writeConfig(t, "entry_types: [gotcha, decision]\nsources: []\n"))
	if err == nil || !strings.Contains(err.Error(), "entry_types") {
		t.Fatalf("global entry_types should be rejected, got %v", err)
	}
}

// The ephemeral-link list is deployment vocabulary: daim takes
// it as given, but a blank or wildcard-only pattern would match every link and
// is rejected at load, since an unfinished edit is the only way to write one.
func TestEphemeralLinkPatterns(t *testing.T) {
	cfg, err := Load(writeConfig(t, "ephemeral_links: [\"ci.example.com/pipeline/\", \"dashboards.example.com/d/\"]\nsources: []\n"))
	if err != nil {
		t.Fatalf("a declared pattern list should load: %v", err)
	}
	if len(cfg.EphemeralLinks) != 2 {
		t.Errorf("ephemeral_links = %v, want both patterns", cfg.EphemeralLinks)
	}

	// Padding is trimmed rather than carried: a pattern kept with its spaces would
	// match no URL, disarming the check while the config still read as armed.
	cfg, err = Load(writeConfig(t, "ephemeral_links: [\"  ci.example.com/pipeline/  \"]\nsources: []\n"))
	if err != nil {
		t.Fatalf("a padded pattern should load: %v", err)
	}
	if cfg.EphemeralLinks[0] != "ci.example.com/pipeline/" {
		t.Errorf("pattern = %q, want it trimmed", cfg.EphemeralLinks[0])
	}

	cfg, err = Load(writeConfig(t, "ephemeral_links: [\"ci.example.com/pipeline/*/run/\"]\nsources: []\n"))
	if err != nil {
		t.Fatalf("a wildcard pattern should load: %v", err)
	}
	if cfg.EphemeralLinks[0] != "ci.example.com/pipeline/*/run/" {
		t.Errorf("wildcard pattern = %q, want it preserved", cfg.EphemeralLinks[0])
	}

	_, err = Load(writeConfig(t, "ephemeral_links: [\"ci.example.com/pipeline/\", \"   \"]\nsources: []\n"))
	if err == nil || !strings.Contains(err.Error(), "ephemeral_links[1]") {
		t.Fatalf("want an error naming the blank pattern, got %v", err)
	}

	for _, pattern := range []string{"*", "  * *  ", "\t***\t"} {
		_, err = Load(writeConfig(t, "ephemeral_links: [\""+pattern+"\"]\nsources: []\n"))
		if err == nil || !strings.Contains(err.Error(), "ephemeral_links[0]") || !strings.Contains(err.Error(), "only wildcards") {
			t.Errorf("pattern %q: want actionable wildcard-only error, got %v", pattern, err)
		}
	}
}

func TestLegacyKindGetsMigrationHint(t *testing.T) {
	for _, legacy := range []string{"files", "plan", ""} {
		path := writeConfig(t, "sources:\n  - {name: x, kind: \""+legacy+"\", audience: team, role: docs, path: /tmp/a}\n")
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), `field "kind" was removed`) || !strings.Contains(err.Error(), "checkout") || !strings.Contains(err.Error(), "repo") {
			t.Fatalf("expected kind migration error, got %v", err)
		}
	}
}

func TestPreferenceRankCompatibility(t *testing.T) {
	tests := []struct {
		audience string
		role     string
		want     int
	}{
		{"operator", "bundle", 0},
		{"team", "bundle", 1},
		{"world", "bundle", 2},
		{"team", "docs", 2},
		{"team", "records", 2},
		{"team", "plans", 3},
		{"operator", "staging", 4},
		{"bogus", "bogus", 5},
	}
	for _, test := range tests {
		if got := PreferenceRank(test.audience, test.role); got != test.want {
			t.Errorf("PreferenceRank(%q, %q) = %d, want %d", test.audience, test.role, got, test.want)
		}
	}
}

func TestReviewedDefault(t *testing.T) {
	tests := []struct {
		audience string
		role     string
		want     bool
	}{
		// A shared bundle holds what passed a promotion gate; the operator bundle is
		// the working layer feeding it, so the pair decides this one.
		{"team", "bundle", true},
		{"world", "bundle", true},
		{"operator", "bundle", false},
		// Committed artifacts are reviewed by their source class.
		{"team", "docs", true},
		{"team", "records", true},
		{"operator", "docs", true},
		// Plans are mutable narratives regardless of audience or issue state.
		{"team", "plans", false},
		{"operator", "plans", false},
		// Awaiting curation is the definition of unreviewed.
		{"operator", "staging", false},
		// Curation is not assumed of a class daim does not recognize.
		{"bogus", "bogus", false},
		{"", "", false},
	}
	for _, test := range tests {
		if got := ReviewedDefault(test.audience, test.role); got != test.want {
			t.Errorf("ReviewedDefault(%q, %q) = %v, want %v", test.audience, test.role, got, test.want)
		}
	}
}

func TestSourceReviewDefaultsAndOverrides(t *testing.T) {
	path := writeConfig(t, `
sources:
  - {name: team-bundle, audience: team, role: bundle, path: /tmp/team-bundle}
  - {name: world-bundle, audience: world, role: bundle, path: /tmp/world-bundle}
  - {name: personal, audience: operator, role: bundle, path: /tmp/personal}
  - {name: docs, audience: team, role: docs, path: /tmp/docs}
  - {name: records, audience: team, role: records, path: /tmp/records}
  - {name: plans, audience: team, role: plans, repo: acme/plans}
  - {name: staging, audience: operator, role: staging, path: /tmp/staging}
  - {name: unreviewed-common, audience: team, role: bundle, path: /tmp/unreviewed-common, reviewed: false}
  - {name: reviewed-personal, audience: operator, role: bundle, path: /tmp/reviewed-personal, reviewed: true}
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, true, false, true, true, false, false, false, true}
	for i, source := range cfg.Sources {
		if got := source.EffectiveReviewed(); got != want[i] {
			t.Errorf("source %q effective reviewed = %v, want %v", source.Name, got, want[i])
		}
		if i < 7 && source.Reviewed != nil {
			t.Errorf("source %q should infer its review default", source.Name)
		}
	}
}

// A "---" separator followed by content would hide those sources and keys from
// validation, so only empty trailing documents are accepted.
func TestConfigurationIsOneYAMLDocument(t *testing.T) {
	const first = "sources:\n  - {name: a, audience: operator, role: docs, path: /tmp}\n"
	for _, test := range []struct {
		name, trailing, want string
	}{
		{"trailing separator", "---\n", ""},
		{"trailing comment", "---\n# notes\n", ""},
		{"second document", "---\nsources:\n  - {name: b, audience: operator, role: docs, path: /tmp}\n", "single YAML document"},
		{"unknown key in a second document", "---\nbogus_key: 1\n", "single YAML document"},
		{"malformed second document", "---\n[unclosed\n", "parse config"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, first+test.trailing))
			if test.want == "" {
				if err != nil || len(cfg.Sources) != 1 {
					t.Fatalf("config = %+v, %v", cfg, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want it to mention %q", err, test.want)
			}
		})
	}
}

// The example configuration belongs to the distribution that ships it, so these
// tests check what every example must satisfy rather than which sources it
// lists. Validation rules themselves are covered by the tests above.

func examplePath() string {
	return filepath.Join("..", "..", "config.example.yaml")
}

func TestExampleConfigIsValid(t *testing.T) {
	cfg, err := Load(examplePath())
	if err != nil {
		t.Fatalf("load example config: %v", err)
	}
	if len(cfg.Sources) == 0 {
		t.Fatal("example config declares no active source")
	}
	checkExplicitReviewOverrides(t, cfg)
}

// Uncommenting the optional examples must yield a valid configuration that
// contains every one of them. Expected names are read from all source items and
// checkout bindings in the file, active or commented, independently of the
// uncommenting rule, so an example that fails to uncomment is reported instead
// of silently dropped.
func TestCommentedExampleSourcesAreValid(t *testing.T) {
	example, err := os.ReadFile(examplePath())
	if err != nil {
		t.Fatal(err)
	}

	sourceItem := regexp.MustCompile(`^\s*(?:#\s*)?- name:\s*(\S+)\s*$`)
	checkoutItem := regexp.MustCompile(`^\s*(?:#\s*)?([A-Za-z0-9_.-]+):\s+(?:~/|/)\S*\s*$`)
	var enabled, sourceNames []string
	checkoutNames := map[string]bool{}
	section := ""
	for _, line := range strings.Split(string(example), "\n") {
		switch line {
		case "checkouts:", "sources:":
			section = line
		}
		if m := checkoutItem.FindStringSubmatch(line); section == "checkouts:" && m != nil {
			checkoutNames[m[1]] = true
		}
		if m := sourceItem.FindStringSubmatch(line); section == "sources:" && m != nil {
			sourceNames = append(sourceNames, m[1])
		}
		checkoutBinding := section == "checkouts:" && strings.HasPrefix(line, "  # ")
		sourceField := section == "sources:" &&
			(strings.HasPrefix(line, "  # - ") || strings.HasPrefix(line, "  #   "))
		if checkoutBinding || sourceField {
			line = strings.Replace(line, "  # ", "  ", 1)
		}
		enabled = append(enabled, line)
	}

	cfg, err := Load(writeConfig(t, strings.Join(enabled, "\n")))
	if err != nil {
		t.Fatalf("load example with optional sources enabled: %v", err)
	}
	for name := range checkoutNames {
		if _, ok := cfg.Checkouts[name]; !ok {
			t.Errorf("checkout %q is missing after uncommenting the examples", name)
		}
	}
	if len(cfg.Checkouts) != len(checkoutNames) {
		t.Errorf("example config has %d checkouts with optional examples enabled, want %d", len(cfg.Checkouts), len(checkoutNames))
	}
	var loaded []string
	for _, source := range cfg.Sources {
		loaded = append(loaded, source.Name)
	}
	if strings.Join(loaded, ",") != strings.Join(sourceNames, ",") {
		t.Errorf("sources after uncommenting the examples = %q, want %q", loaded, sourceNames)
	}
	checkExplicitReviewOverrides(t, cfg)
}

// An example sets reviewed only to show an override, so an explicit value must
// differ from the default that audience and role imply.
func checkExplicitReviewOverrides(t *testing.T, cfg *Config) {
	t.Helper()
	for _, source := range cfg.Sources {
		if source.Reviewed != nil && *source.Reviewed == ReviewedDefault(source.Audience, source.Role) {
			t.Errorf("source %q sets reviewed to its inferred default", source.Name)
		}
	}
}
