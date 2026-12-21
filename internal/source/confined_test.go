package source

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func TestConfinedTraversalRefreshesBetweenScans(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "nested/entry.md", "# Allowed\n")
	provider := newFilesSource(f.cfg)
	if entries, err := provider.Scan(); err != nil || len(entries) != 1 {
		t.Fatalf("initial scan = %+v, %v", entries, err)
	}
	writeFile(t, f.dir, "nested/added.md", "# Added\n")
	if entries, err := provider.Scan(); err != nil || len(entries) != 2 {
		t.Fatalf("later scan reused stale directory state: %+v, %v", entries, err)
	}
}

type scopeTester struct {
	t               *testing.T
	base, repo, dir string
	cfg             config.Source
}

func newScopeTester(t *testing.T) *scopeTester {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &scopeTester{t: t, base: base, repo: filepath.Join(base, "repo"), dir: filepath.Join(base, "repo", "docs")}
	if err := os.MkdirAll(f.dir, 0755); err != nil {
		t.Fatal(err)
	}
	f.cfg = config.Source{Name: "docs", Audience: "team", Role: "docs",
		Checkout: "service", CheckoutRoot: f.repo, Subpath: "docs", Path: f.dir}
	return f
}

func (f *scopeTester) link(rel, target string) {
	f.t.Helper()
	name := filepath.Join(f.dir, rel)
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		f.t.Fatal(err)
	}
}

func readScopeEntry(t *testing.T, parent *os.Root, name string) fs.DirEntry {
	t.Helper()
	children, err := fs.ReadDir(parent.FS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range children {
		if d.Name() == name {
			return d
		}
	}
	t.Fatalf("walk entry %q not found", name)
	return nil
}

func TestConfinedScanSkipsUnreadableExcludedSubtrees(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read permission-denied directories")
	}
	for _, test := range []struct{ pattern, directory string }{
		{"runbooks/**", "runbooks"},
		{"**/runbooks/**", "nested/runbooks"},
		{"private/*/**", "private/runbooks"},
	} {
		t.Run(test.pattern, func(t *testing.T) {
			f := newScopeTester(t)
			f.cfg.Include, f.cfg.Exclude = []string{"*.md"}, []string{test.pattern}
			writeFile(t, f.dir, "entry.md", "# Allowed\n")
			writeFile(t, f.dir, test.directory+"/private.md", "# Excluded\n")
			blocked := filepath.Join(f.dir, test.directory)
			if err := os.Chmod(blocked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(blocked, 0755) })
			provider := newFilesSource(f.cfg)
			if entries, err := provider.Scan(); err != nil || len(entries) != 1 || entries[0].ID != "docs:entry.md" {
				t.Fatalf("excluded directory affected strict scan: %+v, %v", entries, err)
			}
			if entries, rejected, err := provider.ScanForRecall(); err != nil || len(entries) != 1 || len(rejected) != 0 {
				t.Fatalf("excluded directory affected recall: %+v, %v, %v", entries, rejected, err)
			}
			if _, ok, err := provider.Get("docs:entry.md"); err != nil || !ok {
				t.Fatalf("excluded directory blocked direct get: %v, %v", ok, err)
			}
		})
	}
}

func TestConfinedTraversalPreservesFilePatternSemantics(t *testing.T) {
	for _, test := range []struct{ pattern, file string }{
		{"", "nested/entry.md"},
		{"runbooks", "runbooks/entry.md"},
		{"runbooks/*", "runbooks/nested/entry.md"},
		{"README.md", "README.md/entry.md"},
	} {
		t.Run(test.pattern+"/"+test.file, func(t *testing.T) {
			f := newScopeTester(t)
			f.cfg.Include = []string{"*.md"}
			if test.pattern != "" {
				f.cfg.Exclude = []string{test.pattern}
			}
			writeFile(t, f.dir, test.file, "# Allowed\n")
			if entries, err := newFilesSource(f.cfg).Scan(); err != nil || len(entries) != 1 || entries[0].ID != "docs:"+test.file {
				t.Fatalf("file patterns pruned a permitted descendant: %+v, %v", entries, err)
			}
		})
	}
}

func TestDocumentationRootCannotRedirectItsSubpath(t *testing.T) {
	for _, outside := range []bool{false, true} {
		t.Run(map[bool]string{false: "inside checkout", true: "outside checkout"}[outside], func(t *testing.T) {
			f := newScopeTester(t)
			target := filepath.Join(f.repo, "private")
			want := "redirects its declared scope"
			if outside {
				target, want = filepath.Join(f.base, "outside"), "escapes checkout"
			}
			writeFile(t, target, "private.md", "# Must not be read\n")
			if err := os.Remove(f.dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, f.dir); err != nil {
				t.Fatal(err)
			}
			provider := newFilesSource(f.cfg)
			if err := provider.CheckAvailability(); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("root availability = %v", err)
			}
			if entries, err := provider.Scan(); err == nil || len(entries) != 0 || !strings.Contains(err.Error(), want) {
				t.Fatalf("redirected scope scan = %+v, %v", entries, err)
			}
			if _, ok, err := provider.Get("docs:private.md"); err == nil || ok {
				t.Fatalf("direct retrieval escaped the documentation root: %v, %v", ok, err)
			}
		})
	}
}

func TestDocumentationResolvesExplicitBindingAliasesFirst(t *testing.T) {
	for _, location := range []string{"checkout", "path", "glob"} {
		t.Run(location, func(t *testing.T) {
			f := newScopeTester(t)
			writeFile(t, f.dir, "entry.md", "---\ntitle: Allowed\n---\nAllowed content.\n")
			alias := filepath.Join(f.base, "binding")
			target := f.repo
			if location != "checkout" {
				target = f.dir
				f.cfg.Checkout, f.cfg.CheckoutRoot, f.cfg.Subpath = "", "", ""
			}
			if err := os.Symlink(target, alias); err != nil {
				t.Fatal(err)
			}
			if location == "checkout" {
				f.cfg.CheckoutRoot, f.cfg.Path = alias, filepath.Join(alias, "docs")
			} else if location == "path" {
				f.cfg.Path = alias
			} else {
				f.cfg.Path, f.cfg.Glob = "", filepath.Join(f.base, "bind*")
			}
			entries, err := newFilesSource(f.cfg).Scan()
			if err != nil || len(entries) != 1 || entries[0].Title != "Allowed" {
				t.Fatalf("explicit binding alias = %+v, %v", entries, err)
			}
		})
	}
}

func TestDocumentationFileTargetsMustStayWithinScope(t *testing.T) {
	for _, where := range []string{"inside checkout", "outside checkout"} {
		t.Run(where, func(t *testing.T) {
			f := newScopeTester(t)
			root := f.repo
			if where == "outside checkout" {
				root = f.base
			}
			writeFile(t, root, "private.md", "# Must not be read\n")
			f.link("alias.md", filepath.Join(root, "private.md"))
			provider := newFilesSource(f.cfg)
			if entries, err := provider.Scan(); err == nil || len(entries) != 0 || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
				t.Fatalf("file escape = %+v, %v", entries, err)
			}
			if _, ok, err := provider.Get("docs:alias.md"); err == nil || ok {
				t.Fatalf("direct retrieval followed an escaping link: %v, %v", ok, err)
			}
		})
	}
}

func TestDocumentationRejectsEntrySymlinksRegardlessOfTarget(t *testing.T) {
	for _, test := range []struct {
		name, target     string
		include, exclude []string
	}{
		{"path exclusion", "runbooks/private.md", nil, []string{"runbooks/**"}},
		{"basename exclusion", "nested/CONVENTIONS.md", nil, []string{"CONVENTIONS.md"}},
		{"include boundary", "private/entry.md", []string{"public/**"}, nil},
		{"dot directory", ".hidden/private.md", nil, nil},
		{"structural file", "index.md", nil, nil},
		{"non-Markdown file", "private.txt", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newScopeTester(t)
			f.cfg.Include, f.cfg.Exclude = test.include, test.exclude
			writeFile(t, f.dir, test.target, "# Must not be indexed\n")
			f.link("public/alias.md", filepath.Join(f.dir, test.target))
			provider := newFilesSource(f.cfg)
			entries, err := provider.Scan()
			if err == nil || len(entries) != 0 || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
				t.Fatalf("target bypassed file rules: %+v, %v", entries, err)
			}
			if _, ok, err := provider.Get("docs:public/alias.md"); err == nil || ok {
				t.Fatalf("direct retrieval bypassed target rules: %v, %v", ok, err)
			}
		})
	}
}

func TestDocumentationRejectsScopedFileLinks(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		t.Run(map[bool]string{false: "relative", true: "absolute"}[absolute], func(t *testing.T) {
			f := newScopeTester(t)
			writeFile(t, f.dir, "entry.md", "---\ntitle: Shared content\n---\nAllowed body.\n")
			target := "../entry.md"
			if absolute {
				target = filepath.Join(f.dir, "entry.md")
			}
			f.link("public/alias.md", target)
			provider := newFilesSource(f.cfg)
			if _, ok, err := provider.Get("docs:public/alias.md"); err == nil || ok || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
				t.Fatalf("scoped link = %v, %v", ok, err)
			}
			entries, rejected, err := provider.ScanForRecall()
			if err != nil || len(entries) != 1 || entries[0].ID != "docs:entry.md" || len(rejected) != 1 {
				t.Fatalf("recall did not retain the regular file: %+v, %v, %v", entries, rejected, err)
			}
		})
	}
}

func TestDocumentationRejectsBrokenAndCyclicFileLinks(t *testing.T) {
	for _, target := range []string{"missing.md", "alias.md"} {
		t.Run(target, func(t *testing.T) {
			f := newScopeTester(t)
			f.link("alias.md", target)
			if _, err := newFilesSource(f.cfg).Scan(); err == nil || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
				t.Fatalf("invalid file link = %v", err)
			}
		})
	}
}

func TestDocumentationSilentlyIgnoresNonEntrySymlinks(t *testing.T) {
	f := newScopeTester(t)
	f.cfg.Exclude = []string{"excluded.md"}
	f.cfg.Include = []string{"entry.md", "excluded.md", "index.md", "log.md", "file.txt", "directory"}
	writeFile(t, f.dir, "entry.md", "# Allowed\n")
	writeFile(t, f.repo, "outside/private.md", "# Outside scope\n")
	f.link("directory", "../outside")
	for _, name := range []string{"file.txt", "index.md", "log.md", "excluded.md", "filtered.md", ".hidden/alias.md"} {
		f.link(name, "missing.md")
	}
	provider := newFilesSource(f.cfg)
	if entries, err := provider.Scan(); err != nil || len(entries) != 1 || entries[0].ID != "docs:entry.md" {
		t.Fatalf("non-entry links affected strict scanning: %+v, %v", entries, err)
	}
	if entries, rejected, err := provider.ScanForRecall(); err != nil || len(entries) != 1 || len(rejected) != 0 {
		t.Fatalf("non-entry links produced diagnostics: %+v, %v, %v", entries, rejected, err)
	}
}

func TestOtherLocalRolesRetainFileAliases(t *testing.T) {
	for _, role := range []string{"bundle", "records", "plans", "staging"} {
		t.Run(role, func(t *testing.T) {
			f := newScopeTester(t)
			f.cfg.Role = role
			if role == "staging" {
				f.cfg.Audience = "operator"
			}
			writeFile(t, f.repo, "outside.md", "---\ntitle: Existing file alias\n---\nAllowed content.\n")
			f.link("alias.md", "../outside.md")
			got, ok, err := newFilesSource(f.cfg).Get("docs:alias.md")
			if err != nil || !ok || got.Title != "Existing file alias" {
				t.Fatalf("supported %s file alias changed: %+v, %v, %v", role, got, ok, err)
			}
		})
	}
}

func TestOtherLocalRolesRetainIntentionalAliases(t *testing.T) {
	for _, role := range []string{"bundle", "records", "plans", "staging"} {
		t.Run(role, func(t *testing.T) {
			f := newScopeTester(t)
			f.cfg.Role = role
			if role == "staging" {
				f.cfg.Audience = "operator"
			}
			writeFile(t, f.repo, "private/entry.md", "---\ntitle: Existing alias\n---\nExisting content.\n")
			if err := os.Remove(f.dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.repo, "private"), f.dir); err != nil {
				t.Fatal(err)
			}
			entries, err := newFilesSource(f.cfg).Scan()
			if err != nil || len(entries) != 1 || entries[0].Title != "Existing alias" {
				t.Fatalf("existing local alias changed for %s: %+v, %v", role, entries, err)
			}
		})
	}
}

func TestDocumentationExclusionsUseLiteralFilesystemNames(t *testing.T) {
	for _, spelling := range []struct{ actual, alias string }{
		{"runbooks", "RUNBOOKS"},
		{"caf\u00e9", "cafe\u0301"},
	} {
		t.Run(spelling.alias, func(t *testing.T) {
			f := newScopeTester(t)
			writeFile(t, f.dir, spelling.actual+"/private.md", "# Must not be indexed\n")
			if _, err := os.Stat(filepath.Join(f.dir, spelling.alias, "private.md")); err != nil {
				t.Skip("filesystem does not alias these spellings")
			}
			children, err := os.ReadDir(f.dir)
			if err != nil {
				t.Fatal(err)
			}
			f.cfg.Exclude = []string{children[0].Name() + "/**"}
			entries, err := newFilesSource(f.cfg).Scan()
			if err != nil || len(entries) != 0 {
				t.Fatalf("filesystem alias bypassed exclusions: %+v, %v", entries, err)
			}
		})
	}
}

func TestRegularFileOpenRejectsReplacementSymlink(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "entry.md", "# Allowed content\n")
	writeFile(t, f.dir, "excluded/private.md", "# Excluded content\n")
	f.cfg.Exclude = []string{"excluded/**"}
	boundary, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer boundary.Close()
	observed := readScopeEntry(t, boundary, "entry.md")
	if !observed.Type().IsRegular() {
		t.Fatal("walk did not observe the regular file")
	}
	if err := os.Remove(filepath.Join(f.dir, "entry.md")); err != nil {
		t.Fatal(err)
	}
	f.link("entry.md", "excluded/private.md")
	file, err := openRegularFile(boundary, observed)
	if file != nil {
		file.Close()
		t.Fatal("replacement symlink returned an open file")
	}
	if err == nil || !strings.Contains(err.Error(), "changed while opening") {
		t.Fatalf("replacement symlink was not rejected by identity: %v", err)
	}
}

func TestScopedDirectoryOpenRejectsReplacementSymlinks(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "excluded/entry.md", "# Excluded content\n")
	f.link("directory", "excluded")
	boundary, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer boundary.Close()
	if dir, err := openVerifiedDirectory(boundary, "directory"); err == nil {
		dir.Close()
		t.Fatal("directory open followed a replacement symlink")
	}
}

func TestConfinedWalkRejectsDirectoryReplacement(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "trigger.md", "# Trigger\n")
	writeFile(t, f.dir, "z-public/entry.md", "# Allowed\n")
	writeFile(t, f.repo, "private/entry.md", "# Outside scope\n")
	boundary, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer boundary.Close()
	err = walkScopeDirectory(boundary, ".", FileScope{}, func(parent *os.Root, rel string, d fs.DirEntry) error {
		if rel != "trigger.md" {
			t.Fatalf("walk visited a replaced directory: %s", rel)
		}
		if err := os.Rename(filepath.Join(f.dir, "z-public"), filepath.Join(f.repo, "saved")); err != nil {
			t.Fatal(err)
		}
		f.link("z-public", "../private")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "changed or became a symlink") {
		t.Fatalf("directory replacement was not rejected: %v", err)
	}
}

func TestPinnedDirectoryCannotRedirectFileOpen(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "public/entry.md", "# Allowed content\n")
	writeFile(t, f.dir, "excluded/entry.md", "# Excluded content\n")
	boundary, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer boundary.Close()
	parent, err := openVerifiedChild(boundary, "public")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	children, err := fs.ReadDir(parent.FS(), ".")
	if err != nil || len(children) != 1 {
		t.Fatalf("walk entries = %v, %v", children, err)
	}
	if err := os.Rename(filepath.Join(f.dir, "public"), filepath.Join(f.repo, "saved")); err != nil {
		t.Fatal(err)
	}
	f.link("public", "excluded")
	file, err := openRegularFile(parent, children[0])
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || string(data) != "# Allowed content\n" {
		t.Fatalf("pinned directory redirected a read: %q, %v", data, err)
	}
}

func TestMaterializedRepositoryViewsConfineEveryRole(t *testing.T) {
	for _, role := range []string{"bundle", "records", "docs", "plans", "staging"} {
		t.Run(role, func(t *testing.T) {
			f := newScopeTester(t)
			f.cfg.Role, f.cfg.Repo, f.cfg.Content = role, "github.com/acme/notes", "files"
			if role == "staging" {
				f.cfg.Audience = "operator"
			}
			f.cfg.Checkout, f.cfg.CheckoutRoot = "", ""
			writeFile(t, f.repo, "private.md", "# Outside the selected scope\n")
			f.link("alias.md", "../private.md")
			if _, err := newFilesSource(f.cfg).Scan(); err == nil || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
				t.Fatalf("materialized %s view did not enforce its scope: %v", role, err)
			}
		})
	}
}

func TestDocumentationScopeOpenDoesNotTrustFollowedMetadata(t *testing.T) {
	f := newScopeTester(t)
	private := filepath.Join(f.repo, "private")
	writeFile(t, private, "private.md", "# Must not be read\n")
	if err := os.Remove(f.dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, f.dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	// Model a directory replacement between subpath validation and Stat: the
	// saved metadata already describes the followed target and cannot prove
	// that opening the declared subpath is safe.
	r := root{dir: f.dir, walkDir: f.dir, project: "docs", info: info}
	entries, err := newFilesSource(f.cfg).scanConfinedRoot(r)
	if err == nil || len(entries) != 0 || !strings.Contains(err.Error(), "cannot open source scope") {
		t.Fatalf("followed metadata authorized a redirected scope: %+v, %v", entries, err)
	}
}

func TestDocumentationRejectsSymlinkAliasesWithHardLinkTargets(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "README.md", "# Excluded target\n")
	if _, err := os.Stat(filepath.Join(f.dir, "readme.md")); err != nil {
		t.Skip("filesystem does not alias case spellings")
	}
	if err := os.Link(filepath.Join(f.dir, "README.md"), filepath.Join(f.dir, "public.md")); err != nil {
		t.Fatal(err)
	}
	f.cfg.Exclude = []string{"README.md"}
	f.link("alias.md", "readme.md")
	if entries, err := newFilesSource(f.cfg).Scan(); err == nil || len(entries) != 0 || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
		t.Fatalf("filesystem alias selected a different hard-link name: %+v, %v", entries, err)
	}
	entries, rejected, err := newFilesSource(f.cfg).ScanForRecall()
	if err != nil || len(entries) != 1 || entries[0].ID != "docs:public.md" || len(rejected) != 1 {
		t.Fatalf("literal hard-link name or alias policy changed: %+v, %v, %v", entries, rejected, err)
	}
}

func TestDocumentationRejectsAbsoluteFileAliasOfScopeRoot(t *testing.T) {
	f := newScopeTester(t)
	writeFile(t, f.dir, "entry.md", "---\ntitle: Allowed\n---\nAllowed content.\n")
	alias := filepath.Join(f.repo, "DOCS", "entry.md")
	if _, err := os.Stat(alias); err != nil {
		t.Skip("filesystem does not alias case spellings")
	}
	f.link("alias.md", alias)
	if _, ok, err := newFilesSource(f.cfg).Get("docs:alias.md"); err == nil || ok || !strings.Contains(err.Error(), "symlinked Markdown entries are unsupported") {
		t.Fatalf("absolute in-scope filesystem alias = %v, %v", ok, err)
	}
}
