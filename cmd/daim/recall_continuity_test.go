package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/output"
)

type recallFixture struct {
	t                  *testing.T
	base, docs, config string
}

func newRecallFixture(t *testing.T) *recallFixture {
	t.Helper()
	base := t.TempDir()
	f := &recallFixture{t: t, base: base, docs: filepath.Join(base, "docs"), config: filepath.Join(base, "config.yaml")}
	if err := os.Mkdir(f.docs, 0755); err != nil {
		t.Fatal(err)
	}
	f.configure("  - {name: docs, audience: team, role: docs, path: " + f.docs + "}\n")
	return f
}

func (f *recallFixture) configure(sources string) {
	f.t.Helper()
	text := "cache_dir: " + filepath.Join(f.base, "cache") + "\nquery_log: " + filepath.Join(f.base, "queries.jsonl") + "\nsources:\n" + sources
	if err := os.WriteFile(f.config, []byte(text), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *recallFixture) link(name, target string) {
	f.t.Helper()
	if err := os.Symlink(target, filepath.Join(f.docs, name)); err != nil {
		f.t.Fatal(err)
	}
}

func TestRecallSkipsRejectedFilesAndKeepsStrictValidation(t *testing.T) {
	for _, mode := range []string{"in-scope", "escape", "broken", "cycle", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			f := newRecallFixture(t)
			writeCorpusFile(t, filepath.Join(f.docs, "entry.md"), "---\ntitle: Safe entry\ntype: gotcha\napplies_to: [cloud]\n---\nSafe content.\n")
			target, want, status := "../outside.md", "symlinked Markdown entries are unsupported", "error"
			writeCorpusFile(t, filepath.Join(f.base, "outside.md"), "# Secret\nMust not be returned.\n")
			if mode == "in-scope" {
				target = "entry.md"
			} else if mode == "broken" {
				target = "missing.md"
			} else if mode == "cycle" {
				target = "rejected.md"
			}
			if mode == "unreadable" {
				if os.Geteuid() == 0 {
					t.Skip("root can read permission-denied files")
				}
				want = "cannot open scoped file"
				name := filepath.Join(f.docs, "rejected.md")
				writeCorpusFile(t, name, "# Secret\nMust not be returned.\n")
				if err := os.Chmod(name, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(name, 0600) })
			} else {
				f.link("rejected.md", target)
			}
			var out, diagnostics bytes.Buffer
			if err := runQueryWithDiagnostics([]string{"--config", f.config, "--json", "safe"}, &out, &diagnostics); err != nil {
				t.Fatal(err)
			}
			if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "docs:entry.md") || strings.Contains(out.String(), "rejected.md") || strings.Contains(out.String(), "Secret") {
				t.Fatalf("unsafe or invalid JSON: %s", out.String())
			}
			if text := diagnostics.String(); !strings.Contains(text, want) || !strings.Contains(text, "use a regular, readable file or exclude it from this source") || strings.Contains(text, "source \"docs\" is missing") || strings.Contains(text, "broken file link") || strings.Count(text, "\n") != 1 {
				t.Fatalf("file diagnostic = %q", text)
			}
			out.Reset()
			if err := runGet([]string{"--config", f.config, "docs:entry.md"}, &out); err != nil || !strings.Contains(out.String(), "Safe content") {
				t.Fatalf("unrelated file blocked direct get: %v, %s", err, out.String())
			}
			out.Reset()
			if err := runGet([]string{"--config", f.config, "docs:rejected.md"}, &out); err == nil || !strings.Contains(err.Error(), want) || out.Len() != 0 {
				t.Fatalf("rejected direct get = %v, %s", err, out.String())
			}
			if err := runLint([]string{"--config", f.config, "docs"}, &out); err == nil {
				t.Fatal("lint accepted an incomplete documentation corpus")
			}
			out.Reset()
			if err := runSources([]string{"--config", f.config, "--json"}, &out); err == nil {
				t.Fatal("source listing lost its strict failure status")
			}
			var summaries []output.SourceSummary
			if err := json.Unmarshal(out.Bytes(), &summaries); err != nil || len(summaries) != 1 || summaries[0].Status != status || summaries[0].Count != nil {
				t.Fatalf("source listing status changed: %s, %v", out.String(), err)
			}
			out.Reset()
			diagnostics.Reset()
			if err := runQueryWithDiagnostics([]string{"--config", f.config, "--type", "unknown"}, &out, &diagnostics); err != nil || !strings.Contains(out.String(), "observed types: gotcha") {
				t.Fatalf("filter hint rescanned rejected files: %v, %s", err, out.String())
			}
		})
	}
}

func TestRecallDistinguishesEmptyAndUnavailableSources(t *testing.T) {
	for _, mode := range []string{"empty", "missing", "cached", "no-sources", "invalid-config", "empty-and-cached"} {
		t.Run(mode, func(t *testing.T) {
			f := newRecallFixture(t)
			switch mode {
			case "missing":
				if err := os.Remove(f.docs); err != nil {
					t.Fatal(err)
				}
			case "cached":
				f.configure("  - {name: cached, audience: team, role: docs, repo: github.com/acme/notes, content: files}\n")
			case "no-sources":
				f.configure("  []\n")
			case "invalid-config":
				f.configure("  [\n")
			case "empty-and-cached":
				f.configure("  - {name: docs, audience: team, role: docs, path: " + f.docs + "}\n  - {name: cached, audience: team, role: docs, repo: github.com/acme/notes, content: files}\n")
			}
			var out, diagnostics bytes.Buffer
			err := runQueryWithDiagnostics([]string{"--config", f.config, "--json"}, &out, &diagnostics)
			if mode == "empty" || mode == "empty-and-cached" {
				if err != nil || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"total": 0`) {
					t.Fatalf("valid empty source = %v, %s", err, out.String())
				}
			} else if err == nil || out.Len() != 0 {
				t.Fatalf("unusable configuration succeeded: %v, %s", err, out.String())
			}
			if mode == "missing" || mode == "cached" || mode == "empty-and-cached" {
				if diagnostics.Len() == 0 {
					t.Fatal("skipped source had no repair hint")
				}
			} else if diagnostics.Len() != 0 {
				t.Fatalf("unexpected diagnostic: %q", diagnostics.String())
			}
		})
	}
}
