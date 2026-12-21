package main

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"
)

// stamp builds a fake toolchain build stamp with the given vcs settings.
func stamp(mainVersion string, settings map[string]string) func() (*debug.BuildInfo, bool) {
	info := &debug.BuildInfo{GoVersion: "go1.26"}
	info.Main.Version = mainVersion
	for k, v := range settings {
		info.Settings = append(info.Settings, debug.BuildSetting{Key: k, Value: v})
	}
	return func() (*debug.BuildInfo, bool) { return info, true }
}

// withLinkerVars sets the link-time variables for one test and restores them, so
// tests do not depend on how the test binary itself was built.
func withLinkerVars(t *testing.T, v, c, d string) {
	t.Helper()
	oldV, oldC, oldD := version, commit, buildDate
	version, commit, buildDate = v, c, d
	t.Cleanup(func() { version, commit, buildDate = oldV, oldC, oldD })
}

func TestBuildMetadataPrefersLinkerValues(t *testing.T) {
	withLinkerVars(t, "1.2.3", "deadbeef", "2026-07-31T00:00:00Z")
	meta := buildMetadata(stamp("v9.9.9", map[string]string{
		"vcs.revision": "stamped", "vcs.time": "2020-01-01T00:00:00Z",
	}))
	if meta.Version != "1.2.3" || meta.Commit != "deadbeef" || meta.Date != "2026-07-31T00:00:00Z" {
		t.Errorf("linker values should win over the build stamp, got %+v", meta)
	}
}

// The fallback is what makes the command useful on an ordinarily built binary:
// `go install ./cmd/daim` injects nothing, but the toolchain still stamps the
// commit, so the answer must not be "unknown".
func TestBuildMetadataFallsBackToBuildStamp(t *testing.T) {
	withLinkerVars(t, "", "", "")
	meta := buildMetadata(stamp("(devel)", map[string]string{
		"vcs.revision": "abc123", "vcs.time": "2026-07-30T10:00:00Z", "vcs.modified": "true",
	}))
	if meta.Commit != "abc123" {
		t.Errorf("commit = %q, want the stamped revision", meta.Commit)
	}
	if meta.Date != "2026-07-30T10:00:00Z" {
		t.Errorf("date = %q, want the stamped vcs time", meta.Date)
	}
	if !meta.Dirty {
		t.Error("a build from a modified tree should report dirty")
	}
	if meta.Version != "dev" {
		t.Errorf("version = %q; the (devel) placeholder says no more than the default", meta.Version)
	}
}

func TestBuildMetadataUsesPublishedModuleVersion(t *testing.T) {
	withLinkerVars(t, "", "", "")
	meta := buildMetadata(stamp("v0.3.0", nil))
	if meta.Version != "v0.3.0" {
		t.Errorf("version = %q, want the module version", meta.Version)
	}
}

func TestBuildMetadataDefaultsWithNoStampAtAll(t *testing.T) {
	withLinkerVars(t, "", "", "")
	meta := buildMetadata(func() (*debug.BuildInfo, bool) { return nil, false })
	if meta.Version != "dev" || meta.Commit != unknown || meta.Date != unknown {
		t.Errorf("want dev/unknown/unknown placeholders, got %+v", meta)
	}
	if meta.Platform == "" || meta.GoVersion == "" {
		t.Errorf("platform and go version come from the runtime, got %+v", meta)
	}
}

func TestRunVersionHumanAndJSON(t *testing.T) {
	withLinkerVars(t, "1.2.3", "deadbeef", "2026-07-31T00:00:00Z")

	var human bytes.Buffer
	if err := runVersion(nil, &human); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"daim 1.2.3", "deadbeef", "2026-07-31T00:00:00Z", "go"} {
		if !strings.Contains(human.String(), want) {
			t.Errorf("human output missing %q:\n%s", want, human.String())
		}
	}

	var asJSON bytes.Buffer
	if err := runVersion([]string{"--json"}, &asJSON); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"version": "1.2.3"`, `"commit": "deadbeef"`, `"platform"`} {
		if !strings.Contains(asJSON.String(), want) {
			t.Errorf("json output missing %q:\n%s", want, asJSON.String())
		}
	}
}

func TestRunVersionRejectsPositionalArguments(t *testing.T) {
	var out bytes.Buffer
	if err := runVersion([]string{"extra"}, &out); err == nil {
		t.Error("version takes no positional arguments")
	}
}
