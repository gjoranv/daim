package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// initFixture scaffolds one bundle of each shape and returns their roots plus a
// config that treats both as generated-catalog bundles. Each scaffolded root
// carries the vocabulary it declares, so linting it is the honest test of
// "clean out of the box".
func initFixture(t *testing.T) (cfgPath, bearing, deferring string) {
	t.Helper()
	base := t.TempDir()
	bearing = filepath.Join(base, "team-bundle")
	deferring = filepath.Join(base, "my-bundle")

	if err := runInit([]string{bearing}, &bytes.Buffer{}); err != nil {
		t.Fatalf("init contract-bearing: %v", err)
	}
	if err := runInit([]string{"--defer-contract", deferring}, &bytes.Buffer{}); err != nil {
		t.Fatalf("init contract-deferring: %v", err)
	}

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
		"sources:\n" +
		"  - {name: common, audience: team, role: bundle, path: " + bearing + ", reviewed: true, catalogs: generated}\n" +
		"  - {name: personal, audience: operator, role: bundle, path: " + deferring + ", reviewed: false, catalogs: generated}\n"
	cfgPath = filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath, bearing, deferring
}

// TestInitScaffoldsLintCleanBundles is the acceptance case for `daim init`:
// both bundle shapes pass lint with zero findings the moment they are created,
// with no editing and no first catalog run. A seed that needs a fix before it
// passes the tool's own gate is not a seed anyone should ship.
func TestInitScaffoldsLintCleanBundles(t *testing.T) {
	cfgPath, bearing, deferring := initFixture(t)

	for _, source := range []string{"common", "personal"} {
		findings, err := lintFindings(t, cfgPath, source)
		if err != nil || len(findings) != 0 {
			t.Errorf("lint %s on a fresh bundle = %v (%v), want zero findings", source, findings, err)
		}
	}
	if err := runLint([]string{"--config", cfgPath}, &bytes.Buffer{}); err != nil {
		t.Errorf("the all-sources sweep should be clean too: %v", err)
	}
	for _, root := range []string{bearing, deferring} {
		if _, err := os.Stat(filepath.Join(root, "daim.yaml")); err != nil {
			t.Errorf("init should create daim.yaml: %v", err)
		}
	}
	taxonomy, err := os.ReadFile(filepath.Join(bearing, "routing-taxonomy.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(taxonomy), "\n") {
		if !strings.HasPrefix(line, "  at: ") {
			continue
		}
		if _, err := time.Parse(time.RFC3339, strings.TrimPrefix(line, "  at: ")); err != nil {
			t.Errorf("init timestamp %q must be RFC 3339: %v", line, err)
		}
		return
	}
	t.Error("seeded taxonomy is missing generated.at")
}

// TestInitBundlesAreCatalogReady pins the other half of "ready for daim catalog":
// catalog accepts both shapes and changes nothing, because the seeded `## Entries`
// section already holds exactly what a run would generate. A first catalog that
// rewrote the file would put a diff in front of the operator before they had
// written anything.
func TestInitBundlesAreCatalogReady(t *testing.T) {
	cfgPath, bearing, deferring := initFixture(t)

	before := map[string]string{}
	for _, root := range []string{bearing, deferring} {
		for name, body := range readDir(t, root) {
			before[filepath.Join(root, name)] = body
		}
	}

	for _, source := range []string{"common", "personal"} {
		var buf bytes.Buffer
		if err := runCatalog([]string{"--config", cfgPath, source}, &buf); err != nil {
			t.Fatalf("catalog %s: %v", source, err)
		}
		if strings.Contains(buf.String(), "created ") {
			t.Errorf("catalog %s created a file; the scaffolding should have left none missing:\n%s", source, buf.String())
		}
	}

	for path, want := range before {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("daim catalog rewrote %s:\n--- before ---\n%s\n--- after ---\n%s", path, want, got)
		}
	}

	// The seeded catalog is not empty ceremony: the taxonomy entry is listed,
	// which is what makes a hand-written row worth pinning here.
	index, err := os.ReadFile(filepath.Join(bearing, "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), "(routing-taxonomy.md)") {
		t.Error("the contract-bearing catalog should list the seeded taxonomy entry")
	}
}

// TestInitUsageErrors covers the argument handling: exactly one directory, and
// an existing bundle is never written over.
func TestInitUsageErrors(t *testing.T) {
	base := t.TempDir()
	for _, args := range [][]string{{}, {filepath.Join(base, "a"), filepath.Join(base, "b")}} {
		if err := runInit(args, &bytes.Buffer{}); err == nil {
			t.Errorf("init %v should be a usage error", args)
		}
	}

	root := filepath.Join(base, "bundle")
	if err := runInit([]string{root}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	err := runInit([]string{root}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("re-running init over a scaffolded bundle should fail")
	}
	if !strings.Contains(err.Error(), "index.md") {
		t.Errorf("error = %q, want it to name the file that already exists", err)
	}
}

// readDir reads every regular file directly under root, keyed by base name.
func readDir(t *testing.T, root string) map[string]string {
	t.Helper()
	items, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, item := range items {
		if item.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, item.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[item.Name()] = string(data)
	}
	return out
}
