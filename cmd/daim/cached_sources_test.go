package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
)

// cachedFixture configures a synchronized cached bundle, a cached
// documentation source that was never synchronized, and a query log, all in
// temporary directories.
type cachedFixture struct {
	t      *testing.T
	config string
}

func newCachedFixture(t *testing.T) *cachedFixture {
	t.Helper()
	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	common := config.Source{Name: "common", Audience: "team", Role: "bundle", Repo: "github.com/acme/common-bundle",
		Content: "files", Exclude: []string{"README.md"}}
	cachetest.Publish(t, cacheDir, common, map[string]string{
		"net/tls-termination.md": "---\ntype: decision\ntitle: Terminate TLS at the gateway\n---\nAll ingress terminates TLS at the gateway.\n",
		"routing-taxonomy.md":    "# Routing\n",
		"index.md":               "# Common\n",
	})
	path := filepath.Join(base, "config.yaml")
	contents := "cache_dir: " + cacheDir + "\nquery_log: " + filepath.Join(base, "queries.jsonl") + "\nsources:\n" +
		"  - {name: common, audience: team, role: bundle, repo: github.com/acme/common-bundle, content: files, exclude: [README.md]}\n" +
		"  - {name: product-docs, audience: team, role: docs, repo: github.com/acme/product, content: files, subpath: docs}\n"
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	// Reading never acquires content, so neither Git nor gh is reachable.
	t.Setenv("PATH", t.TempDir())
	return &cachedFixture{t: t, config: path}
}

func TestQueryRecallsFromSnapshotsWithoutFetching(t *testing.T) {
	f := newCachedFixture(t)
	var out, diagnostics bytes.Buffer
	if err := runQueryWithDiagnostics([]string{"--config", f.config, "--json", "gateway", "TLS"}, &out, &diagnostics); err != nil {
		t.Fatalf("query: %v", err)
	}
	var results struct {
		Hits []struct {
			ID string `json:"id"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(out.Bytes(), &results); err != nil || len(results.Hits) != 1 || results.Hits[0].ID != "common:net/tls-termination.md" {
		t.Fatalf("hits = %s, %v", out.String(), err)
	}
	if !strings.Contains(diagnostics.String(), `source "product-docs" is missing`) || !strings.Contains(diagnostics.String(), "run daim sync") {
		t.Fatalf("unsynchronized source diagnostic = %q", diagnostics.String())
	}
	out.Reset()
	if err := runGet([]string{"--config", f.config, "common:net/tls-termination.md"}, &out); err != nil || !strings.Contains(out.String(), "terminates TLS") {
		t.Fatalf("get = %q, %v", out.String(), err)
	}
}

func TestListEnumeratesASnapshot(t *testing.T) {
	f := newCachedFixture(t)
	var out bytes.Buffer
	if err := runList([]string{"--config", f.config, "common"}, &out); err != nil || !strings.Contains(out.String(), "common:net/tls-termination.md") {
		t.Fatalf("list = %q, %v", out.String(), err)
	}
}

// A cached bundle cannot be fixed locally, so lint applies only the checks
// every source gets; the same entry in a local bundle fails the bundle rules.
func TestLintChecksOnlyReferencesInACachedBundle(t *testing.T) {
	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	entry := "---\ntype: decision\ntitle: Terminate TLS at the gateway\n---\nAll ingress terminates TLS at the gateway.\n"
	cached := config.Source{Name: "common", Audience: "team", Role: "bundle", Repo: "github.com/acme/common-bundle", Content: "files"}
	cachetest.Publish(t, cacheDir, cached, map[string]string{"net/tls.md": entry})
	local := filepath.Join(base, "local")
	writeCorpusFile(t, filepath.Join(local, "net", "tls.md"), entry)
	for name, declaration := range map[string]string{
		"cached": "{name: common, audience: team, role: bundle, repo: github.com/acme/common-bundle, content: files}",
		"local":  "{name: common, audience: team, role: bundle, path: " + local + "}",
	} {
		path := filepath.Join(base, name+".yaml")
		if err := os.WriteFile(path, []byte("cache_dir: "+cacheDir+"\nsources:\n  - "+declaration+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := runLint([]string{"--config", path, "common"}, &out)
		if (err != nil) != (name == "local") {
			t.Fatalf("%s bundle lint = %v\n%s", name, err, out.String())
		}
	}
}
