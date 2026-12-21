package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/distribution/distributiontest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/source"
)

func TestOptionalToolDocumentationScope(t *testing.T) {
	var scope source.FileScope
	for _, item := range distributiontest.Setup().Suggestions {
		if item.Source.Name == "tools-docs" {
			scope = source.ScopeFor(item.Source)
		}
	}
	for _, name := range []string{"README.md", "deploy/README.md", "inspector/REFERENCE.md", "access/docs/USAGE.md", "connect/docs/TROUBLESHOOTING.md", "some-tool/reference/flags.md"} {
		if !scope.EntryAllowed(name) {
			t.Errorf("tool documentation excluded: %s", name)
		}
	}
	for _, name := range []string{"AGENTS.md", "models/CLAUDE.md", "models/tests/testfiles/models.html.md", "tool/testdata/docs/sample.md", "tool/fixtures/README.md", "tool/main.go", "tool/private.md"} {
		if scope.EntryAllowed(name) {
			t.Errorf("non-documentation entry included: %s", name)
		}
	}
}

// The example configuration and the built-in profile both belong to the
// distribution. Where the example declares a source under the name of a
// default or suggestion, it must read the same scope, so the manual and the
// setup-created declarations of one source agree.
func TestManualExampleMatchesProfileScopes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	data, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var enabled []string
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		if line == "checkouts:" || line == "sources:" {
			section = line
		}
		if section == "checkouts:" && strings.HasPrefix(line, "  # ") ||
			section == "sources:" && (strings.HasPrefix(line, "  # - ") || strings.HasPrefix(line, "  #   ")) {
			line = strings.Replace(line, "  # ", "  ", 1)
		}
		enabled = append(enabled, line)
	}
	cfg, err := config.Parse([]byte(strings.Join(enabled, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	profile := distribution.Embedded().Setup
	known := map[string]config.Source{}
	for _, d := range profile.Defaults {
		known[d.Source.Name] = d.Source
	}
	for _, s := range profile.Suggestions {
		known[s.Source.Name] = s.Source
	}
	for _, sc := range cfg.Sources {
		want, ok := known[sc.Name]
		if !ok {
			continue
		}
		if sc.Audience != want.Audience || sc.Role != want.Role || sc.Subpath != want.Subpath ||
			!slices.Equal(sc.Include, want.Include) || !slices.Equal(sc.Exclude, want.Exclude) {
			t.Errorf("example scope for %s differs from the built-in profile: %+v, %+v", sc.Name, sc, want)
		}
	}
}

func TestOptionalGuidanceDoesNotEnableSources(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
	p := f.plan()
	before := homeTree(t, f.opts.Home)
	var output bytes.Buffer
	p.Print(&output)
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("guidance changed the home directory")
	}
	for _, text := range []string{"Optional recall sources", "github.com/acme/tools", "authenticated gh", "Personal plans, notes, and agent-memory staging", "Configuration examples: " + f.opts.Profile.Guides.OptionalSources} {
		if !strings.Contains(output.String(), text) {
			t.Errorf("missing actionable guidance %q", text)
		}
	}
	for _, text := range []string{"Continue?", "personal-bundle"} {
		if strings.Contains(output.String(), text) {
			t.Errorf("unexpected optional guidance: %q", text)
		}
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	cfg := f.configured()
	if len(cfg.Sources) != 2 || cfg.Sources[0].Name != "product-docs" || cfg.Sources[1].Name != "common" {
		t.Fatalf("suggestions enabled additional sources: %+v", cfg.Sources)
	}
}

// Without a guide of its own, a distribution's suggestions point to the
// generic source guide, and a distribution without suggestions prints none.
func TestOptionalGuidanceFallsBackToSourceGuide(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.Profile.Guides.OptionalSources = ""
	var output bytes.Buffer
	f.plan().Print(&output)
	if !strings.Contains(output.String(), "Configuration examples: "+sourcesGuide+"\n") {
		t.Errorf("guidance without a distribution guide = %s", output.String())
	}
	f.opts.Profile.Suggestions = nil
	output.Reset()
	f.plan().Print(&output)
	if strings.Contains(output.String(), "Optional recall sources") {
		t.Errorf("guidance without suggestions = %s", output.String())
	}
}
