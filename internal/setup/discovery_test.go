package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/source"
)

func newDiscoveryTester(t *testing.T) *tester {
	t.Helper()
	f := newTester(t)
	t.Setenv("PATH", filepath.Dir(f.opts.Executable)+string(os.PathListSeparator)+f.systemPath)
	t.Setenv("HOME", f.opts.Home)
	f.opts.ConfigPath = filepath.Join(f.opts.Home, ".config", "daim", "config.yaml")
	return f
}

func (f *tester) git(args ...string) {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func (f *tester) repositoryCheckout(root, origin string) string {
	f.t.Helper()
	f.git("init", "-q", "--initial-branch=main", root)
	f.git("-C", root, "config", "remote.origin.url", origin)
	if remoteRepository(origin) == "github.com/acme/product" {
		f.write(filepath.Join(root, "docs", "guide.md"), "# Product guide\n")
		f.write(filepath.Join(root, "outside.md"), "# Outside the documentation\n")
	} else {
		f.write(filepath.Join(root, "knowledge.md"), "# Shared knowledge\n")
		f.write(filepath.Join(root, "README.md"), "# Installation instructions\n")
		f.write(filepath.Join(root, "index.md"), "# Bundle contract\n")
		f.write(filepath.Join(root, "routing-taxonomy.md"), "# Routing\n")
		f.write(filepath.Join(root, "daim.yaml"), "entry_types: [gotcha]\n")
	}
	return root
}

func (f *tester) configured() *config.Config {
	f.t.Helper()
	cfg, err := config.Load(f.opts.ConfigPath)
	if err != nil {
		f.t.Fatal(err)
	}
	return cfg
}

func TestRemoteRepositoryMatchesExactIdentity(t *testing.T) {
	for _, remote := range []string{
		"https://github.com/acme/product.git", "https://github.com/acme/product/",
		"git@github.com:acme/product.git", "GIT@GitHub.COM:acme/product.git", "ssh://git@github.com/acme/product.git",
		"https://GitHub.com/Acme/Product", "https://github.com/acme/team-bundle.git",
	} {
		want := "github.com/acme/product"
		if strings.Contains(remote, "team-bundle") {
			want = "github.com/acme/team-bundle"
		}
		if got := remoteRepository(remote); got != want {
			t.Errorf("%q = %q; want %q", remote, got, want)
		}
	}
	for _, remote := range []string{
		"https://github.com.evil.test/acme/product", "https://other.test/acme/product",
		"https://github.com:8443/acme/product", "https://github.com/acme/product/extra",
		"https://github.com/acme/product?ref=main", "https://github.com/acme/product#main",
		"file:///acme/product", "http://github.com/acme/product", "/local/product", "product",
		"git@github.com:acme/product\nhttps://github.com/acme/product",
	} {
		if got := remoteRepository(remote); got != "" {
			t.Errorf("unrecognized origin %q = %q", remote, got)
		}
	}
}

func TestDiscoveryInitializesBothLocalDefaults(t *testing.T) {
	f := newDiscoveryTester(t)
	product := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "acme", "product"), "git@github.com:acme/product.git")
	common := f.repositoryCheckout(filepath.Join(f.opts.Home, "src", "team-bundle"), "https://github.com/acme/team-bundle.git")
	before := homeTree(t, f.opts.Home)
	p := f.plan()
	if p.RequiresConfirmation() || p.configuration.Create == nil {
		t.Fatal("initial configuration should be additive")
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("preview wrote personal files")
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	cfg := f.configured()
	if !reflect.DeepEqual(cfg.Checkouts, map[string]string{"product": product, "common": common}) || len(cfg.Sources) != 2 {
		t.Fatalf("initial configuration = %+v", cfg)
	}
	providers, err := source.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]string{{"product-docs:guide.md"}, {"common:knowledge.md", "common:routing-taxonomy.md"}} {
		entries, err := providers[i].Scan()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range entries {
			ids = append(ids, e.ID)
		}
		slices.Sort(ids)
		if !reflect.DeepEqual(ids, want) || !source.ViewOf(providers[i]).Editable() {
			t.Fatalf("source %s entries = %v; want %v", providers[i].Name(), ids, want)
		}
	}
	data, _ := os.ReadFile(f.opts.ConfigPath)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "extra-product"), "https://github.com/acme/product")
	f.apply()
	got, _ := os.ReadFile(f.opts.ConfigPath)
	if string(got) != string(data) {
		t.Fatal("rerun rewrote configuration")
	}
	f.opts.Prefix, f.opts.Remove = "", true
	f.apply()
	got, _ = os.ReadFile(f.opts.ConfigPath)
	if string(got) != string(data) {
		t.Fatal("removal changed configuration")
	}
}

func TestDiscoverySearchLocations(t *testing.T) {
	for _, location := range []string{"current", "sibling", "organization", "search-root", "binding",
		"dev", "code", "projects", "repos", "workspace", "Developer", "IdeaProjects", "MyGiTRepos", "GIT"} {
		t.Run(location, func(t *testing.T) {
			f := newDiscoveryTester(t)
			root := filepath.Join(f.base, "elsewhere", "product")
			switch location {
			case "organization":
				root = filepath.Join(f.opts.Home, "work", "org", "product")
			case "current", "sibling":
				f.repositoryCheckout(filepath.Join(f.base, "siblings", "work"), "https://github.com/gjoranv/daim")
				root = filepath.Join(f.base, "siblings", "product")
				f.opts.WorkingDir = filepath.Join(f.base, "siblings", "work")
			case "search-root":
				f.opts.SearchRoots = []string{filepath.Join(f.base, "elsewhere")}
			case "binding":
				f.opts.Bindings = map[string]string{"product": root}
			default:
				root = filepath.Join(f.opts.Home, location, "org", "product")
			}
			f.repositoryCheckout(root, "ssh://git@github.com/acme/product.git")
			if location == "current" {
				f.opts.WorkingDir = filepath.Join(root, "docs")
			}
			f.apply()
			if got := f.configured().Checkouts["product"]; got != root {
				t.Fatalf("selected %q; want %q", got, root)
			}
		})
	}
}

func TestDiscoveryAmbiguityAndExplicitBindings(t *testing.T) {
	f := newDiscoveryTester(t)
	a := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "one"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "src", "two"), "git@github.com:acme/product.git")
	common := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
	p := f.plan()
	if p.configuration.Create != nil || p.configuration.Err == nil || !strings.Contains(strings.Join(p.Warnings, "\n"), "ambiguous checkouts") {
		t.Fatalf("ambiguous selection = %+v, %v", p.configuration, p.Warnings)
	}
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "--bind-checkout product=PATH") {
		t.Fatalf("ambiguous selection did not fail with binding advice: %v", err)
	}
	f.requireCommittedActivation()
	if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatal("ambiguous selection created partial configuration")
	}
	f.opts.Bindings = map[string]string{"product": a}
	f.apply()
	cfg := f.configured()
	if len(cfg.Sources) != 2 || cfg.Checkouts["product"] != a || cfg.Checkouts["common"] != common {
		t.Fatalf("binding did not resolve and configure both defaults: %+v", cfg)
	}
}

func TestDiscoverySearchRootResolvesSymlinkBeforeParent(t *testing.T) {
	f := newDiscoveryTester(t)
	want := f.repositoryCheckout(filepath.Join(f.base, "outside", "product"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "product"), "https://github.com/acme/product")
	if err := os.Mkdir(filepath.Join(f.base, "outside", "child"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.base, "outside", "child"), filepath.Join(f.opts.Home, "alias")); err != nil {
		t.Fatal(err)
	}
	f.opts.SearchRoots = []string{f.opts.Home + "/alias/.."}
	f.apply()
	if got := f.configured().Checkouts["product"]; got != want {
		t.Fatalf("search selected %q; want %q", got, want)
	}
}

func TestExplicitBindingCanOverrideRepositoryRecognition(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	selected := f.repositoryCheckout(filepath.Join(f.base, "selected"), "https://github.com/acme/product")
	f.git("-C", selected, "config", "remote.origin.url", "https://github.com/other/product")
	f.opts.Bindings = map[string]string{"product": selected}
	p := f.apply()
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "explicit binding overrides") || f.configured().Checkouts["product"] != selected {
		t.Fatal("explicit checkout was not selected with an override warning")
	}
}

func TestDiscoveryAliasesCyclesAndWorktrees(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	for alias, target := range map[string]string{"alias": root, "cycle": filepath.Join(f.opts.Home, "git")} {
		if err := os.Symlink(target, filepath.Join(f.opts.Home, "git", alias)); err != nil {
			t.Fatal(err)
		}
	}
	if p := f.plan(); p.configuration.Create == nil {
		t.Fatalf("aliases were ambiguous: %v", p.Warnings)
	}
	f.git("-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-q", "--allow-empty", "-m", "Fixture")
	worktree := filepath.Join(f.opts.Home, "src", "product-worktree")
	f.git("-C", root, "worktree", "add", "--detach", worktree)
	f.write(filepath.Join(worktree, "docs", "guide.md"), "# Worktree guide\n")
	p := f.plan()
	if plannedSource(p, "product-docs") != nil || !strings.Contains(strings.Join(p.Warnings, "\n"), "ambiguous") {
		t.Fatal("distinct worktrees must require a binding")
	}
	f.opts.Bindings = map[string]string{"product": worktree}
	f.apply()
	if f.configured().Checkouts["product"] != worktree {
		t.Fatal("worktree binding was not retained")
	}
}

func TestDiscoveryRejectsRedirectedOrUnreadableScope(t *testing.T) {
	for _, failure := range []string{"missing", "unreadable", "redirect", "file-link"} {
		t.Run(failure, func(t *testing.T) {
			f := newDiscoveryTester(t)
			product := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
			docs := filepath.Join(product, "docs")
			switch failure {
			case "missing":
				if err := os.RemoveAll(docs); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if err := os.Chmod(docs, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(docs, 0755) })
			case "redirect":
				if err := os.Rename(docs, filepath.Join(product, "elsewhere")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("elsewhere", docs); err != nil {
					t.Fatal(err)
				}
			case "file-link":
				if err := os.Symlink("../outside.md", filepath.Join(docs, "leak.md")); err != nil {
					t.Fatal(err)
				}
			}
			f.apply()
			cfg := f.configured()
			if len(cfg.Sources) != 1 || cfg.Sources[0].Name != "common" {
				t.Fatalf("rejected scope configured: %+v", cfg.Sources)
			}
		})
	}
}

func TestDiscoveryIsBoundedAndRequiresApprovedRemote(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "org", "too", "deep"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "src", "product"), "https://github.com/other/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "work", "images"), "https://github.com/acme/images")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "work", "templates"), "https://github.com/acme/templates")
	f.apply()
	if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("out-of-bounds or wrong origin created configuration")
	}
}

func TestDiscoveryDoesNotUseInheritedGitLocation(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	wrong := f.repositoryCheckout(filepath.Join(f.base, "other"), "https://github.com/other/product")
	t.Setenv("GIT_DIR", filepath.Join(wrong, ".git"))
	t.Setenv("GIT_WORK_TREE", wrong)
	f.apply()
	if f.configured().Checkouts["product"] != root {
		t.Fatal("inherited Git location changed discovery")
	}
}

func TestDiscoveryDirectoryBudget(t *testing.T) {
	f := newDiscoveryTester(t)
	root := filepath.Join(f.base, "search")
	f.repositoryCheckout(filepath.Join(root, "product"), "https://github.com/acme/product")
	d := &discovery{}
	budget := 1
	d.search(root, 2, &budget)
	if len(d.candidates) != 0 || budget != 0 {
		t.Fatal("search exceeded its directory budget")
	}
}

func TestDiscoveryAliasesDoNotSpendDirectoryBudget(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.base, "product"), "https://github.com/acme/product")
	alias := filepath.Join(f.base, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	d := &discovery{}
	budget := 2
	d.search(root, 0, &budget)
	d.search(alias, 0, &budget)
	d.search(root, 2, &budget)
	if budget != 1 || len(d.candidates) != 1 {
		t.Fatalf("alias spent budget: %d, %d candidates", budget, len(d.candidates))
	}
}

func TestDiscoveryBudgetStopsFilesystemProbes(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d"} {
		if err := os.Mkdir(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, limit := range []int{0, 1, 2} {
		d := &discovery{}
		remaining, probes := limit, 0
		stat := func(name string) (os.FileInfo, error) {
			probes++
			return os.Stat(name)
		}
		d.searchWithStat(root, 2, &remaining, stat)
		if probes != limit || remaining != 0 {
			t.Fatalf("budget %d performed %d probes with %d remaining", limit, probes, remaining)
		}
		d.searchWithStat(root, 2, &remaining, stat)
		if probes != limit {
			t.Fatalf("exhausted budget performed additional probes: %d", probes)
		}
	}
}

func TestAutomaticDiscoveryIgnoresPushOnlyRemote(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.git("-C", root, "config", "remote.origin.url", "https://github.com/contributor/product")
	f.git("-C", root, "config", "remote.upstream.pushurl", "https://github.com/acme/product")
	p := f.apply()
	if p.configuration.Create != nil {
		t.Fatal("push-only remote authorized automatic discovery")
	}
}

func TestExplicitBindingWarningRedactsCredentials(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.base, "product"), "https://github.com/acme/product")
	f.git("-C", root, "config", "remote.origin.url", "https://fixture-user:fixture-password@github.com/other/product")
	f.opts.Bindings = map[string]string{"product": root}
	p := f.plan()
	warnings := strings.Join(p.Warnings, "\n")
	if !strings.Contains(warnings, "origin=https://github.com/other/product") || strings.Contains(warnings, "fixture-user") || strings.Contains(warnings, "fixture-password") {
		t.Fatalf("unsafe remote warning: %s", warnings)
	}
}

// A default declared in the owner/name shorthand recognizes its local checkout
// as a host-qualified one does, both when planning and when revalidating the
// selection before publication.
func TestDiscoveryRecognizesShorthandDefaults(t *testing.T) {
	f := newDiscoveryTester(t)
	for i := range f.opts.Profile.Defaults {
		sc := &f.opts.Profile.Defaults[i].Source
		sc.Repo = strings.TrimPrefix(sc.Repo, "github.com/")
	}
	product := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	common := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "git@github.com:Acme/Team-Bundle.git")
	p := f.plan()
	if len(p.MissingCheckoutSources()) != 0 || plannedSource(p, "product-docs").Source.CheckoutRoot != product ||
		plannedSource(p, "common").Source.CheckoutRoot != common {
		t.Fatalf("shorthand defaults did not select their checkouts: %+v", p.configuration.Create)
	}
	f.applyPlan(p)
	cfg := f.configured()
	if cfg.Checkouts["product"] != product || cfg.Checkouts["common"] != common {
		t.Fatalf("published checkouts = %v", cfg.Checkouts)
	}
}
