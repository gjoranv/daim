package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/payload"
)

var (
	testCommit   = strings.Repeat("c", 40)
	testIdentity = payload.Identity{Version: "v0.1.0", Commit: testCommit}
)

func buildInfo(settings map[string]string) *debug.BuildInfo {
	info := &debug.BuildInfo{}
	for key, value := range settings {
		info.Settings = append(info.Settings, debug.BuildSetting{Key: key, Value: value})
	}
	return info
}

func stamped() map[string]string {
	return map[string]string{
		"-ldflags":     "-s -w -X main.version=v0.1.0 -X main.commit=" + testCommit + " -X main.buildDate=2026-10-27T00:00:00Z",
		"vcs.revision": testCommit,
		"vcs.modified": "false",
		"GOOS":         "darwin",
		"GOARCH":       "arm64",
	}
}

func TestInspectDerivesReportedIdentity(t *testing.T) {
	identity, platform, err := inspect(buildInfo(stamped()), "v0.1.0", testCommit)
	if err != nil {
		t.Fatal(err)
	}
	if identity != testIdentity || platform != "darwin/arm64" {
		t.Fatalf("identity = %+v, platform = %s", identity, platform)
	}
	settings := stamped()
	settings["vcs.modified"] = "true"
	identity, _, err = inspect(buildInfo(settings), "v0.1.0", testCommit)
	if err != nil || !identity.Dirty {
		t.Fatalf("dirty stamp not reported: %+v, %v", identity, err)
	}
}

func TestInspectRejectsMismatchedBuilds(t *testing.T) {
	tests := []struct {
		name   string
		change func(map[string]string)
		want   string
	}{
		{"other version", func(s map[string]string) {
			s["-ldflags"] = strings.Replace(s["-ldflags"], "v0.1.0", "v0.1.1", 1)
		}, "main.version=v0.1.0"},
		{"no linker commit", func(s map[string]string) { s["-ldflags"] = "-X main.version=v0.1.0" }, "main.commit="},
		{"trimpath", func(s map[string]string) {
			delete(s, "-ldflags")
			s["-trimpath"] = "true"
		}, "-trimpath"},
		{"flag without -X", func(s map[string]string) {
			s["-ldflags"] = "main.version=v0.1.0 -X main.commit=" + testCommit
		}, "main.version=v0.1.0"},
		{"other revision", func(s map[string]string) { s["vcs.revision"] = strings.Repeat("d", 40) }, "built from commit"},
		{"no VCS stamp", func(s map[string]string) { delete(s, "vcs.modified") }, "VCS modification stamp"},
		{"no platform", func(s map[string]string) { delete(s, "GOOS") }, "target platform"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings := stamped()
			test.change(settings)
			_, _, err := inspect(buildInfo(settings), "v0.1.0", testCommit)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestArchiveName(t *testing.T) {
	if got := ArchiveName("v0.1.0-rc.1", "darwin/arm64"); got != "daim_0.1.0-rc.1_darwin_arm64" {
		t.Fatal(got)
	}
}

// assemble builds a package from the repository's skills, with fixed bytes
// standing in for a cross-compiled executable.
func assemble(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	executable := filepath.Join(dir, "daim")
	if err := os.WriteFile(executable, []byte("executable bytes\n"), 0755); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(dir, "package")
	_, err := payload.Assemble(payload.Build{
		Checkout:   filepath.Join("..", ".."),
		Executable: executable,
		Kind:       "release",
		Identity:   testIdentity,
	}, prefix)
	if err != nil {
		t.Fatal(err)
	}
	return prefix
}

// extract unpacks an archive as Homebrew does, requiring every entry to sit
// below root, and returns the unpacked root and the entry names in order.
func extract(t *testing.T, archive, root string) (string, []string) {
	t.Helper()
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	var names []string
	entries := tar.NewReader(compressed)
	for {
		header, err := entries.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
		clean := path.Clean(header.Name)
		if clean != root && !strings.HasPrefix(clean, root+"/") {
			t.Fatalf("entry %s is outside %s", header.Name, root)
		}
		if header.Uid != 0 || header.Gid != 0 || header.ModTime.Unix() != 0 {
			t.Fatalf("entry %s has variable metadata: %+v", header.Name, header)
		}
		target := filepath.Join(dest, filepath.FromSlash(clean))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				t.Fatal(err)
			}
		case tar.TypeReg:
			data, err := io.ReadAll(entries)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, data, os.FileMode(header.Mode)); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("entry %s has type %c", header.Name, header.Typeflag)
		}
	}
	return filepath.Join(dest, root), names
}

func TestArchiveRoundTripVerifies(t *testing.T) {
	prefix := assemble(t)
	const root = "daim_0.1.0_darwin_arm64"
	archive := filepath.Join(t.TempDir(), root+".tar.gz")
	if err := WriteArchive(prefix, root, archive); err != nil {
		t.Fatal(err)
	}
	unpacked, names := extract(t, archive, root)
	if names[0] != root+"/" {
		t.Fatalf("first entry = %s", names[0])
	}
	// The unpacked binary is the running executable, as after installation.
	if _, err := payload.Verify(unpacked, filepath.Join(unpacked, payload.BinaryPath), testIdentity); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(unpacked, payload.BinaryPath))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("binary mode = %v", info.Mode())
	}
}

func TestArchiveIsReproducible(t *testing.T) {
	prefix := assemble(t)
	dir := t.TempDir()
	var archives [][]byte
	for _, name := range []string{"first.tar.gz", "second.tar.gz"} {
		filename := filepath.Join(dir, name)
		if err := WriteArchive(prefix, "daim", filename); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		archives = append(archives, data)
		// Later timestamps on the staged files must not change the archive.
		if err := os.Chtimes(filepath.Join(prefix, payload.ConfigPath), time.Now(), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(archives[0], archives[1]) {
		t.Fatal("archives of the same package differ")
	}
}

func TestArchiveRejectsSymlinksAndExistingOutput(t *testing.T) {
	prefix := assemble(t)
	archive := filepath.Join(t.TempDir(), "daim.tar.gz")
	if err := WriteArchive(prefix, "daim", archive); err != nil {
		t.Fatal(err)
	}
	if err := WriteArchive(prefix, "daim", archive); err == nil {
		t.Fatal("existing archive was overwritten")
	}
	if err := os.Symlink("SKILL.md", filepath.Join(prefix, "share/daim/skills/daim-recall/alias.md")); err != nil {
		t.Fatal(err)
	}
	failed := filepath.Join(t.TempDir(), "failed.tar.gz")
	if err := WriteArchive(prefix, "daim", failed); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("error = %v", err)
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatalf("partial archive was left behind: %v", err)
	}
}

// A replaced module's source is not where its module path and version say, so
// its license notices cannot be located from the build information.
func TestLinkedModulesRejectsReplacedModules(t *testing.T) {
	info := &debug.BuildInfo{Deps: []*debug.Module{{
		Path:    "example.com/mod",
		Version: "v1.0.0",
		Replace: &debug.Module{Path: "../mod"},
	}}}
	if _, err := linkedModules(info, filepath.Join("..", "..")); err == nil || !strings.Contains(err.Error(), "replaced module example.com/mod") {
		t.Fatalf("error = %v", err)
	}
}

// TestPackageBuiltExecutable packages a real build of cmd/daim, so the build
// information checks run against what the Go toolchain actually records.
func TestPackageBuiltExecutable(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cmd/daim")
	}
	commit, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Skip("no Git checkout:", err)
	}
	opts := Options{
		Checkout: filepath.Join("..", ".."),
		// A test runs inside a checkout that may have local changes.
		Kind:    "development",
		Version: "v0.0.0-test",
		Commit:  strings.TrimSpace(string(commit)),
		OutDir:  t.TempDir(),
	}
	opts.Executable = filepath.Join(t.TempDir(), "daim")
	build := exec.Command("go", "build", "-o", opts.Executable,
		"-ldflags", "-X main.version="+opts.Version+" -X main.commit="+opts.Commit, "../../cmd/daim")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	result, err := Package(opts)
	if err != nil {
		t.Fatal(err)
	}
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if result.Platform != platform || filepath.Base(result.Archive) != ArchiveName(opts.Version, platform)+".tar.gz" {
		t.Fatalf("result = %+v", result)
	}
	data, err := os.ReadFile(result.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := payload.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Identity.Version != opts.Version || manifest.Identity.Commit != opts.Commit {
		t.Fatalf("identity = %+v", manifest.Identity)
	}
	// The package carries daim's license and the license of every module the
	// executable links, as its build information lists them.
	info, err := buildinfo.ReadFile(opts.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Deps) == 0 {
		t.Fatal("the built executable links no modules")
	}
	noticed := map[string]bool{}
	for _, file := range manifest.Files {
		noticed[path.Dir(file.Path)] = true
		noticed[file.Path] = true
	}
	if !noticed[payload.LicensePath] {
		t.Errorf("package lacks %s", payload.LicensePath)
	}
	for _, dep := range info.Deps {
		if dir := path.Join(payload.NoticesPath, dep.Path); !noticed[dir] {
			t.Errorf("package has no license notice in %s", dir)
		}
	}
	unpacked, _ := extract(t, result.Archive, ArchiveName(opts.Version, platform))
	output, err := exec.Command(filepath.Join(unpacked, payload.BinaryPath), "version", "--json").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"version": "` + opts.Version + `"`, `"commit": "` + opts.Commit + `"`} {
		if !strings.Contains(string(output), want) {
			t.Fatalf("daim version --json = %s, want %s", output, want)
		}
	}
	opts.Kind = "release"
	opts.OutDir = t.TempDir()
	if manifest.Identity.Dirty {
		if _, err := Package(opts); err == nil || !strings.Contains(err.Error(), "modified checkout") {
			t.Fatalf("dirty release error = %v", err)
		}
	}
}
