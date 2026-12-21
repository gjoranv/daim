package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/distribution/distributiontest"
	"github.com/gjoranv/daim/internal/source"
)

func TestDiscoveryExcludesHomeThroughRootsAndSiblings(t *testing.T) {
	for _, mode := range []string{"explicit", "named-alias", "nested-alias", "checkout-sibling"} {
		t.Run(mode, func(t *testing.T) {
			f := newDiscoveryTester(t)
			product := f.repositoryCheckout(filepath.Join(f.opts.Home, "unrelated-product"), "https://github.com/acme/product")
			switch mode {
			case "explicit":
				f.opts.SearchRoots = []string{f.opts.Home}
			case "named-alias":
				if err := os.Symlink(f.opts.Home, filepath.Join(f.opts.Home, "MyGitHome")); err != nil {
					t.Fatal(err)
				}
			case "nested-alias":
				if err := os.Mkdir(filepath.Join(f.opts.Home, "dev"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(f.opts.Home, filepath.Join(f.opts.Home, "dev", "alias")); err != nil {
					t.Fatal(err)
				}
			case "checkout-sibling":
				f.opts.WorkingDir = f.repositoryCheckout(filepath.Join(f.opts.Home, "current"), "https://github.com/other/current")
			}
			d := discoverCheckouts(f.opts)
			choice, err := d.selectSource(distributiontest.Setup().Defaults[0], "")
			if err != nil || choice.root != "" || !strings.Contains(strings.Join(d.notes, " "), "home") {
				t.Fatalf("home traversal was not excluded: %+v, %v, %v", choice, err, d.notes)
			}
			if strings.Contains(d.searchedLocations(), product) {
				t.Fatal("unrelated home checkout became a search root")
			}
		})
	}
}

func TestDiscoveryHomeGuardStopsChildProbes(t *testing.T) {
	home := t.TempDir()
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "unrelated"), 0755); err != nil {
		t.Fatal(err)
	}
	d := &discovery{excludedRoots: []os.FileInfo{info}}
	remaining, probes := 512, 0
	d.searchWithStat(home, 2, &remaining, func(name string) (os.FileInfo, error) {
		probes++
		if name != home {
			t.Fatalf("probed an unrelated home child: %s", name)
		}
		return os.Stat(name)
	})
	if probes != 1 || remaining != 512 || len(d.visited) != 0 {
		t.Fatalf("home guard traversed or spent budget: %d probes, %d remaining", probes, remaining)
	}
}

func TestDiscoveryIgnoresHiddenHomeEntries(t *testing.T) {
	f := newDiscoveryTester(t)
	outside := f.repositoryCheckout(filepath.Join(f.base, "outside-product"), "https://github.com/acme/product")
	for _, name := range []string{".github", ".gitkraken"} {
		if err := os.Symlink(outside, filepath.Join(f.opts.Home, name)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 513 {
		if err := os.MkdirAll(filepath.Join(f.opts.Home, ".git", fmt.Sprintf("object-%03d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	d := discoverCheckouts(f.opts)
	if len(d.candidates) != 0 || len(d.visited) != 0 || len(d.roots) != 0 || d.incomplete {
		t.Fatalf("hidden home entries were searched: %d candidates, %d directories, %v", len(d.candidates), len(d.visited), d.notes)
	}
}

func TestDiscoveryExcludesAncestorsOfHome(t *testing.T) {
	for _, mode := range []string{"parent", "root", "alias", "home-checkout"} {
		t.Run(mode, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.base, "other-user"), "https://github.com/acme/product")
			switch mode {
			case "parent":
				f.opts.SearchRoots = []string{f.base}
			case "root":
				f.opts.SearchRoots = []string{string(filepath.Separator)}
			case "alias":
				if err := os.Symlink(f.base, filepath.Join(f.opts.Home, "MyGitParent")); err != nil {
					t.Fatal(err)
				}
			case "home-checkout":
				f.repositoryCheckout(f.opts.Home, "https://github.com/other/dotfiles")
				f.opts.WorkingDir = filepath.Join(f.opts.Home, "inside")
				if err := os.Mkdir(f.opts.WorkingDir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			d := discoverCheckouts(f.opts)
			choice, err := d.selectSource(distributiontest.Setup().Defaults[0], "")
			notes := strings.Join(d.notes, " ")
			if err != nil || choice.root != "" || len(d.roots) != 0 || !strings.Contains(notes, "ancestors") || strings.Contains(notes, "choose a narrower") {
				t.Fatalf("home ancestor search was not excluded neutrally: %+v, %v, %v", choice, err, d.notes)
			}
		})
	}
}

func TestLocationInputAcceptsCheckoutSubdirectories(t *testing.T) {
	f := newDiscoveryTester(t)
	product := f.repositoryCheckout(filepath.Join(f.opts.Home, "custom", "product"), "https://github.com/acme/product")
	p := f.plan()
	next, err := p.SearchCheckoutLocation("product-docs", filepath.Join(product, "docs"))
	if err != nil || plannedSource(next, "product-docs").Source.CheckoutRoot != product {
		t.Fatalf("checkout subdirectory was not recognized: %v", err)
	}
	if _, err := p.SearchCheckoutLocation("product-docs", f.base); err == nil || !strings.Contains(err.Error(), "ancestors") {
		t.Fatalf("home ancestor location was accepted: %v", err)
	}
}

func TestLocationInputDoesNotBroadenSearchToHomeCheckout(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(f.opts.Home, "https://github.com/other/dotfiles")
	search := filepath.Join(f.opts.Home, "custom")
	product := f.repositoryCheckout(filepath.Join(search, "product"), "https://github.com/acme/product")
	p := f.plan()
	next, err := p.SearchCheckoutLocation("product-docs", search)
	if err != nil || plannedSource(next, "product-docs").Source.CheckoutRoot != product {
		t.Fatalf("narrow search inside a home checkout was lost: %v", err)
	}
}

func TestLocationInputSearchesOnlyTheAdditionalRoot(t *testing.T) {
	f := newDiscoveryTester(t)
	product := f.repositoryCheckout(filepath.Join(f.opts.Home, "dev", "product"), "https://github.com/acme/product")
	common := f.repositoryCheckout(filepath.Join(f.base, "new-common"), "https://github.com/acme/team-bundle")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := filepath.Join(f.base, "record-bin"), filepath.Join(f.base, "git-commands.txt")
	f.write(filepath.Join(bin, "git"), fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %s\nexec %s \"$@\"\n", shellQuote(log), shellQuote(git)))
	if err := os.Chmod(filepath.Join(bin, "git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+f.systemPath)
	p := f.plan()
	before := len(p.configuration.discovery.visited)
	if err := os.WriteFile(log, nil, 0600); err != nil {
		t.Fatal(err)
	}
	next, err := p.SearchCheckoutLocation("common", common)
	if err != nil || plannedSource(next, "common").Source.CheckoutRoot != common {
		t.Fatalf("additional location was not selected: %v", err)
	}
	commands, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(commands), product) || strings.Contains(string(commands), f.opts.WorkingDir) {
		t.Fatalf("an answer repeated automatic Git probes: %s", commands)
	}
	if len(p.configuration.discovery.visited) != before || !plannedSource(p, "common").Source.IsRepositoryFiles() {
		t.Fatal("location selection mutated the original proposal")
	}
}

func TestDiscoveryKeepsCurrentCheckoutDirectlyUnderHome(t *testing.T) {
	f := newDiscoveryTester(t)
	want := f.repositoryCheckout(filepath.Join(f.opts.Home, "product"), "https://github.com/acme/product")
	f.opts.WorkingDir = filepath.Join(want, "docs")
	d := discoverCheckouts(f.opts)
	choice, err := d.selectSource(distributiontest.Setup().Defaults[0], "")
	if err != nil || choice.root != want || len(d.roots) != 0 {
		t.Fatalf("current checkout was lost or home searched: %+v, %v, %v", choice, err, d.roots)
	}
}

func TestDiscoveryReportsActualRootsAndIncompleteSearch(t *testing.T) {
	f := newDiscoveryTester(t)
	root := filepath.Join(f.opts.Home, "dev")
	for i := range 512 {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("directory-%03d", i)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	f.repositoryCheckout(filepath.Join(root, "z-product"), "https://github.com/acme/product")
	d := discoverCheckouts(f.opts)
	choice, err := d.selectSource(distributiontest.Setup().Defaults[0], "")
	if err != nil || choice.root != "" || len(d.visited) != 512 || !d.incomplete {
		t.Fatalf("directory limit did not constrain discovery: %+v, %v, %d, %v", choice, err, len(d.visited), d.notes)
	}
	if !strings.Contains(choice.note, "searched roots: "+root) || !strings.Contains(choice.note, "search incomplete") || strings.Contains(choice.note, filepath.Join(f.opts.Home, "src")) {
		t.Fatalf("missed-source note misstates searched roots: %s", choice.note)
	}
	if !strings.Contains(strings.Join(d.notes, " "), "512-directory limit") {
		t.Fatalf("missing budget diagnostic: %v", d.notes)
	}
}

func TestDiscoveryDisclosesUnreadableSearchRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to be enforced")
	}
	f := newDiscoveryTester(t)
	root := filepath.Join(f.opts.Home, "dev")
	if err := os.Mkdir(root, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0755) })
	p := f.plan()
	if !strings.Contains(p.CheckoutSearchSummary(), "search incomplete") || !strings.Contains(p.CheckoutSearchSummary(), "cannot search "+root) {
		t.Fatalf("unreadable root was hidden: %s", p.CheckoutSearchSummary())
	}
}

func TestNewDiscoveryRootsKeepRemoteDepthAndAliasRules(t *testing.T) {
	f := newDiscoveryTester(t)
	want := f.repositoryCheckout(filepath.Join(f.opts.Home, "dev", "org", "product"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "projects", "too", "deep", "product"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "code", "product"), "https://github.com/other/product")
	if err := os.Symlink(filepath.Join(f.opts.Home, "dev"), filepath.Join(f.opts.Home, "MyGitAlias")); err != nil {
		t.Fatal(err)
	}
	d := discoverCheckouts(f.opts)
	choice, err := d.selectSource(distributiontest.Setup().Defaults[0], "")
	if err != nil || choice.root != want {
		t.Fatalf("new roots changed identity, depth, or alias rules: %+v, %v", choice, err)
	}
	f.repositoryCheckout(filepath.Join(f.opts.Home, "repos", "product"), "https://github.com/acme/product")
	_, err = discoverCheckouts(f.opts).selectSource(distributiontest.Setup().Defaults[0], "")
	if !errors.Is(err, errAmbiguousCheckouts) {
		t.Fatalf("distinct roots did not remain ambiguous: %v", err)
	}
}

func TestLocationInputUsesRemoteRecognitionWithoutWrites(t *testing.T) {
	f := newDiscoveryTester(t)
	root := filepath.Join(f.base, "unlisted")
	product := f.repositoryCheckout(filepath.Join(root, "product"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(root, "common"), "https://github.com/acme/team-bundle")
	p := f.plan()
	before := homeTree(t, f.opts.Home)
	next, err := p.SearchCheckoutLocation("product-docs", root)
	if err != nil || len(next.MissingCheckoutSources()) != 0 || plannedSource(next, "product-docs").Source.CheckoutRoot != product {
		t.Fatalf("supplied search location = %+v, %v", next, err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("location input wrote personal state")
	}
	f.git("-C", product, "config", "remote.origin.url", "https://github.com/other/product")
	if _, err := p.SearchCheckoutLocation("product-docs", root); err == nil || !strings.Contains(err.Error(), "no usable product-docs checkout") {
		t.Fatalf("location input overrode remote recognition: %v", err)
	}
}

func TestCachedBundleGuidancePreservesConfigurationAndLocalChoice(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.ConfigPath = filepath.Join(f.opts.Home, "chosen sources.yaml")
	data := "sources:\n  - name: common\n    audience: team\n    role: bundle\n    repo: acme/team-bundle\n    content: files\n    exclude: [README.md]\n"
	f.write(f.opts.ConfigPath, data)
	p := f.plan()
	var out bytes.Buffer
	p.Print(&out)
	if !strings.Contains(out.String(), "clone acme/team-bundle") || !strings.Contains(out.String(), f.opts.ConfigPath) || !strings.Contains(out.String(), "#make-a-cached-bundle-editable") || strings.Contains(out.String(), "--bind-checkout") {
		t.Fatalf("cached-bundle guidance is not actionable: %s", out.String())
	}
	f.applyPlan(p)
	if got, _ := os.ReadFile(f.opts.ConfigPath); string(got) != data {
		t.Fatal("guidance rewrote configuration")
	}
	root := f.repositoryCheckout(filepath.Join(f.base, "common"), "https://github.com/acme/team-bundle")
	guide, err := os.ReadFile("../../docs/sources.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(guide), "### Make a cached bundle editable\n")
	if !ok {
		t.Fatal("cached-bundle guidance has no source-guide procedure")
	}
	_, declaration, ok := strings.Cut(section, "```yaml\n")
	if !ok {
		t.Fatal("source-guide procedure has no local declaration")
	}
	declaration, _, ok = strings.Cut(declaration, "```")
	if !ok {
		t.Fatal("source-guide declaration is unfinished")
	}
	f.write(f.opts.ConfigPath, strings.ReplaceAll(declaration, "/path/to/your-common-bundle", root))
	cfg := f.configured()
	if cfg.Sources[0].Name != "common" || !reflect.DeepEqual(cfg.Sources[0].Exclude, []string{"README.md"}) {
		t.Fatalf("manual checkout declaration lost names or filters: %+v", cfg.Sources)
	}
	providers, err := source.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := providers[0].Scan()
	if err != nil || len(entries) == 0 || !source.ViewOf(providers[0]).Editable() {
		t.Fatalf("local common declaration is unusable: %v", err)
	}
	out.Reset()
	f.plan().Print(&out)
	if strings.Contains(out.String(), "clone acme/team-bundle") {
		t.Fatal("an editable checkout still received cached-source guidance")
	}
}

// A distribution can route the cached-bundle guidance to its own procedure.
func TestCachedBundleGuidanceUsesTheDistributionGuide(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.Profile.Guides.EditableBundle = "https://example.com/daim/editable-bundles"
	f.write(f.opts.ConfigPath, "sources:\n  - {name: common, audience: team, role: bundle, repo: acme/team-bundle, content: files, exclude: [README.md]}\n")
	var out bytes.Buffer
	f.plan().Print(&out)
	if !strings.Contains(out.String(), "Instructions: https://example.com/daim/editable-bundles\n") {
		t.Fatalf("guidance ignored the distribution guide: %s", out.String())
	}
}
