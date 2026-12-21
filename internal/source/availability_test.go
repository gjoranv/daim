package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func TestFilesSourceRejectsUnavailableRoots(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "not-a-directory")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	filesOnly := filepath.Join(base, "files-only")
	if err := os.Mkdir(filesOnly, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filesOnly, "entry.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(base, "broken")
	if err := os.Symlink(filepath.Join(base, "gone"), broken); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		source   config.Source
		status   string
		contains string
	}{
		{
			name:     "missing path",
			source:   config.Source{Name: "missing", Path: filepath.Join(base, "gone")},
			status:   "missing",
			contains: "cannot resolve root",
		},
		{
			name:     "non-directory path",
			source:   config.Source{Name: "file", Path: file},
			status:   "error",
			contains: "not a directory",
		},
		{
			name:     "broken symlink",
			source:   config.Source{Name: "broken", Path: broken},
			status:   "missing",
			contains: "cannot resolve root",
		},
		{
			name:     "zero match glob",
			source:   config.Source{Name: "empty", Glob: filepath.Join(base, "none", "*")},
			status:   "missing",
			contains: "glob matched no directories",
		},
		{
			name:     "file-only glob",
			source:   config.Source{Name: "files", Glob: filepath.Join(filesOnly, "*")},
			status:   "missing",
			contains: "glob matched no directories",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := newFilesSource(test.source).CheckAvailability()
			if err == nil {
				t.Fatal("CheckAvailability() returned nil")
			}
			if got := AvailabilityStatus(err); got != test.status {
				t.Errorf("status = %q, want %q", got, test.status)
			}
			if !strings.Contains(err.Error(), test.contains) {
				t.Errorf("error = %q, want %q", err, test.contains)
			}
			if !strings.Contains(err.Error(), test.source.Name) {
				t.Errorf("error must name source: %q", err)
			}
		})
	}
}

func TestFilesSourceAcceptsEmptyDirectoryAndMixedGlob(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "entries")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "ignored.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, sc := range []config.Source{
		{Name: "empty", Path: dir},
		{Name: "mixed", Glob: filepath.Join(base, "*")},
	} {
		t.Run(sc.Name, func(t *testing.T) {
			s := newFilesSource(sc)
			if err := s.CheckAvailability(); err != nil {
				t.Fatal(err)
			}
			entries, err := s.Scan()
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("entries = %d, want 0", len(entries))
			}
		})
	}
}

func TestFilesSourceGlobSkipsNonmatchingIntermediateBranches(t *testing.T) {
	base := t.TempDir()
	valid := filepath.Join(base, "project", "memory", "entries")
	if err := os.MkdirAll(valid, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(valid, "entry.md"), []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "no-memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "not-a-directory"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, glob := range []string{
		filepath.Join(base, "*", "memory", "*"),
		filepath.Join(base, "*", "*"),
	} {
		t.Run(glob, func(t *testing.T) {
			s := newFilesSource(config.Source{Name: "memory", Glob: glob})
			if err := s.CheckAvailability(); err != nil {
				t.Fatal(err)
			}
			entries, err := s.Scan()
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Title != "entry" {
				t.Errorf("entries = %+v, want one entry", entries)
			}
		})
	}
}

func TestCheckoutSubpathCannotEscapeThroughSymlink(t *testing.T) {
	checkout := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(checkout, "docs")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(checkout, "config.yaml")
	contents := "checkouts:\n  service: " + checkout + "\nsources:\n" +
		"  - {name: docs, audience: team, role: docs, checkout: service, subpath: docs}\n"
	if err := os.WriteFile(configPath, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config loading should not inspect symlinks: %v", err)
	}
	providers, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	err = providers[0].CheckAvailability()
	if err == nil {
		t.Fatal("CheckAvailability() returned nil")
	}
	if AvailabilityStatus(err) != "error" {
		t.Errorf("status = %q, want error", AvailabilityStatus(err))
	}
	for _, want := range []string{`checkout "service"`, checkout, link, "escapes checkout"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestCheckoutBindingDoesNotChangeEntryIDs(t *testing.T) {
	var ids []string
	for _, root := range []string{t.TempDir(), t.TempDir()} {
		docs := filepath.Join(root, "docs")
		if err := os.MkdirAll(docs, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(docs, "entry.md"), []byte("body"), 0o644); err != nil {
			t.Fatal(err)
		}
		s := newFilesSource(config.Source{
			Name: "service-docs", Checkout: "service", Subpath: "docs",
			CheckoutRoot: root, Path: docs,
		})
		entries, err := s.Scan()
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatalf("entries = %d, want 1", len(entries))
		}
		ids = append(ids, entries[0].ID)
	}
	if ids[0] != "service-docs:entry.md" || ids[1] != ids[0] {
		t.Errorf("ids = %v, want stable service-docs:entry.md", ids)
	}
}

func TestFilesSourceRejectsUnreadableRootWhenSupported(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Skipf("cannot make directory unreadable: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	err := newFilesSource(config.Source{Name: "blocked", Path: dir}).CheckAvailability()
	if err == nil {
		t.Skip("platform permits reading a mode-000 directory")
	}
	if got := AvailabilityStatus(err); got != "error" {
		t.Errorf("status = %q, want error", got)
	}
	if !strings.Contains(err.Error(), "cannot read root") {
		t.Errorf("error = %q, want unreadable-root error", err)
	}
}

func TestFilesSourceRejectsUnreadableGlobSiblingWhenSupported(t *testing.T) {
	base := t.TempDir()
	readable := filepath.Join(base, "readable", "memory")
	blocked := filepath.Join(base, "blocked", "memory")
	if err := os.MkdirAll(readable, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(blocked), 0o000); err != nil {
		t.Skipf("cannot make sibling unreadable: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(blocked), 0o755) })

	s, err := Build(&config.Config{Sources: []config.Source{{
		Name: "memory", Audience: "operator", Role: "docs",
		Glob: filepath.Join(base, "*", "memory"),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	err = s[0].CheckAvailability()
	if err == nil {
		t.Skip("platform permits traversal of an unreadable directory")
	}
	if AvailabilityStatus(err) != "error" {
		t.Errorf("availability status = %q, want error; err = %v", AvailabilityStatus(err), err)
	}
}
