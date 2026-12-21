package source

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

// A reader pins the generation published when it was built, so a later
// publication does not change what one command reads.
func TestIssueReaderKeepsItsPinnedGeneration(t *testing.T) {
	cacheDir := t.TempDir()
	sc := config.Source{Name: "issues", Repo: "github.com/acme/notes", State: "all"}
	cachetest.Publish(t, cacheDir, sc, map[string]string{"54.json": sampleIssue})
	s := newPlanSource(sc, cacheDir)
	pinned := ViewOf(s).ReadPath
	cachetest.Publish(t, cacheDir, sc, nil)
	entries, err := s.Scan()
	if err != nil || len(entries) != 2 || ViewOf(s).ReadPath != pinned {
		t.Fatalf("reader followed a later publication: %+v, %v", entries, err)
	}
}

func TestIssueOwnershipPrefersExactConfiguredPrefix(t *testing.T) {
	cfg := &config.Config{CacheDir: t.TempDir(), Sources: []config.Source{
		{Name: "short", Repo: "acme/notes"},
		{Name: "qualified", Repo: "github.com/acme/notes"},
		{Name: "enterprise", Repo: "github.acme.test/acme/notes"},
	}}
	providers, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i, sc := range cfg.Sources {
		for j, provider := range providers {
			if provider.Owns(sc.Repo+"#54/body") != (i == j) {
				t.Errorf("source %s ownership of %s was not exact", provider.Name(), sc.Repo)
			}
		}
	}
}

func TestEnterpriseIssueCacheAndIDsKeepConfiguredSpelling(t *testing.T) {
	cacheDir := t.TempDir()
	repo := "GitHub.acme.test/acme/notes"
	enterprise := config.Source{Name: "enterprise", Repo: repo}
	cachetest.Publish(t, cacheDir, enterprise, map[string]string{"54.json": sampleIssue})
	s := newPlanSource(enterprise, cacheDir)
	entries, err := s.Scan()
	if err != nil || len(entries) != 2 || entries[0].ID != repo+"#54/body" {
		t.Fatalf("Enterprise mirror changed: %+v, %v", entries, err)
	}
	if s.Owns("acme/notes#54/body") || s.Owns("github.com/acme/notes#54/body") {
		t.Fatal("Enterprise source adopted a public GitHub ID")
	}
	// Reusing the name for the public repository does not reuse the cache.
	public := newPlanSource(config.Source{Name: "enterprise", Repo: "acme/notes"}, cacheDir)
	if got, err := public.Scan(); AvailabilityStatus(err) != "missing" {
		t.Fatalf("public source read Enterprise cache: %+v, %v", got, err)
	}
}

// Respelling a public GitHub repository keeps its cache usable, and IDs keep
// the configured spelling while both spellings resolve.
func TestRepositoryAliasesKeepIssueIDsAndCachesReadable(t *testing.T) {
	for _, configured := range []string{"acme/notes", "github.com/acme/notes"} {
		for _, synced := range []string{"acme/notes", "github.com/acme/notes"} {
			t.Run(configured+"/"+synced, func(t *testing.T) {
				cacheDir := t.TempDir()
				cachetest.Publish(t, cacheDir, config.Source{Name: "issues", Repo: synced}, map[string]string{"54.json": sampleIssue})
				s := newPlanSource(config.Source{Name: "issues", Repo: configured}, cacheDir)
				entries, err := s.Scan()
				if err != nil || len(entries) != 2 || entries[0].ID != configured+"#54/body" {
					t.Fatalf("legacy mirror or prefix changed: %+v, %v", entries, err)
				}
				for _, prefix := range []string{"acme/notes", "github.com/acme/notes"} {
					got, ok, err := s.Get(prefix + "#54/body")
					if err != nil || !ok || got.ID != configured+"#54/body" {
						t.Fatalf("historical reference %s: %+v, %v, %v", prefix, got, ok, err)
					}
				}
			})
		}
	}
}

func TestIssueIDExpansionIgnoresCachedFilesFromSameRepository(t *testing.T) {
	cfg := &config.Config{CacheDir: t.TempDir(), Sources: []config.Source{
		{Name: "issues", Repo: "acme/notes"},
		{Name: "files", Repo: "github.com/acme/notes", Content: "files"},
	}}
	if got := ExpandID(cfg, "notes#54/body"); got != "acme/notes#54/body" {
		t.Fatalf("cached files made the issue ID ambiguous: %s", got)
	}
	providers, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	files := providers[1]
	if files.Owns("acme/notes#54/body") || !files.Owns("files:entry.md") {
		t.Fatal("cached files adopted issue identity")
	}
	if view := ViewOf(files); view.Backend != RepositoryBackend || view.Editable() || view.ReadPath != "" {
		t.Fatalf("unsynchronized cached view = %+v", view)
	}
	if _, err := files.Scan(); AvailabilityStatus(err) != "missing" || !strings.Contains(err.Error(), "run daim sync") {
		t.Fatalf("unsynchronized cached files = %v", err)
	}
}

// A checkout and a snapshot of the same scope expose the same entries: the
// snapshot holds the scope's files relative to its root, so IDs, content, and
// project labels match, while only the checkout is editable.
func TestCachedFilesMatchALocalCheckoutOfTheSameScope(t *testing.T) {
	files := map[string]string{
		"entry.md":         "# Scoped entry\n\nThe same content.\n",
		"nested/deeper.md": "---\ntype: gotcha\ntitle: Nested\n---\nBody.\n",
		"index.md":         "# Structural\n",
		"README.md":        "excluded\n",
	}
	checkout := filepath.Join(t.TempDir(), "product")
	for rel, content := range files {
		writeFile(t, filepath.Join(checkout, "docs"), rel, content)
	}
	declaration := config.Source{Name: "product-docs", Audience: "team", Role: "docs", Subpath: "docs",
		Include: []string{"*.md"}, Exclude: []string{"README.md"}}
	local := declaration
	local.Path, local.Checkout, local.CheckoutRoot = filepath.Join(checkout, "docs"), "product", checkout
	cached := declaration
	cached.Repo, cached.Content = "github.com/acme/product", "files"
	cacheDir := t.TempDir()
	snapshot := map[string]string{}
	for rel, content := range files {
		if rel != "README.md" {
			snapshot[rel] = content
		}
	}
	cachetest.Publish(t, cacheDir, cached, snapshot)

	var previous []entry.Entry
	for _, sc := range []config.Source{local, cached} {
		providers, err := Build(&config.Config{CacheDir: cacheDir, Sources: []config.Source{sc}})
		if err != nil {
			t.Fatal(err)
		}
		entries, err := providers[0].Scan()
		if err != nil || len(entries) != 2 {
			t.Fatalf("%s entries = %+v, %v", ViewOf(providers[0]).Backend, entries, err)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
		if previous != nil {
			for i := range entries {
				got, want := entries[i], previous[i]
				if got.ID != want.ID || got.Title != want.Title || got.Body != want.Body || got.Project != want.Project || got.Type != want.Type {
					t.Fatalf("snapshot entry %+v differs from checkout entry %+v", got, want)
				}
			}
		}
		previous = entries
		view := ViewOf(providers[0])
		if view.Editable() == sc.IsRepositoryFiles() || view.ReadPath == "" {
			t.Fatalf("view = %+v", view)
		}
		if sc.IsRepositoryFiles() && view.RefreshedAt == nil {
			t.Fatalf("snapshot view lacks its refresh time: %+v", view)
		}
	}
	if previous[0].ID != "product-docs:entry.md" || previous[0].Project != "docs" {
		t.Fatalf("IDs or project label changed: %+v", previous[0])
	}
}

// A repository-root snapshot is labelled with the repository name, as a
// checkout of that repository is.
func TestRepositoryRootSnapshotIsLabelledByRepository(t *testing.T) {
	sc := config.Source{Name: "common", Audience: "team", Role: "bundle", Repo: "github.com/acme/common-bundle", Content: "files"}
	cacheDir := t.TempDir()
	cachetest.Publish(t, cacheDir, sc, map[string]string{"net/tls.md": "# TLS\n", "routing-taxonomy.md": "# Routing\n"})
	providers, err := Build(&config.Config{CacheDir: cacheDir, Sources: []config.Source{sc}})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := providers[0].Scan()
	if err != nil || len(entries) != 2 || entries[0].Project != "common-bundle" {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
}

func TestScopeDistinguishesReadableContractsFromEntries(t *testing.T) {
	scope := FileScope{Exclude: []string{"README.md", "runbooks/**"}}
	for _, test := range []struct {
		path           string
		allowed, entry bool
	}{
		{"entry.md", true, true},
		{"index.md", true, false},
		{"daim.yaml", true, false},
		{"README.md", false, false},
		{"runbooks/private.md", false, false},
		{".agents/entry.md", false, false},
		{"../private.md", false, false},
		{"/private.md", false, false},
	} {
		if scope.Allows(test.path) != test.allowed || scope.EntryAllowed(test.path) != test.entry {
			t.Errorf("scope eligibility for %s: content=%v entry=%v", test.path, scope.Allows(test.path), scope.EntryAllowed(test.path))
		}
	}
}

func TestViewCapabilitiesAndSuccessfulRefreshAge(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	refreshed := now.Add(-time.Hour)
	view := View{Backend: RepositoryBackend, RefreshedAt: &refreshed}
	if view.Editable() || view.CacheAgeSeconds(now) == nil || *view.CacheAgeSeconds(now) != 3600 || RefreshInterval != time.Hour {
		t.Fatalf("cached view contract = %+v", view)
	}
	if (View{Backend: IssueBackend}).CacheAgeSeconds(now) != nil || (View{}).Editable() {
		t.Fatal("unknown cache age or backend was treated as successful or editable")
	}
	if !(View{Backend: LocalBackend}).Editable() {
		t.Fatal("local view lost its editability capability")
	}
}

// builtSnapshotSource publishes one cached documentation entry and builds
// its reader, returning the published generation's path.
func builtSnapshotSource(t *testing.T) (Source, string) {
	t.Helper()
	sc := config.Source{Name: "docs", Audience: "team", Role: "docs", Repo: "github.com/acme/notes", Content: "files"}
	cacheDir := t.TempDir()
	cachetest.Publish(t, cacheDir, sc, map[string]string{"entry.md": "# Cached entry\n", "nested/other.md": "# Other\n"})
	providers, err := Build(&config.Config{CacheDir: cacheDir, Sources: []config.Source{sc}})
	if err != nil {
		t.Fatal(err)
	}
	return providers[0], ViewOf(providers[0]).ReadPath
}

// Damage after a reader was built reads as a damaged cache with the forced
// sync that repairs it, never as missing content.
func TestDamagedSnapshotIsReportedWithItsRepair(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, dir string){
		"removed file":       func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, "nested", "other.md")) },
		"removed generation": func(t *testing.T, dir string) { os.RemoveAll(dir) },
	} {
		t.Run(name, func(t *testing.T) {
			provider, dir := builtSnapshotSource(t)
			damage(t, dir)
			_, err := provider.Scan()
			if AvailabilityStatus(err) != "error" || !strings.Contains(err.Error(), "daim sync --force") {
				t.Fatalf("Scan = %v, want a damaged cache with the forced-sync hint", err)
			}
			if _, _, err := provider.Get("docs:entry.md"); err == nil {
				t.Fatal("Get succeeded on a damaged snapshot")
			}
		})
	}
}

// A reader keeps reading the generation it verified, even if its path is
// replaced by a link to other content after the reader was built.
func TestSnapshotReaderIgnoresAReplacedPath(t *testing.T) {
	provider, dir := builtSnapshotSource(t)
	elsewhere := t.TempDir()
	writeFile(t, elsewhere, "entry.md", "# Outside content\n")
	writeFile(t, elsewhere, "nested/other.md", "# Outside other\n")
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	entries, err := provider.Scan()
	if err != nil || len(entries) != 2 {
		t.Fatalf("Scan = %+v, %v", entries, err)
	}
	for _, e := range entries {
		if strings.Contains(e.Title, "Outside") || strings.Contains(e.Body, "Outside") {
			t.Fatalf("reader followed the replaced path: %+v", e)
		}
	}
}
