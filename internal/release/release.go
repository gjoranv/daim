// Package release builds the archives published for each daim release. The
// package layout and manifest belong to internal/payload; this package adds
// what only the release channel needs: build checks, naming, and archives.
package release

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/gjoranv/daim/internal/payload"
)

// Options describe one platform package. Version and Commit are the values
// passed to the linker; Executable is the built binary, which may target
// another platform than the one running this code.
type Options struct {
	Checkout   string
	Executable string
	Kind       string
	Version    string
	Commit     string
	OutDir     string
}

// Result names the files written for one platform.
type Result struct {
	Archive  string
	Manifest string
	Platform string
}

// Package assembles the payload for one built executable and writes its
// archive and a copy of its manifest to OutDir.
func Package(opts Options) (*Result, error) {
	info, err := buildinfo.ReadFile(opts.Executable)
	if err != nil {
		return nil, fmt.Errorf("read build information from %s: %w", opts.Executable, err)
	}
	identity, platform, err := inspect(info, opts.Version, opts.Commit)
	if err != nil {
		return nil, err
	}
	// Go counts untracked files as modifications, so build output written into
	// the checkout is enough to make a release binary report itself dirty.
	if opts.Kind == "release" && identity.Dirty {
		return nil, fmt.Errorf("executable was built from a modified checkout; keep build output outside the checkout")
	}
	notices, err := linkedModules(info, opts.Checkout)
	if err != nil {
		return nil, err
	}
	name := ArchiveName(opts.Version, platform)
	staging, err := os.MkdirTemp("", "daim-package-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)
	prefix := filepath.Join(staging, name)
	_, err = payload.Assemble(payload.Build{
		Checkout:   opts.Checkout,
		Executable: opts.Executable,
		Kind:       opts.Kind,
		Identity:   identity,
		Notices:    notices,
	}, prefix)
	if err != nil {
		return nil, err
	}
	result := &Result{
		Archive:  filepath.Join(opts.OutDir, name+".tar.gz"),
		Manifest: filepath.Join(opts.OutDir, name+".manifest.json"),
		Platform: platform,
	}
	if err := WriteArchive(prefix, name, result.Archive); err != nil {
		return nil, err
	}
	manifest, err := os.ReadFile(filepath.Join(prefix, payload.ManifestPath))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(result.Manifest, manifest, 0644); err != nil {
		return nil, err
	}
	return result, nil
}

// linkedModules finds the module cache directory of every module linked into
// the executable, so the package can carry their license notices. go mod
// download reports the directory, downloading a module that is not cached and
// checking the download against the checkout's go.sum; it does not rehash a
// module already in the cache.
func linkedModules(info *debug.BuildInfo, checkout string) ([]payload.Module, error) {
	if len(info.Deps) == 0 {
		return nil, nil
	}
	args := []string{"mod", "download", "-json"}
	for _, dep := range info.Deps {
		if dep.Replace != nil {
			return nil, fmt.Errorf("executable links replaced module %s; its license notices cannot be located", dep.Path)
		}
		args = append(args, dep.Path+"@"+dep.Version)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = checkout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// go mod download reports a module it cannot download in that module's
	// JSON object and exits nonzero, so read the objects before the status.
	out, runErr := cmd.Output()
	var modules []payload.Module
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var module struct {
			Path, Version, Dir, Error string
		}
		if err := decoder.Decode(&module); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("read go mod download output: %w", err)
		}
		if module.Error != "" {
			return nil, fmt.Errorf("locate module %s@%s: %s", module.Path, module.Version, module.Error)
		}
		modules = append(modules, payload.Module{Path: module.Path, Dir: module.Dir})
	}
	if runErr != nil {
		return nil, fmt.Errorf("locate linked modules: %w: %s", runErr, strings.TrimSpace(stderr.String()))
	}
	for _, module := range modules {
		if module.Dir == "" {
			return nil, fmt.Errorf("go mod download reported no directory for %s", module.Path)
		}
	}
	if len(modules) != len(info.Deps) {
		return nil, fmt.Errorf("go mod download located %d of %d linked modules", len(modules), len(info.Deps))
	}
	return modules, nil
}

// ArchiveName follows the Go release convention, without the tag's v:
// daim_0.1.0_darwin_arm64.
func ArchiveName(version, platform string) string {
	return "daim_" + strings.TrimPrefix(version, "v") + "_" + strings.ReplaceAll(platform, "/", "_")
}

// inspect derives the identity that the executable reports through
// `daim version`, without running it, so a cross-compiled binary can be
// checked on the build host. It mirrors buildMetadata in cmd/daim: version and
// commit come from the linker flags, and dirty always comes from the VCS stamp.
func inspect(info *debug.BuildInfo, version, commit string) (payload.Identity, string, error) {
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	// The toolchain omits -ldflags from the build information under -trimpath,
	// which would leave the version unverifiable without running the binary.
	if settings["-trimpath"] == "true" {
		return payload.Identity{}, "", fmt.Errorf("executable was built with -trimpath, which omits its linker flags from the build information")
	}
	flags := strings.Fields(settings["-ldflags"])
	for _, want := range []string{"main.version=" + version, "main.commit=" + commit} {
		i := slices.Index(flags, want)
		if i < 1 || flags[i-1] != "-X" {
			return payload.Identity{}, "", fmt.Errorf("executable was not linked with -X %s", want)
		}
	}
	if settings["vcs.revision"] != commit {
		return payload.Identity{}, "", fmt.Errorf("executable was built from commit %q, not %s; build from the checkout at that commit", settings["vcs.revision"], commit)
	}
	modified, ok := settings["vcs.modified"]
	if !ok {
		return payload.Identity{}, "", fmt.Errorf("executable has no VCS modification stamp")
	}
	if settings["GOOS"] == "" || settings["GOARCH"] == "" {
		return payload.Identity{}, "", fmt.Errorf("executable does not record its target platform")
	}
	identity := payload.Identity{Version: version, Commit: commit, Dirty: modified == "true"}
	return identity, settings["GOOS"] + "/" + settings["GOARCH"], nil
}
