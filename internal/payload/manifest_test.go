package payload

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fixture struct {
	t          *testing.T
	prefix     string
	executable string
	manifest   Manifest
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, prefix: filepath.Join(temp, "package")}
	err = filepath.WalkDir("testdata/package", func(filename string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("testdata/package", filename)
		if err != nil {
			return err
		}
		target := filepath.Join(f.prefix, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(f.prefix, ManifestPath))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := Read(data)
	if err != nil {
		t.Fatal(err)
	}
	f.manifest = *manifest
	f.executable = filepath.Join(f.prefix, BinaryPath)
	return f
}

func (f *fixture) write(name, contents string) {
	f.t.Helper()
	filename := filepath.Join(f.prefix, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(contents), 0644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) saveManifest() {
	f.t.Helper()
	data, err := json.MarshalIndent(f.manifest, "", "  ")
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(ManifestPath, string(data)+"\n")
}

func (f *fixture) verify() (*Package, error) {
	f.t.Helper()
	return Verify(f.prefix, f.executable, f.manifest.Identity)
}

func TestPackageFixture(t *testing.T) {
	f := newFixture(t)
	pkg, err := f.verify()
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Prefix != f.prefix || pkg.ResolvedPrefix != f.prefix {
		t.Fatalf("unexpected prefixes: %+v", pkg)
	}
	if len(pkg.Manifest.Skills) != len(SupportedSkills()) {
		t.Fatalf("skills = %v", pkg.Manifest.Skills)
	}
}

func TestReadRejectsMalformedManifest(t *testing.T) {
	f := newFixture(t)
	original, err := json.Marshal(f.manifest)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		data string
		want string
	}{
		{"invalid JSON", `{`, "manifest JSON"},
		{"array", `[]`, "manifest JSON"},
		{"null", `null`, "schema_version"},
		{"trailing JSON", string(original) + `{}`, "expected one object"},
		{"duplicate field", `{"schema_version":1, "schema_version":2}`, "duplicate key"},
		{"nested duplicate", `{"identity":{"version":"a","version":"b"}}`, "duplicate key"},
		{"unknown field", strings.Replace(string(original), `"schema_version":1`, `"extra":true,"schema_version":1`, 1), "unknown field"},
		{"wrong field type", strings.Replace(string(original), `"schema_version":1`, `"schema_version":"1"`, 1), "manifest JSON"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Read([]byte(test.data))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestReadRejectsInvalidContract(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Manifest)
		want   string
	}{
		{"schema", func(m *Manifest) { m.SchemaVersion = 2 }, "schema_version"},
		{"missing schema", func(m *Manifest) { m.SchemaVersion = 0 }, "schema_version"},
		{"kind", func(m *Manifest) { m.BuildKind = "other" }, "build_kind"},
		{"empty version", func(m *Manifest) { m.Identity.Version = "" }, "identity.version"},
		{"unknown version", func(m *Manifest) { m.Identity.Version = "unknown" }, "identity.version"},
		{"commit", func(m *Manifest) { m.Identity.Commit = "abc123" }, "identity.commit"},
		{"dirty release", func(m *Manifest) { m.Identity.Dirty = true }, "clean, versioned"},
		{"dev release", func(m *Manifest) { m.Identity.Version = "dev" }, "clean, versioned"},
		{"unsupported skill", func(m *Manifest) { m.Skills[0] = "daim-unsupported" }, "unsupported"},
		{"duplicate skill", func(m *Manifest) { m.Skills[1] = m.Skills[0] }, "duplicate skill"},
		{"missing skill", func(m *Manifest) { m.Skills = m.Skills[1:] }, "all supported"},
		{"duplicate path", func(m *Manifest) { m.Files = append(m.Files, m.Files[0]) }, "duplicate manifest path"},
		{"hash", func(m *Manifest) { m.Files[0].SHA256 = "abc123" }, "lowercase SHA-256"},
		{"uppercase hash", func(m *Manifest) { m.Files[0].SHA256 = strings.Repeat("A", 64) }, "lowercase SHA-256"},
		{"missing file", func(m *Manifest) { m.Files = nil }, "missing required file"},
		{"missing license", func(m *Manifest) {
			m.Files = slices.DeleteFunc(m.Files, func(file File) bool { return file.Path == LicensePath })
		}, `missing required file "share/daim/LICENSE"`},
		{"license beside notices", func(m *Manifest) { m.Files[0].Path = "share/daim/licenses.txt" }, "outside the supported payload"},
		{"outside payload", func(m *Manifest) { m.Files[0].Path = "share/other/file" }, "outside the supported payload"},
		{"self hash", func(m *Manifest) { m.Files[0].Path = ManifestPath }, "outside the supported payload"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			test.change(&f.manifest)
			data, err := json.Marshal(f.manifest)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Read(data)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestReadRejectsEscapingAndAmbiguousPaths(t *testing.T) {
	for _, name := range []string{
		"", ".", "..", "../outside", "/outside", "bin/../../outside",
		"share/daim/skills/daim-recall/../../../../outside", "bin/./daim",
		"bin//daim", "bin/daim/", `bin\daim`, `C:/outside`, "bin/daim\x00",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.manifest.Files[0].Path = name
			f.saveManifest()
			if _, err := f.verify(); err == nil || !strings.Contains(err.Error(), "clean package-relative") {
				t.Fatalf("error = %v, want a path validation failure", err)
			}
		})
	}
}

func TestVerifyRejectsBrokenPayload(t *testing.T) {
	tests := []struct {
		name   string
		change func(*fixture)
		want   string
	}{
		{"missing manifest", func(f *fixture) { f.remove(ManifestPath) }, "manifest.json"},
		{"malformed manifest", func(f *fixture) { f.write(ManifestPath, "{") }, "manifest JSON"},
		{"missing asset", func(f *fixture) { f.remove("share/daim/skills/daim-capture/assets/pr-body.md") }, "pr-body.md"},
		{"changed asset", func(f *fixture) { f.write("share/daim/skills/daim-capture/assets/pr-body.md", "changed") }, "SHA-256 mismatch"},
		{"changed binary", func(f *fixture) { f.write(BinaryPath, "different executable") }, "SHA-256 mismatch"},
		{"extra asset", func(f *fixture) { f.write("share/daim/skills/daim-capture/assets/extra.md", "extra") }, "unlisted payload file"},
		{"unsupported skill directory", func(f *fixture) { f.write("share/daim/skills/daim-unsupported/SKILL.md", "unsupported") }, "unsupported payload directory"},
		{"unlisted data", func(f *fixture) { f.write("share/daim/unlisted", "extra") }, "unlisted payload file"},
		{"unlisted directory", func(f *fixture) { f.write("share/daim/extra/file", "extra") }, "unsupported payload directory"},
		{"changed notice", func(f *fixture) { f.write("share/daim/licenses/example.com/notice/LICENSE", "changed") }, "SHA-256 mismatch"},
		{"unlisted notice", func(f *fixture) { f.write("share/daim/licenses/example.com/other/LICENSE", "extra") }, "unlisted payload file"},
		{"different running bytes", func(f *fixture) {
			f.executable = filepath.Join(f.t.TempDir(), "daim")
			if err := os.WriteFile(f.executable, []byte("another build"), 0755); err != nil {
				f.t.Fatal(err)
			}
		}, "running executable does not match"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			test.change(f)
			if _, err := f.verify(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestVerifyRejectsPhantomManifestPaths(t *testing.T) {
	const assets = "share/daim/skills/daim-capture/assets/"
	for _, test := range []struct {
		name     string
		existing string
		phantom  string
	}{
		{"case folding", "example.md", "EXAMPLE.md"},
		{"Unicode normalization", "caf\u00e9.md", "cafe\u0301.md"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			const contents = "supporting asset\n"
			f.write(assets+test.existing, contents)
			digest := sha256.Sum256([]byte(contents))
			file := File{Path: assets + test.existing, SHA256: hex.EncodeToString(digest[:])}
			f.manifest.Files = append(f.manifest.Files, file)
			f.saveManifest()
			if _, err := f.verify(); err != nil {
				t.Fatalf("rejected the actual asset path: %v", err)
			}
			file.Path = assets + test.phantom
			f.manifest.Files = append(f.manifest.Files, file)
			f.saveManifest()
			f.requireMissingInventoryPath()
		})
	}
}

func TestVerifyRejectsAliasedPackagePaths(t *testing.T) {
	for _, test := range []struct{ from, to string }{
		{BinaryPath, "bin/DAIM"},
		{"share", "SHARE"},
		{"share/daim", "share/DAIM"},
	} {
		t.Run(test.to, func(t *testing.T) {
			f := newFixture(t)
			if err := os.Rename(filepath.Join(f.prefix, test.from), filepath.Join(f.prefix, test.to)); err != nil {
				t.Fatal(err)
			}
			f.requireMissingInventoryPath()
		})
	}
}

func (f *fixture) requireMissingInventoryPath() {
	f.t.Helper()
	_, err := f.verify()
	// A case-sensitive filesystem can reject the lookup before the walk.
	if err == nil || (!errors.Is(err, fs.ErrNotExist) && !strings.Contains(err.Error(), "no exact filesystem entry")) {
		f.t.Fatalf("error = %v, want not-found or no exact filesystem entry", err)
	}
}

func (f *fixture) remove(name string) {
	f.t.Helper()
	if err := os.RemoveAll(filepath.Join(f.prefix, name)); err != nil {
		f.t.Fatal(err)
	}
}

func TestVerifyIdentityAndDevelopmentBuilds(t *testing.T) {
	for _, field := range []string{"version", "commit", "dirty"} {
		t.Run(field, func(t *testing.T) {
			f := newFixture(t)
			identity := f.manifest.Identity
			switch field {
			case "version":
				identity.Version = "v2.0.0"
			case "commit":
				identity.Commit = strings.Repeat("b", 40)
			case "dirty":
				identity.Dirty = true
			}
			if _, err := Verify(f.prefix, f.executable, identity); err == nil || !strings.Contains(err.Error(), "identity") {
				t.Fatalf("error = %v, want an identity mismatch", err)
			}
		})
	}
	f := newFixture(t)
	f.manifest.BuildKind = "development"
	f.manifest.Identity.Version = "dev"
	f.manifest.Identity.Dirty = true
	f.saveManifest()
	if _, err := f.verify(); err != nil {
		t.Fatalf("matching development package: %v", err)
	}
	f.manifest.Identity.Commit = "unknown"
	f.saveManifest()
	if _, err := f.verify(); err == nil || !strings.Contains(err.Error(), "identity.commit") {
		t.Fatalf("unknown development commit: %v", err)
	}
}

func TestVerifyRetainsStablePrefixAcrossUpgrade(t *testing.T) {
	f := newFixture(t)
	stable := filepath.Join(t.TempDir(), "opt", "daim")
	if err := os.MkdirAll(filepath.Dir(stable), 0755); err != nil {
		t.Fatal(err)
	}
	link := func(target string) {
		t.Helper()
		if err := os.Symlink(target, stable); err != nil {
			t.Fatal(err)
		}
	}
	link(f.prefix)
	pkg, err := Verify(stable, f.executable, f.manifest.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Prefix != stable || pkg.ResolvedPrefix != f.prefix {
		t.Fatalf("stable prefix was lost: %+v", pkg)
	}
	upgraded := newFixture(t)
	upgraded.manifest.Identity.Version = "v0.2.0"
	upgraded.saveManifest()
	if err := os.Remove(stable); err != nil {
		t.Fatal(err)
	}
	link(upgraded.prefix)
	f.remove(".")
	pkg, err = Verify(stable, upgraded.executable, upgraded.manifest.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Prefix != stable || pkg.ResolvedPrefix != upgraded.prefix {
		t.Fatalf("upgrade changed the stable prefix: %+v", pkg)
	}
}

func TestVerifyRejectsPayloadSymlinks(t *testing.T) {
	for _, name := range []string{ManifestPath, BinaryPath, "share", "share/daim/skills/daim-capture", "share/daim/skills/daim-capture/assets/pr-body.md"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			target := filepath.Join(t.TempDir(), "outside")
			original := filepath.Join(f.prefix, name)
			if err := os.Rename(original, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, original); err != nil {
				t.Fatal(err)
			}
			if _, err := f.verify(); err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("error = %v, want payload symlink rejection", err)
			}
		})
	}
}

func TestVerifyAllowsCopiedBinaryAndPackageManagerMetadata(t *testing.T) {
	f := newFixture(t)
	data, err := os.ReadFile(f.executable)
	if err != nil {
		t.Fatal(err)
	}
	f.executable = filepath.Join(t.TempDir(), "daim-copy")
	if err := os.WriteFile(f.executable, data, 0755); err != nil {
		t.Fatal(err)
	}
	f.write("INSTALL_RECEIPT.json", "{}")
	f.write("bin/package-helper", "outside the verified inventory\n")
	// Permission checks belong to assembly and installation. This inert fixture
	// deliberately has no executable bit, while Verify still checks its bytes.
	if err := os.Chmod(filepath.Join(f.prefix, BinaryPath), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.verify(); err != nil {
		t.Fatal(err)
	}
}

func TestSupportedSkillAllowlistAndFixtureAsset(t *testing.T) {
	names := SupportedSkills()
	if len(names) != 5 {
		t.Fatalf("review the package contract when changing supported skills: %v", names)
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || strings.ContainsAny(name, "/\\") {
			t.Fatalf("invalid supported skill %q", name)
		}
		seen[name] = true
		filename := filepath.Join("..", "..", "skills", name, "SKILL.md")
		if _, err := os.Stat(filename); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture includes a nested asset so inventory tests exercise directory
	// contents beyond SKILL.md. Check its committed digest independently.
	f := newFixture(t)
	const asset = "share/daim/skills/daim-capture/assets/pr-body.md"
	data, err := os.ReadFile(filepath.Join(f.prefix, asset))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	for _, file := range f.manifest.Files {
		if file.Path == asset && file.SHA256 == hex.EncodeToString(digest[:]) {
			return
		}
	}
	t.Fatal("fixture has no matching supporting-asset hash")
}
