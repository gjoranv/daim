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
	"github.com/gjoranv/daim/internal/output"
)

func TestSourcesExposesBackendCapabilitiesAndCacheAvailability(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "local")
	writeCorpusFile(t, filepath.Join(root, "entry.md"), "---\ntitle: Local entry\n---\nLocal body.\n")
	path := filepath.Join(base, "config.yaml")
	contents := "cache_dir: " + filepath.Join(base, "cache") + "\nsources:\n" +
		"  - {name: local, audience: team, role: docs, path: " + root + "}\n" +
		"  - {name: issues, audience: team, role: plans, repo: acme/notes}\n" +
		"  - {name: files, audience: team, role: docs, repo: github.com/acme/notes, content: files, subpath: docs}\n"
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSources([]string{"--config", path, "--json"}, &out); err == nil {
		t.Fatal("unsynchronized cached sources claimed availability")
	}
	var summaries []output.SourceSummary
	if err := json.Unmarshal(out.Bytes(), &summaries); err != nil || len(summaries) != 3 {
		t.Fatalf("sources array changed: %s, %v", out.String(), err)
	}
	local, issues, files := summaries[0], summaries[1], summaries[2]
	if local.Backend != "local" || !local.Editable || local.Path != root || local.ReadPath != root || local.Status != "ready" {
		t.Fatalf("local view metadata = %+v", local)
	}
	if issues.Backend != "issue-cache" || issues.Editable || issues.Status != "missing" || issues.Count != nil ||
		issues.ReadPath != "" || issues.CacheAgeSeconds != nil || !strings.Contains(issues.Error, "run daim sync") {
		t.Fatalf("unsynchronized issue mirror = %+v", issues)
	}
	if files.Backend != "repository-cache" || files.Editable || files.Content != "files" || files.Status != "missing" || files.Count != nil || files.ReadPath != "" ||
		!strings.Contains(files.Error, "run daim sync") {
		t.Fatalf("unsynchronized file view = %+v", files)
	}

	// A successful sync of an empty listing makes the mirror ready, with a
	// read path and a known refresh age.
	// After a successful sync both cached sources are ready, read-only, and
	// report where they read from and how old their content is.
	cachetest.Publish(t, filepath.Join(base, "cache"), config.Source{Name: "issues", Repo: "acme/notes", State: "all"}, nil)
	cachetest.Publish(t, filepath.Join(base, "cache"), config.Source{Name: "files", Repo: "github.com/acme/notes", Content: "files", Subpath: "docs"},
		map[string]string{"entry.md": "# Cached entry\n"})
	out.Reset()
	if err := runSources([]string{"--config", path, "--json"}, &out); err != nil {
		t.Fatalf("synchronized sources unavailable: %v\n%s", err, out.String())
	}
	if err := json.Unmarshal(out.Bytes(), &summaries); err != nil {
		t.Fatal(err)
	}
	issues, files = summaries[1], summaries[2]
	if issues.Status != "ready" || issues.Count == nil || *issues.Count != 0 || issues.ReadPath == "" || issues.CacheAgeSeconds == nil {
		t.Fatalf("synchronized empty issue mirror = %+v", issues)
	}
	if files.Status != "ready" || files.Editable || files.Count == nil || *files.Count != 1 || files.ReadPath == "" || files.CacheAgeSeconds == nil {
		t.Fatalf("synchronized file snapshot = %+v", files)
	}
}

func TestIssueDisplayShorteningIgnoresFileSources(t *testing.T) {
	cfg := &config.Config{Sources: []config.Source{
		{Name: "issues", Repo: "acme/notes", Content: "issues"},
		{Name: "files", Repo: "github.com/acme/notes", Content: "files"},
	}}
	if got := idShortener(cfg)("acme/notes#54/body"); got != "notes#54/body" {
		t.Fatalf("file source made issue display ambiguous: %s", got)
	}
	fileID := "files:folder/notes#reference.md"
	if got := idShortener(cfg)(fileID); got != fileID {
		t.Fatalf("file ID was shortened as an issue reference: %s", got)
	}
}
