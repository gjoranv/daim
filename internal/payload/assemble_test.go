package payload

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

var releaseIdentity = Identity{Version: "v0.1.0", Commit: strings.Repeat("b", 40)}

// assembly copies the repository's supported skills and configuration example,
// with a stand-in license, into a disposable checkout, so tests can add sources without touching the
// real tree.
type assembly struct {
	t        *testing.T
	checkout string
	build    Build
	dest     string
}

func newAssembly(t *testing.T) *assembly {
	t.Helper()
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &assembly{t: t, checkout: filepath.Join(temp, "checkout"), dest: filepath.Join(temp, "package")}
	for _, skill := range SupportedSkills() {
		a.copyTree(filepath.Join("..", "..", "skills", skill), filepath.Join(a.checkout, "skills", skill))
	}
	config, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	a.write("config.example.yaml", string(config))
	a.write("LICENSE", "license text\n")
	a.write("build/daim", "release executable bytes\n")
	a.build = Build{
		Checkout:   a.checkout,
		Executable: filepath.Join(a.checkout, "build", "daim"),
		Kind:       "release",
		Identity:   releaseIdentity,
	}
	return a
}

func (a *assembly) copyTree(source, target string) {
	a.t.Helper()
	err := filepath.WalkDir(source, func(filename string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, filename)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(target, rel), 0755)
		}
		data, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, rel), data, 0644)
	})
	if err != nil {
		a.t.Fatal(err)
	}
}

func (a *assembly) write(name, contents string) {
	a.t.Helper()
	filename := filepath.Join(a.checkout, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(contents), 0644); err != nil {
		a.t.Fatal(err)
	}
}

func (a *assembly) assemble() (*Manifest, error) {
	a.t.Helper()
	return Assemble(a.build, a.dest)
}

func (a *assembly) mustAssemble() *Manifest {
	a.t.Helper()
	manifest, err := a.assemble()
	if err != nil {
		a.t.Fatal(err)
	}
	return manifest
}

func (a *assembly) requireError(want string) {
	a.t.Helper()
	if _, err := a.assemble(); err == nil || !strings.Contains(err.Error(), want) {
		a.t.Fatalf("error = %v, want %q", err, want)
	}
}

func inventory(manifest *Manifest) map[string]bool {
	paths := map[string]bool{}
	for _, file := range manifest.Files {
		paths[file.Path] = true
	}
	return paths
}

// TestAssembleRepositorySkills packages the committed skill tree, so an asset
// added to a supported skill is always covered, and a source the assembly
// cannot package fails here rather than in the release workflow.
func TestAssembleRepositorySkills(t *testing.T) {
	a := newAssembly(t)
	a.build.Checkout = filepath.Join("..", "..")
	manifest := a.mustAssemble()
	paths := inventory(manifest)
	want := []string{BinaryPath, ConfigPath, LicensePath}
	for _, skill := range SupportedSkills() {
		root := filepath.Join("..", "..", "skills", skill)
		err := filepath.WalkDir(root, func(filename string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, filename)
			want = append(want, path.Join(SkillsPath, skill, filepath.ToSlash(rel)))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(paths) != len(want) {
		t.Fatalf("inventory = %v, want %v", manifest.Files, want)
	}
	for _, name := range want {
		if !paths[name] {
			t.Fatalf("inventory lacks %s", name)
		}
	}
	if !paths["share/daim/skills/daim-capture/assets/pr-body.md"] {
		t.Fatal("inventory lacks the capture skill's supporting asset")
	}
}

func TestAssembleWritesVerifiedSortedManifest(t *testing.T) {
	a := newAssembly(t)
	manifest := a.mustAssemble()
	data, err := os.ReadFile(filepath.Join(a.dest, ManifestPath))
	if err != nil {
		t.Fatal(err)
	}
	read, err := Read(data)
	if err != nil {
		t.Fatal(err)
	}
	if read.Identity != releaseIdentity || read.BuildKind != "release" {
		t.Fatalf("manifest = %+v", read)
	}
	for i := 1; i < len(manifest.Files); i++ {
		if manifest.Files[i-1].Path >= manifest.Files[i].Path {
			t.Fatalf("inventory is not sorted: %v", manifest.Files)
		}
	}
	// A copy of the binary elsewhere stands in for the installed executable.
	pkg, err := Verify(a.dest, a.build.Executable, releaseIdentity)
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Prefix != a.dest {
		t.Fatalf("prefix = %s", pkg.Prefix)
	}
	info, err := os.Stat(filepath.Join(a.dest, BinaryPath))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("binary mode = %v", info.Mode())
	}
}

// The package carries daim's license and, for each linked module, the license
// files in the module's root, so the notices travel with the binary.
func TestAssembleCarriesLicenseNotices(t *testing.T) {
	a := newAssembly(t)
	a.write("modules/yaml/LICENSE", "MIT and Apache\n")
	a.write("modules/yaml/NOTICE", "Copyright notice\n")
	a.write("modules/yaml/README.md", "not a notice\n")
	a.write("modules/yaml/sub/LICENSE", "nested, not the module's own\n")
	a.write("modules/sys/LICENSE", "BSD\n")
	a.write("modules/sys/PATENTS", "patent grant\n")
	a.build.Notices = []Module{
		{Path: "gopkg.in/yaml.v3", Dir: filepath.Join(a.checkout, "modules/yaml")},
		{Path: "golang.org/x/sys", Dir: filepath.Join(a.checkout, "modules/sys")},
	}
	paths := inventory(a.mustAssemble())
	for _, name := range []string{
		LicensePath,
		"share/daim/licenses/gopkg.in/yaml.v3/LICENSE",
		"share/daim/licenses/gopkg.in/yaml.v3/NOTICE",
		"share/daim/licenses/golang.org/x/sys/LICENSE",
		"share/daim/licenses/golang.org/x/sys/PATENTS",
	} {
		if !paths[name] {
			t.Errorf("inventory lacks %s", name)
		}
	}
	for name := range paths {
		if strings.HasSuffix(name, "README.md") && strings.HasPrefix(name, NoticesPath) || strings.Contains(name, "/sub/") {
			t.Errorf("inventory has %s, which is not a module's own notice", name)
		}
	}
	data, err := os.ReadFile(filepath.Join(a.dest, "share/daim/licenses/gopkg.in/yaml.v3/NOTICE"))
	if err != nil || string(data) != "Copyright notice\n" {
		t.Fatalf("NOTICE = %q, %v", data, err)
	}
}

func TestAssembleIncludesOnlySupportedSkillDirectories(t *testing.T) {
	a := newAssembly(t)
	a.write("skills/README.md", "repository documentation\n")
	a.write("skills/daim-unsupported/SKILL.md", "unsupported skill\n")
	a.write("skills/daim-recall/scripts/check.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(a.checkout, "skills/daim-recall/scripts/check.sh"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a.checkout, "skills/daim-triage/empty"), 0755); err != nil {
		t.Fatal(err)
	}
	paths := inventory(a.mustAssemble())
	if !paths["share/daim/skills/daim-recall/scripts/check.sh"] {
		t.Fatal("inventory lacks a nested supported asset")
	}
	for name := range paths {
		if strings.Contains(name, "daim-unsupported") || strings.HasSuffix(name, "skills/README.md") {
			t.Fatalf("inventory includes unsupported source %s", name)
		}
	}
	for _, name := range []string{"share/daim/skills/daim-unsupported", "share/daim/skills/README.md"} {
		if _, err := os.Lstat(filepath.Join(a.dest, name)); !os.IsNotExist(err) {
			t.Fatalf("%s exists in the package: %v", name, err)
		}
	}
	info, err := os.Stat(filepath.Join(a.dest, "share/daim/skills/daim-recall/scripts/check.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("asset mode = %v", info.Mode())
	}
	if info, err := os.Stat(filepath.Join(a.dest, "share/daim/skills/daim-triage/empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty supporting directory was not kept: %v", err)
	}
}

func TestAssembleRejectsUnpackageableSources(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*assembly)
		want  string
	}{
		{"symlinked asset", func(a *assembly) {
			a.symlink("SKILL.md", "skills/daim-recall/alias.md")
		}, "not a regular file or directory"},
		{"symlinked skill", func(a *assembly) {
			a.move("skills/daim-triage", "elsewhere/daim-triage")
			a.symlink("../elsewhere/daim-triage", "skills/daim-triage")
		}, "is not a directory"},
		{"symlinked configuration", func(a *assembly) {
			a.move("config.example.yaml", "elsewhere/config.example.yaml")
			a.symlink("elsewhere/config.example.yaml", "config.example.yaml")
		}, "not a regular file"},
		{"missing license", func(a *assembly) {
			if err := os.Remove(filepath.Join(a.checkout, "LICENSE")); err != nil {
				a.t.Fatal(err)
			}
		}, "LICENSE"},
		{"module without license", func(a *assembly) {
			a.write("modules/bare/README.md", "no license here\n")
			a.build.Notices = []Module{{Path: "example.com/bare", Dir: filepath.Join(a.checkout, "modules/bare")}}
		}, "has no license file"},
		{"module path outside notices", func(a *assembly) {
			a.write("modules/escape/LICENSE", "license\n")
			a.build.Notices = []Module{{Path: "../escape", Dir: filepath.Join(a.checkout, "modules/escape")}}
		}, "cannot name a notice directory"},
		{"missing skill", func(a *assembly) {
			if err := os.RemoveAll(filepath.Join(a.checkout, "skills/daim-promote")); err != nil {
				a.t.Fatal(err)
			}
		}, "supported skill daim-promote"},
		{"missing SKILL.md", func(a *assembly) {
			if err := os.Remove(filepath.Join(a.checkout, "skills/daim-capture/SKILL.md")); err != nil {
				a.t.Fatal(err)
			}
		}, "missing required file"},
		{"dirty release", func(a *assembly) { a.build.Identity.Dirty = true }, "clean, versioned"},
		{"existing destination", func(a *assembly) {
			if err := os.MkdirAll(a.dest, 0755); err != nil {
				a.t.Fatal(err)
			}
		}, "already exists"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a := newAssembly(t)
			test.setup(a)
			a.requireError(test.want)
		})
	}
}

func (a *assembly) symlink(target, name string) {
	a.t.Helper()
	if err := os.Symlink(target, filepath.Join(a.checkout, filepath.FromSlash(name))); err != nil {
		a.t.Fatal(err)
	}
}

func (a *assembly) move(from, to string) {
	a.t.Helper()
	target := filepath.Join(a.checkout, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(a.checkout, filepath.FromSlash(from)), target); err != nil {
		a.t.Fatal(err)
	}
}

// Verify passes when a file is missing from both the package and its
// inventory, so assembly's own source comparison must catch the omission.
func TestCompareSourcesDetectsOmittedOrChangedSource(t *testing.T) {
	const asset = "share/daim/skills/daim-capture/assets/pr-body.md"
	tests := []struct {
		name   string
		change func(a *assembly, files []File, sources map[string]string) []File
		want   string
	}{
		{"consistent", func(a *assembly, files []File, sources map[string]string) []File {
			return files
		}, ""},
		{"omitted from package and inventory", func(a *assembly, files []File, sources map[string]string) []File {
			if err := os.Remove(filepath.Join(a.dest, asset)); err != nil {
				a.t.Fatal(err)
			}
			var kept []File
			for _, file := range files {
				if file.Path != asset {
					kept = append(kept, file)
				}
			}
			return kept
		}, "files for"},
		{"source changed after copy", func(a *assembly, files []File, sources map[string]string) []File {
			a.write("skills/daim-capture/assets/pr-body.md", "changed source\n")
			return files
		}, "does not match"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a := newAssembly(t)
			manifest := a.mustAssemble()
			sources := map[string]string{}
			for _, file := range manifest.Files {
				sources[file.Path] = filepath.Join(a.dest, filepath.FromSlash(file.Path))
			}
			sources[asset] = filepath.Join(a.checkout, "skills/daim-capture/assets/pr-body.md")
			err := compareSources(a.dest, test.change(a, manifest.Files, sources), sources)
			if test.want == "" && err != nil {
				t.Fatalf("consistent package rejected: %v", err)
			}
			if test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}
