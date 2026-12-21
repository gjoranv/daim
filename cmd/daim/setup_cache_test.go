package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/distribution/distributiontest"
	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/output"
	"github.com/gjoranv/daim/internal/testgit"
)

func TestSetupCLIAmbiguityKeepsConfigurationAbsentUntilBinding(t *testing.T) {
	for ambiguous, alias := range []string{"product", "common", "both"} {
		t.Run(alias, func(t *testing.T) {
			systemPath := os.Getenv("PATH")
			f := setupCLIEnv(t)
			t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
			if err := os.Remove(f.config); err != nil {
				t.Fatal(err)
			}
			selected := map[string]string{}
			for i, sc := range distributiontest.Defaults() {
				copies := 1
				if i == ambiguous || alias == "both" {
					copies = 2
				}
				for n := range copies {
					root := filepath.Join(f.home, "git", sc.Name+"-"+[]string{"one", "two"}[n])
					for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "config", "remote.origin.url", "https://" + sc.Repo}} {
						if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
							t.Fatalf("git: %v\n%s", err, output)
						}
					}
					writeCorpusFile(t, filepath.Join(root, sc.Subpath, "guide.md"), "# Local default documentation\n")
					if sc.Role == "bundle" {
						writeCorpusFile(t, filepath.Join(root, "index.md"), "# Bundle contract\n")
						writeCorpusFile(t, filepath.Join(root, "daim.yaml"), "entry_types: [gotcha]\n")
						writeCorpusFile(t, filepath.Join(root, "routing-taxonomy.md"), "# Routing\n")
					}
					if (i == ambiguous || alias == "both") && n == 0 {
						selected[[]string{"product", "common"}[i]] = root
					}
				}
			}
			var output bytes.Buffer
			if err := runSetup(append(f.args(), "--preview"), strings.NewReader(""), &output); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "Recall configuration: "+f.config+" (blocked)") {
				t.Fatalf("preview did not identify blocked configuration: %s", output.String())
			}
			state := filepath.Join(f.home, ".local", "state", "daim")
			if _, err := os.Stat(state); !os.IsNotExist(err) {
				t.Fatal("preview wrote activation state")
			}
			output.Reset()
			setupErr := runSetup(f.args(), strings.NewReader(""), &output)
			if setupErr == nil {
				t.Fatal("ambiguous defaults did not fail setup")
			}
			for name := range selected {
				if strings.Count(setupErr.Error(), "select one with --bind-checkout "+name+"=PATH") != 1 {
					t.Errorf("ambiguity did not report exactly one binding instruction for %s: %v", name, setupErr)
				}
			}
			if strings.Contains(setupErr.Error(), "correct the configuration problem and run daim setup again") {
				t.Fatalf("ambiguity repeats its repair advice: %v", setupErr)
			}
			if _, err := os.Stat(f.config); !os.IsNotExist(err) {
				t.Fatal("ambiguity published partial configuration")
			}
			if _, err := os.Stat(filepath.Join(state, "setup.json")); err != nil {
				t.Fatal("ambiguity blocked skill activation")
			}
			if _, err := os.Stat(filepath.Join(state, "setup.pending.json")); !os.IsNotExist(err) {
				t.Fatal("configuration ambiguity left an activation journal")
			}
			boundArgs := f.args()
			for _, name := range []string{"product", "common"} {
				if path, ok := selected[name]; ok {
					boundArgs = append(boundArgs, "--bind-checkout", name+"="+path)
				}
			}
			if err := runSetup(boundArgs, strings.NewReader(""), &bytes.Buffer{}); err != nil {
				t.Fatalf("suggested binding could not complete setup: %v", err)
			}
			cfg, err := config.Load(f.config)
			if err != nil || len(cfg.Sources) != 2 {
				t.Fatalf("bound retry did not configure both defaults: %+v, %v", cfg, err)
			}
			for name, path := range selected {
				if cfg.Checkouts[name] != path {
					t.Errorf("bound retry selected %q for %s; want %q", cfg.Checkouts[name], name, path)
				}
			}
			before, _ := os.ReadFile(f.config)
			if err := runSetup(f.args(), strings.NewReader(""), &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(f.config)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("existing configuration was rediscovered or changed")
			}
		})
	}
}

func TestSetupCLIRepairsPartialConfigurationUsingPrintedInstructions(t *testing.T) {
	for _, failure := range []string{"failed", "busy"} {
		t.Run(failure, func(t *testing.T) {
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			systemPath := os.Getenv("PATH")
			f := setupCLIEnv(t)
			t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
			selected := filepath.Join(f.home, "recall config with ' quotes.yaml")
			t.Setenv("DAIM_CONFIG", selected)
			defaults := distributiontest.Defaults()
			cachetest.Publish(t, config.DefaultCacheDir, defaults[0], map[string]string{"guide.md": "# Surviving product documentation\n"})
			var writer *cache.Writer
			if failure == "busy" {
				store, err := cache.For(config.DefaultCacheDir, "common")
				if err != nil {
					t.Fatal(err)
				}
				writer, err = store.Lock()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if writer != nil {
						writer.Close()
					}
				})
			}
			var output bytes.Buffer
			err = runSetup(f.args(), strings.NewReader(""), &output)
			if writer != nil {
				writer.Close()
				writer = nil
			}
			verifyAndRepairSetup(t, f, git, selected, err, output.String())
		})
	}
}

func verifyAndRepairSetup(t *testing.T, f setupCLIFixture, git, selected string, setupErr error, transcript string) {
	t.Helper()
	if setupErr == nil || !strings.Contains(setupErr.Error(), "recall configuration incomplete") || strings.Contains(setupErr.Error(), "run daim setup again") {
		t.Fatalf("partial setup did not return a precise error: %v\n%s", setupErr, transcript)
	}
	for _, text := range []string{"Partial setup", "Recall sources ready: product-docs", "Recall sources skipped: common", "Skill activation complete"} {
		if !strings.Contains(transcript, text) {
			t.Errorf("partial result omits %q: %s", text, transcript)
		}
	}
	if strings.Contains(transcript, "Setup complete") {
		t.Fatal("partial setup claimed completion")
	}
	var recall, diagnostics bytes.Buffer
	if err := runQueryWithDiagnostics([]string{"--json", "Surviving product"}, &recall, &diagnostics); err != nil || !json.Valid(recall.Bytes()) || !strings.Contains(recall.String(), "product-docs:guide.md") {
		t.Fatalf("surviving default cannot recall: %v, %s", err, recall.String())
	}
	data, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	if err := runSetup(f.args(), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(selected)
	if err != nil || !bytes.Equal(data, again) {
		t.Fatal("rerun changed partial configuration")
	}
	prefix := "Add this declaration under sources: in " + selected + ":\n```yaml\n"
	_, rest, ok := strings.Cut(transcript, prefix)
	if !ok {
		t.Fatal("repair does not name the selected configuration")
	}
	declaration, rest, ok := strings.Cut(rest, "\n```\nThen run: ")
	if !ok {
		t.Fatal("repair declaration or command is missing")
	}
	command, _, _ := strings.Cut(rest, "\n")
	data = append(data, []byte(declaration+"\n")...)
	if err := os.WriteFile(selected, data, 0600); err != nil {
		t.Fatal(err)
	}
	remotes := filepath.Join(f.home, "remotes")
	testgit.FilteredRemote(t, git, filepath.Join(remotes, "team-bundle.git"), map[string]string{
		"index.md": "# Common contract\n", "daim.yaml": "entry_types: [gotcha]\n", "routing-taxonomy.md": "# Routing\n", "shared.md": "# Recovered shared knowledge\n"})
	testgit.UseLocalRemotes(t, f.home, remotes)
	// The shell expands the printed command into arguments. Invoke the CLI
	// handler with exactly those arguments to check quoting and path selection.
	parsed, err := exec.Command("/bin/sh", "-c", "daim() { printf '%s\\0' \"$@\"; }\n"+command).Output()
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(parsed), "\x00"), "\x00")
	if len(args) != 3 || args[0] != "sync" || args[1] != "--config" || args[2] != selected {
		t.Fatalf("printed sync command selected the wrong configuration: %q", args)
	}
	if err := runSync(args[1:], &bytes.Buffer{}); err != nil {
		t.Fatalf("printed sync command could not repair the source: %v", err)
	}
	var sources bytes.Buffer
	if err := runSources([]string{"--config", selected, "--json"}, &sources); err != nil {
		t.Fatal(err)
	}
	var summaries []output.SourceSummary
	if err := json.Unmarshal(sources.Bytes(), &summaries); err != nil || len(summaries) != 2 || summaries[1].Name != "common" || summaries[1].Status != "ready" || summaries[1].Editable {
		t.Fatalf("repair did not produce the declared read-only common source: %v, %s", err, sources.String())
	}
}

func TestSetupCLIReusesCachedDefaultsWithoutGitOrGh(t *testing.T) {
	f := setupCLIEnv(t)
	if err := os.Remove(f.config); err != nil {
		t.Fatal(err)
	}
	f.publishDefaultCaches(t)
	var preview bytes.Buffer
	if err := runSetup(append(f.args(), "--preview"), strings.NewReader(""), &preview); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(preview.String(), "Acquiring ") || !strings.Contains(preview.String(), "Acquire snapshot when applied: common") {
		t.Fatalf("preview did not remain offline: %s", preview.String())
	}
	if _, err := os.Stat(f.config); !os.IsNotExist(err) {
		t.Fatal("preview wrote configuration")
	}
	var completed bytes.Buffer
	if err := runSetup(f.args(), strings.NewReader(""), &completed); err != nil {
		t.Fatalf("setup needs a network tool for verified fresh snapshots: %v\n%s", err, completed.String())
	}
	if strings.Count(completed.String(), "Acquiring ") != 2 || !strings.Contains(completed.String(), "snapshot fresh") {
		t.Fatalf("missing acquisition progress: %s", completed.String())
	}
	var listing bytes.Buffer
	if err := runSources([]string{"--json"}, &listing); err != nil {
		t.Fatal(err)
	}
	var summaries []output.SourceSummary
	if err := json.Unmarshal(listing.Bytes(), &summaries); err != nil || len(summaries) != 2 {
		t.Fatalf("source listing = %s, %v", listing.String(), err)
	}
	for _, sc := range summaries {
		if sc.Status != "ready" || sc.Backend != "repository-cache" || sc.Editable || sc.ReadPath == "" || sc.Audience == "operator" {
			t.Fatalf("cached setup exposes an unsafe capture destination: %+v", sc)
		}
	}
	var recall, diagnostics bytes.Buffer
	if err := runQueryWithDiagnostics([]string{"--json", "Snapshot recall fixture"}, &recall, &diagnostics); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(recall.Bytes()) || !strings.Contains(recall.String(), "product-docs:guide.md") || !strings.Contains(recall.String(), "common:knowledge.md") {
		t.Fatalf("defaults cannot recall offline: %s", recall.String())
	}
	// Adding a personal bundle remains a user configuration edit. It must be
	// editable alongside the cached, read-only common bundle.
	personal := filepath.Join(f.home, "personal")
	writeCorpusFile(t, filepath.Join(personal, "index.md"), "# Personal contract\n")
	data, err := os.ReadFile(f.config)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("    - name: personal\n      audience: operator\n      role: bundle\n      path: "+personal+"\n")...)
	if err := os.WriteFile(f.config, data, 0600); err != nil {
		t.Fatal(err)
	}
	listing.Reset()
	if err := runSources([]string{"--json"}, &listing); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(listing.Bytes(), &summaries); err != nil || len(summaries) != 3 || !summaries[2].Editable || summaries[1].Editable {
		t.Fatalf("personal capture did not remain opt-in and local: %s, %v", listing.String(), err)
	}
	if err := runSetup(f.args(), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(f.config)
	if err != nil || !bytes.Equal(data, again) {
		t.Fatal("setup changed the user's optional personal configuration")
	}
}

func (f setupCLIFixture) publishDefaultCaches(t *testing.T) {
	t.Helper()
	for _, sc := range distributiontest.Defaults() {
		files := map[string]string{"guide.md": "---\ntitle: Cached product guide\n---\nSnapshot recall fixture.\n"}
		if sc.Role == "bundle" {
			files = map[string]string{"index.md": "# Contract\n", "daim.yaml": "entry_types: [gotcha]\n",
				"routing-taxonomy.md": "# Routing\n", "knowledge.md": "---\ntitle: Cached shared knowledge\n---\nSnapshot recall fixture.\n"}
		}
		cachetest.Publish(t, config.DefaultCacheDir, sc, files)
	}
}
