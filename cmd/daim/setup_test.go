package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/distribution/distributiontest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/payload"
	"github.com/gjoranv/daim/internal/testgit"
)

// supportedSkillCount is the number of skills one activation links for each
// agent, so the expected link counts follow the reviewed allowlist.
var supportedSkillCount = len(payload.SupportedSkills())

type setupCLIFixture struct {
	home, prefix, config string
}

func TestSetupCheckoutBindingHelpPreservesAliases(t *testing.T) {
	withSetupProfile(t)
	const examples = "common=PATH or product=PATH"
	var output bytes.Buffer
	if err := runSetup([]string{"--help"}, strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "bind "+examples+" for absent configuration") {
		t.Fatalf("checkout binding help = %s", output.String())
	}
	for _, want := range []string{"Initial terminal setup", "Enter uses a cache", "--preview, --yes, piped input", "home and its ancestors are excluded", "512 directories"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("setup help lacks %q: %s", want, output.String())
		}
	}
	for _, value := range []string{"product", "common=", "product-docs=/tmp/checkout", "unknown=/tmp/checkout"} {
		if err := runSetup([]string{"--bind-checkout", value}, strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "use "+examples) {
			t.Fatalf("invalid binding %q error = %v", value, err)
		}
	}
}

// Without organization defaults, setup activates the skills, creates no
// configuration, and explains how to configure a personal bundle.
func TestSetupCLIWithoutDefaultsExplainsPersonalBundle(t *testing.T) {
	f := setupCLIEnv(t)
	setupProfile = func() distribution.Setup { return distribution.Setup{} }
	absent := filepath.Join(f.home, "fresh", "config.yaml")
	var output bytes.Buffer
	if err := runSetup(append(f.args(), "--config", absent), strings.NewReader(""), &output); err != nil {
		t.Fatalf("setup without defaults: %v\n%s", err, output.String())
	}
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Fatalf("setup created configuration without defaults: %v", err)
	}
	for _, want := range []string{"daim init ~/git/daim-personal", "Then create " + absent, "Recall configuration not created", "Setup complete."} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("setup output lacks %q:\n%s", want, output.String())
		}
	}
	if err := runSetup([]string{"--help"}, strings.NewReader(""), &output); err != nil || !strings.Contains(output.String(), "this distribution has no default sources") {
		t.Errorf("binding help without defaults: %v", err)
	}
}

func TestSetupCLIInitialConfigurationPathPrecedence(t *testing.T) {
	for _, selection := range []string{"default", "environment", "flag"} {
		t.Run(selection, func(t *testing.T) {
			systemPath := os.Getenv("PATH")
			f := setupCLIEnv(t)
			t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
			root := filepath.Join(f.home, "elsewhere", "product")
			for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "config", "remote.origin.url", "git@github.com:acme/product.git"}} {
				if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git: %v\n%s", err, output)
				}
			}
			if err := os.MkdirAll(filepath.Join(root, "docs"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "docs", "guide.md"), []byte("# Product guide\n"), 0644); err != nil {
				t.Fatal(err)
			}
			args := append(f.args(), "--bind-checkout", "product="+root)
			want := filepath.Join(f.home, ".config", "daim", "config.yaml")
			switch selection {
			case "default":
				t.Setenv("DAIM_CONFIG", "")
			case "environment":
				want = filepath.Join(f.home, "environment.yaml")
				t.Setenv("DAIM_CONFIG", want)
			case "flag":
				want = filepath.Join(f.home, "flag.yaml")
				args = append(args, "--config", want)
			}
			var output bytes.Buffer
			if err := runSetup(append(args, "--preview"), strings.NewReader(""), &output); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "Recall configuration: "+want+" (acquire missing defaults before creation)") || !strings.Contains(output.String(), "checkout: product") {
				t.Fatalf("incomplete preview:\n%s", output.String())
			}
			if _, err := os.Lstat(want); !os.IsNotExist(err) {
				t.Fatal("preview wrote configuration")
			}
			output.Reset()
			if err := runSetup(args, strings.NewReader(""), &output); err == nil || !strings.Contains(err.Error(), "recall configuration incomplete") {
				t.Fatalf("missing common snapshot did not produce partial setup: %v", err)
			}
			cfg, err := config.Load(want)
			if err != nil || len(cfg.Sources) != 1 || cfg.Checkouts["product"] != root {
				t.Fatalf("created configuration = %+v, %v", cfg, err)
			}
			if data, err := os.ReadFile(f.config); err != nil || string(data) != "invalid recall config; keep these bytes\n" {
				t.Fatal("setup changed the unselected configuration")
			}
			var recall, diagnostics bytes.Buffer
			if err := runQueryWithDiagnostics([]string{"--config", want, "--json", "Product"}, &recall, &diagnostics); err != nil {
				t.Fatal(err)
			}
			if !json.Valid(recall.Bytes()) || !strings.Contains(recall.String(), "product-docs:guide.md") {
				t.Fatalf("initial configuration cannot recall documentation: %s", recall.String())
			}
		})
	}
}

func TestSetupCLIAndQuerySelectTheSameSymlinkParentPath(t *testing.T) {
	for _, relative := range []bool{false, true} {
		for _, existing := range []bool{false, true} {
			name := "absolute"
			if relative {
				name = "relative"
			}
			if existing {
				name += "-existing"
			}
			t.Run(name, func(t *testing.T) {
				systemPath := os.Getenv("PATH")
				f := setupCLIEnv(t)
				t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
				product := filepath.Join(f.home, "git", "product")
				for _, args := range [][]string{{"init", "-q", product}, {"-C", product, "config", "remote.origin.url", "https://github.com/acme/product"}} {
					if data, err := exec.Command("git", args...).CombinedOutput(); err != nil {
						t.Fatalf("git: %v\n%s", err, data)
					}
				}
				if err := os.MkdirAll(filepath.Join(product, "docs"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(product, "docs", "guide.md"), []byte("# Product guide\n"), 0644); err != nil {
					t.Fatal(err)
				}
				outside := filepath.Join(filepath.Dir(f.home), "outside")
				if err := os.MkdirAll(filepath.Join(outside, "child"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(outside, "child"), filepath.Join(f.home, "alias")); err != nil {
					t.Fatal(err)
				}
				selected := f.home + "/alias/../selected.yaml"
				if relative {
					selected = "home/alias/../selected.yaml"
				}
				actual := filepath.Join(outside, "selected.yaml")
				original := "# Preserve this configuration.\nsources:\n  - name: existing-docs\n    path: " + filepath.Join(product, "docs") + "\n    role: docs\n    audience: team\n"
				wantID := "product-docs:guide.md"
				if existing {
					if err := os.WriteFile(actual, []byte(original), 0644); err != nil {
						t.Fatal(err)
					}
					wantID = "existing-docs:guide.md"
				}
				setupErr := runSetup(append(f.args(), "--config", selected), strings.NewReader(""), &bytes.Buffer{})
				if existing {
					if setupErr != nil {
						t.Fatal(setupErr)
					}
				} else if setupErr == nil || !strings.Contains(setupErr.Error(), "recall configuration incomplete") {
					t.Fatalf("missing common source did not produce partial setup: %v", setupErr)
				}
				data, err := os.ReadFile(actual)
				if err != nil || (existing && string(data) != original) {
					t.Fatalf("selected configuration was not created or preserved: %v\n%s", err, data)
				}
				if _, err := os.Lstat(filepath.Join(f.home, "selected.yaml")); !os.IsNotExist(err) {
					t.Fatalf("setup used the lexically cleaned path: %v", err)
				}
				var recall, diagnostics bytes.Buffer
				if err := runQueryWithDiagnostics([]string{"--config", selected, "--caller", "agent", "--json", "Product"}, &recall, &diagnostics); err != nil {
					t.Fatal(err)
				}
				if !json.Valid(recall.Bytes()) || !strings.Contains(recall.String(), wantID) {
					t.Fatalf("query did not read the selected configuration: %s", recall.String())
				}
			})
		}
	}
}

func TestSetupCLIDiscoveryPathsResolveSymlinksBeforeParents(t *testing.T) {
	for _, option := range []string{"--bind-checkout", "--search-root"} {
		for _, spelling := range []string{"absolute", "relative", "home-relative"} {
			t.Run(option+"/"+spelling, func(t *testing.T) {
				systemPath := os.Getenv("PATH")
				f := setupCLIEnv(t)
				t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
				outside := filepath.Join(filepath.Dir(f.home), "outside")
				if err := os.MkdirAll(filepath.Join(outside, "child"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(outside, "child"), filepath.Join(f.home, "alias")); err != nil {
					t.Fatal(err)
				}
				want := filepath.Join(outside, "product")
				for _, root := range []string{want, filepath.Join(f.home, "product")} {
					for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "config", "remote.origin.url", "https://github.com/acme/product"}} {
						if data, err := exec.Command("git", args...).CombinedOutput(); err != nil {
							t.Fatalf("git: %v\n%s", err, data)
						}
					}
					if err := os.Mkdir(filepath.Join(root, "docs"), 0755); err != nil {
						t.Fatal(err)
					}
				}
				selected := f.home + "/alias/.."
				switch spelling {
				case "relative":
					selected = "home/alias/.."
				case "home-relative":
					selected = "~/alias/.."
				}
				if option == "--bind-checkout" {
					selected = "product=" + selected + "/product"
				}
				configPath := filepath.Join(f.home, "selected.yaml")
				args := append(f.args(), "--config", configPath, option, selected)
				var output bytes.Buffer
				if err := runSetup(append(args, "--preview"), strings.NewReader(""), &output); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(output.String(), "product: "+want) {
					t.Fatalf("preview selected a different checkout:\n%s", output.String())
				}
				if _, err := os.Lstat(configPath); !os.IsNotExist(err) {
					t.Fatal("preview created configuration")
				}
				if err := runSetup(args, strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "recall configuration incomplete") {
					t.Fatal(err)
				}
				cfg, err := config.Load(configPath)
				if err != nil || cfg.Checkouts["product"] != want {
					t.Fatalf("configured a different checkout: %+v, %v", cfg, err)
				}
			})
		}
	}
}

func TestSetupCLIUnresolvableBindingPreservesActivation(t *testing.T) {
	systemPath := os.Getenv("PATH")
	f := setupCLIEnv(t)
	t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
	product := filepath.Join(f.home, "product")
	for _, args := range [][]string{{"init", "-q", product}, {"-C", product, "config", "remote.origin.url", "https://github.com/acme/product"}} {
		if data, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v\n%s", err, data)
		}
	}
	if err := os.Mkdir(filepath.Join(product, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(f.home, "selected.yaml")
	var output bytes.Buffer
	err := runSetup(append(f.args(), "--config", configPath, "--bind-checkout", "product="+f.home+"/missing/../product"), strings.NewReader(""), &output)
	if err == nil || !strings.Contains(err.Error(), "skill activation committed; recall configuration failed") {
		t.Fatalf("invalid binding did not preserve activation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".local", "state", "daim", "setup.json")); err != nil {
		t.Fatal("invalid binding blocked activation:", err)
	}
	if _, err := os.Lstat(configPath); !os.IsNotExist(err) {
		t.Fatal("invalid binding created configuration")
	}
}

func TestSetupCLIRejectsInvalidDiscoveryOptions(t *testing.T) {
	f := setupCLIEnv(t)
	for _, args := range [][]string{
		{"--bind-checkout", "unknown=/tmp/repo"}, {"--bind-checkout", "product="},
		{"--bind-checkout", "product=/one", "--bind-checkout", "product=/two"},
		{"--remove", "--bind-checkout", "product=/tmp/repo"}, {"--remove", "--search-root", "/tmp/repos"},
	} {
		if err := runSetup(args, strings.NewReader(""), &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", args)
		}
		f.requireNoSetupWrites(t)
	}
}

func TestSetupCLIReportsCommittedActivationAndConfigurationFailure(t *testing.T) {
	systemPath := os.Getenv("PATH")
	f := setupCLIEnv(t)
	t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
	t.Setenv("DAIM_CONFIG", "")
	root := filepath.Join(f.home, "git", "product")
	for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "config", "remote.origin.url", "https://github.com/acme/product"}} {
		if data, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v\n%s", err, data)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(f.home, ".config")
	if err := os.Mkdir(parent, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0700) })
	var output bytes.Buffer
	err := runSetup(f.args(), strings.NewReader(""), &output)
	if err == nil || !strings.Contains(err.Error(), "run daim setup again") || !strings.Contains(err.Error(), "recall configuration failed") {
		t.Fatalf("configuration outcome = %v", err)
	}
	if !strings.Contains(output.String(), "Skill activation complete") || strings.Contains(output.String(), "Setup complete") {
		t.Fatalf("activation outcome:\n%s", output.String())
	}
	state := filepath.Join(f.home, ".local", "state", "daim")
	if _, err := os.Stat(filepath.Join(state, "setup.json")); err != nil {
		t.Fatal("activation was not committed")
	}
	if _, err := os.Lstat(filepath.Join(state, "setup.pending.json")); !os.IsNotExist(err) {
		t.Fatal("configuration failure left activation pending")
	}
}

// withSetupProfile makes setup offer the fictional organization's defaults
// for the rest of the test.
func withSetupProfile(t *testing.T) {
	t.Helper()
	previous := setupProfile
	setupProfile = distributiontest.Setup
	t.Cleanup(func() { setupProfile = previous })
}

func setupCLIEnv(t *testing.T) setupCLIFixture {
	t.Helper()
	withSetupProfile(t)
	withLinkerVars(t, "dev", strings.Repeat("a", 40), "2026-10-25T00:00:00Z")
	source, err := filepath.Abs(filepath.Join("..", "..", "internal", "payload", "testdata", "package"))
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := setupCLIFixture{home: filepath.Join(base, "home"), prefix: filepath.Join(base, "package")}
	f.config = filepath.Join(f.home, "config.yaml")
	copyTree(t, source, f.prefix)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(f.prefix, payload.BinaryPath)
	if err := os.WriteFile(installed, data, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(installed, 0755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(f.prefix, payload.ManifestPath)
	encoded, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := payload.Read(encoded)
	if err != nil {
		t.Fatal(err)
	}
	meta := buildMetadata(debug.ReadBuildInfo)
	manifest.BuildKind = "development"
	manifest.Identity = payload.Identity{Version: meta.Version, Commit: meta.Commit, Dirty: meta.Dirty}
	digest := sha256.Sum256(data)
	for i := range manifest.Files {
		if manifest.Files[i].Path == payload.BinaryPath {
			manifest.Files[i].SHA256 = hex.EncodeToString(digest[:])
		}
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, encoded, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.home, 0755); err != nil {
		t.Fatal(err)
	}
	testgit.BlockNetwork(t, f.home)
	if err := os.WriteFile(f.config, []byte("invalid recall config; keep these bytes\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".codex", ".claude"} {
		if err := os.Mkdir(filepath.Join(f.home, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HOME", f.home)
	t.Setenv("DAIM_CONFIG", f.config)
	t.Setenv("PATH", filepath.Join(f.prefix, "bin"))
	t.Chdir(base)
	return f
}

func (f setupCLIFixture) args() []string {
	return []string{"--package", f.prefix}
}

func (f setupCLIFixture) requireNoSetupWrites(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(f.home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 || entries[0].Name() != ".claude" || entries[1].Name() != ".codex" || entries[2].Name() != ".gitconfig" || entries[3].Name() != "config.yaml" {
		t.Fatalf("unexpected personal writes: %v", entries)
	}
}

func TestSetupCLIRejectsConflictingOptionsWithoutWrites(t *testing.T) {
	f := setupCLIEnv(t)
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"remove-package", []string{"--remove", "--package", f.prefix}, "apply to activation, not --remove"},
		{"remove-checkout", []string{"--remove", "--checkout", f.prefix}, "apply to activation, not --remove"},
		{"remove-migrate", []string{"--remove", "--migrate"}, "apply to activation, not --remove"},
		{"package-checkout", []string{"--package", f.prefix, "--checkout", f.prefix}, "--package and --checkout cannot be combined"},
		{"preview-yes", []string{"--preview", "--yes"}, "--preview and --yes cannot be combined"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := runSetup(test.args, strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v; want %q", err, test.want)
			}
			f.requireNoSetupWrites(t)
			if entries, err := os.ReadDir(filepath.Join(f.home, ".claude")); err != nil || len(entries) != 0 {
				t.Fatalf("invalid options wrote Claude skills: %v %v", entries, err)
			}
			if entries, err := os.ReadDir(filepath.Join(f.home, ".codex")); err != nil || len(entries) != 0 {
				t.Fatalf("invalid options wrote Codex configuration: %v %v", entries, err)
			}
		})
	}
}

func TestSetupCLIPreviewAndNoninteractiveConfirmation(t *testing.T) {
	f := setupCLIEnv(t)
	var output bytes.Buffer
	if err := runSetup(append(f.args(), "--preview"), strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.String(), "\nlink ") != 2*supportedSkillCount || !strings.Contains(output.String(), f.config+" (unchanged)") {
		t.Fatalf("incomplete preview:\n%s", output.String())
	}
	f.requireNoSetupWrites(t)
	output.Reset()
	if err := runSetup(f.args(), strings.NewReader(""), &output); err != nil {
		t.Fatalf("additive unattended setup: %v", err)
	}
	if strings.Contains(output.String(), "Apply these changes?") {
		t.Fatal("additive setup prompted")
	}
	if err := runSetup([]string{"--remove"}, strings.NewReader("yes\n"), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "requires confirmation") {
		t.Fatalf("unattended removal error = %v", err)
	}
}

func TestSetupCLIActivatesAndRemovesAfterPackageDeletion(t *testing.T) {
	f := setupCLIEnv(t)
	if err := runSetup(append(f.args(), "--yes"), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{filepath.Join(f.home, ".agents", "skills"), filepath.Join(f.home, ".claude", "skills")} {
		for _, skill := range payload.SupportedSkills() {
			target, err := os.Readlink(filepath.Join(root, skill))
			if err != nil || target != filepath.Join(f.prefix, payload.SkillsPath, skill) {
				t.Fatalf("wrong activation: %q %v", target, err)
			}
		}
	}
	if err := os.RemoveAll(f.prefix); err != nil {
		t.Fatal(err)
	}
	if err := runSetup([]string{"--remove", "--yes"}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.config)
	if err != nil || string(data) != "invalid recall config; keep these bytes\n" {
		t.Fatalf("recall config changed: %v", err)
	}
	for _, root := range []string{filepath.Join(f.home, ".agents", "skills"), filepath.Join(f.home, ".claude", "skills")} {
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 0 {
			t.Fatalf("owned links remain: %v %v", entries, err)
		}
	}
}

func TestSetupConfirmationDefaultsToNo(t *testing.T) {
	for _, answer := range []string{"", "\n", "n\n", "anything\n", "y\n", "YES\n"} {
		got, err := confirmSetup(strings.NewReader(answer), &bytes.Buffer{})
		want := answer == "y\n" || answer == "YES\n"
		if err != nil || got != want {
			t.Errorf("answer %q: got %t, %v; want %t", answer, got, err, want)
		}
	}
}

func TestSetupCLIActivatesLiveCheckoutWithoutManifest(t *testing.T) {
	checkoutRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	systemPath := os.Getenv("PATH")
	f := setupCLIEnv(t)
	t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
	checkout := filepath.Join(filepath.Dir(f.home), "development")
	copyTree(t, filepath.Join(checkoutRoot, "skills"), filepath.Join(checkout, "skills"))
	allowlistDir := filepath.Join(checkout, "internal", "payload")
	if err := os.MkdirAll(allowlistDir, 0755); err != nil {
		t.Fatal(err)
	}
	for source, target := range map[string]string{
		filepath.Join(checkoutRoot, "go.mod"):                                       filepath.Join(checkout, "go.mod"),
		filepath.Join(checkoutRoot, "internal", "payload", "supported-skills.json"): filepath.Join(allowlistDir, "supported-skills.json"),
	} {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if output, err := exec.Command("git", "init", "--quiet", checkout).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, output)
	}
	args := []string{"--checkout", checkout}
	var output bytes.Buffer
	if err := runSetup(append(args, "--preview"), strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	f.requireNoSetupWrites(t)
	if !strings.Contains(output.String(), "Mutable skills: edits are live") {
		t.Fatal("checkout preview did not identify mutable skills")
	}
	if err := runSetup(append(args, "--yes"), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(f.home, ".agents", "skills", "daim-recall")
	if got, err := os.Readlink(destination); err != nil || got != filepath.Join(checkout, "skills", "daim-recall") {
		t.Fatalf("wrong live checkout target: %q %v", got, err)
	}
	// Matching manual links have the same targets but no recorded ownership.
	original, err := os.Lstat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.home, ".local", "state", "daim", "setup.json")); err != nil {
		t.Fatal(err)
	}
	var migration bytes.Buffer
	if err := runSetup(append(args, "--migrate", "--preview"), strings.NewReader(""), &migration); err != nil {
		t.Fatal(err)
	}
	if strings.Count(migration.String(), "\nbackup ") != 2*supportedSkillCount {
		t.Fatalf("matching manual links lacked backup moves: %s", migration.String())
	}
	if err := runSetup(append(args, "--migrate", "--yes"), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	backups := filepath.Join(f.home, ".local", "state", "daim", "setup-backups")
	operations, err := os.ReadDir(backups)
	if err != nil || len(operations) != 1 {
		t.Fatalf("checkout migration backup directories: %v, %v", operations, err)
	}
	entries, err := os.ReadDir(filepath.Join(backups, operations[0].Name()))
	if err != nil || len(entries) != 2*supportedSkillCount {
		t.Fatalf("checkout migration lost manual links: %v", err)
	}
	preserved := false
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		preserved = preserved || os.SameFile(original, info)
	}
	if !preserved {
		t.Fatal("migration did not preserve the original matching manual symlink")
	}
	if err := os.WriteFile(filepath.Join(checkout, "skills", "daim-recall", "SKILL.md"), []byte("live edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(destination, "SKILL.md")); err != nil || string(got) != "live edit\n" {
		t.Fatalf("live checkout edit unavailable: %v", err)
	}
}

func TestSetupCommandIsDispatched(t *testing.T) {
	command := exec.Command("go", "run", ".", "setup", "--help")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "package prefix") || !strings.Contains(string(output), "remove only recorded links") {
		t.Fatalf("setup --help: %v\n%s", err, output)
	}
}

func TestSetupCLIRequiresConfirmationForConflictMigration(t *testing.T) {
	f := setupCLIEnv(t)
	destination := filepath.Join(f.home, ".agents", "skills", "daim-recall")
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte("foreign skill\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := runSetup(append(f.args(), "--migrate"), strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "requires confirmation") {
		t.Fatalf("unattended migration error = %v", err)
	}
	if data, err := os.ReadFile(destination); err != nil || string(data) != "foreign skill\n" {
		t.Fatalf("unconfirmed migration changed its destination: %v", err)
	}
	if err := runSetup(append(f.args(), "--migrate", "--yes"), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(destination); err != nil {
		t.Fatal("confirmed migration did not activate the skill:", err)
	}
}

func TestSetupCLIRemovalInFreshHomeIsANoop(t *testing.T) {
	f := setupCLIEnv(t)
	var output bytes.Buffer
	if err := runSetup([]string{"--remove"}, strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	f.requireNoSetupWrites(t)
	if !strings.Contains(output.String(), "nothing to remove") || strings.Contains(output.String(), "Apply these changes?") {
		t.Fatalf("fresh removal output = %q", output.String())
	}
}
