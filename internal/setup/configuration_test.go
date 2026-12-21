package setup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigurationPreservesExistingFilesAndDiagnosesErrors(t *testing.T) {
	for _, kind := range []string{"valid", "invalid", "unreadable", "directory", "dangling-link"} {
		t.Run(kind, func(t *testing.T) {
			f := newDiscoveryTester(t)
			data := "# Keep comments and formatting\ncheckouts: {}\nsources: []\n"
			if kind == "invalid" {
				data = "unknown: invalid configuration\n"
			}
			f.write(f.opts.ConfigPath, data)
			switch kind {
			case "unreadable":
				if err := os.Chmod(f.opts.ConfigPath, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(f.opts.ConfigPath, 0600) })
			case "directory", "dangling-link":
				if err := os.Remove(f.opts.ConfigPath); err != nil {
					t.Fatal(err)
				}
				if kind == "directory" {
					if err := os.Mkdir(f.opts.ConfigPath, 0700); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Symlink("absent.yaml", f.opts.ConfigPath); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := snapshot(f.opts.ConfigPath)
			p := f.apply()
			if p.configuration.Create != nil {
				t.Fatal("existing configuration was selected for creation")
			}
			if err := checkSnapshot(f.opts.ConfigPath, before); err != nil {
				t.Fatal(err)
			}
			if kind == "valid" || kind == "invalid" {
				got, err := os.ReadFile(f.opts.ConfigPath)
				if err != nil || string(got) != data {
					t.Fatalf("configuration changed: %q, %v", got, err)
				}
			}
			if kind != "valid" && !strings.Contains(strings.Join(p.Warnings, "\n"), "preserve existing recall configuration") {
				t.Fatalf("missing repair diagnostic: %v", p.Warnings)
			}
		})
	}
}

func TestConfigurationCanInitializeWithoutAgents(t *testing.T) {
	f := newDiscoveryTester(t)
	for _, agent := range []string{".codex", ".claude"} {
		if err := os.RemoveAll(filepath.Join(f.opts.Home, agent)); err != nil {
			t.Fatal(err)
		}
	}
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.apply()
	if !p.Inactive || len(f.configured().Sources) != 1 || f.record() != nil {
		t.Fatal("configuration-only setup failed")
	}
	for _, agent := range []string{".codex", ".claude", ".agents"} {
		if _, err := os.Lstat(filepath.Join(f.opts.Home, agent)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("created unused agent %s", agent)
		}
	}
}

func TestConfigurationRevalidatesSelectedCheckouts(t *testing.T) {
	for _, change := range []string{"new-config", "new-match", "scope-removed", "origin-changed"} {
		t.Run(change, func(t *testing.T) {
			f := newDiscoveryTester(t)
			root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			p := f.plan()
			switch change {
			case "new-config":
				f.write(f.opts.ConfigPath, "user-owned concurrent file\n")
			case "new-match":
				f.repositoryCheckout(filepath.Join(f.opts.Home, "src", "product"), "https://github.com/acme/product")
			case "scope-removed":
				if err := os.RemoveAll(filepath.Join(root, "docs")); err != nil {
					t.Fatal(err)
				}
			case "origin-changed":
				f.git("-C", root, "config", "remote.origin.url", "https://github.com/other/product")
			}
			err := p.Apply()
			f.requireCommittedActivation()
			if change == "scope-removed" || change == "origin-changed" {
				if err == nil {
					t.Fatal("changed selected checkout was accepted")
				}
				if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("changed checkout was configured")
				}
			} else {
				if change == "new-config" && err != nil || change == "new-match" && !errors.Is(err, errDefaultSourceUnavailable) {
					t.Fatal(err)
				}
				if change == "new-config" {
					if data, _ := os.ReadFile(f.opts.ConfigPath); string(data) != "user-owned concurrent file\n" {
						t.Fatal("concurrent configuration changed")
					}
				} else if f.configured().Checkouts["product"] != root {
					t.Fatal("apply rediscovered checkouts instead of validating its selection")
				}
			}
		})
	}
}

func TestConfigurationPublicationDoesNotOverwriteConcurrentFile(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	p.hooks.checkpoint = func(point string) error {
		if point == "before-config-publish" {
			f.write(f.opts.ConfigPath, "concurrent owner\n")
		}
		return nil
	}
	if err := p.Apply(); err != nil {
		t.Fatalf("concurrent creation = %v", err)
	}
	if got, _ := os.ReadFile(f.opts.ConfigPath); string(got) != "concurrent owner\n" {
		t.Fatal("overwrote concurrent file")
	}
	f.requireCommittedActivation()
	f.apply()
	if got, _ := os.ReadFile(f.opts.ConfigPath); string(got) != "concurrent owner\n" {
		t.Fatal("recovery overwrote concurrent file")
	}
}

func TestActivationRecoveryDefersConfiguration(t *testing.T) {
	for _, point := range []string{"after-intent", "before-record", "after-ready", "after-record"} {
		t.Run(point, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.interruptAt(f.plan(), point)
			f.apply()
			f.requireCommittedActivation()
			if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("activation recovery expanded into configuration creation")
			}
			f.apply()
			f.configured()
		})
	}
}

func TestConfigurationPublicationCanRetryWithoutActivationState(t *testing.T) {
	for _, point := range []string{"before-config-publish", "after-config-publish"} {
		t.Run(point, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.withoutAgents()
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.interruptAt(f.plan(), point)
			if f.record() != nil {
				t.Fatal("configuration interruption wrote activation state")
			}
			f.apply()
			f.configured()
			entries, err := os.ReadDir(filepath.Dir(f.opts.ConfigPath))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".tmp") {
					t.Fatalf("leftover temporary %s", e.Name())
				}
			}
		})
	}
}

func TestConfigurationDirectorySyncFailurePreservesActivation(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	p.hooks.syncDirectory = func(dir string) error {
		if dir == filepath.Dir(f.opts.ConfigPath) {
			return errors.New("injected config directory sync failure")
		}
		return syncDir(dir)
	}
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "sync failure") {
		t.Fatalf("directory sync failure = %v", err)
	}
	f.requireCommittedActivation()
	f.configured()
	f.apply()
}

func TestCancellationDoesNotRequireConfigurationParent(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.interruptAt(f.plan(), "after-intent")
	f.write(filepath.Join(f.opts.Home, ".config"), "parent replaced by user\n")
	f.opts.Prefix, f.opts.Remove = "", true
	f.apply()
	if got, _ := os.ReadFile(filepath.Join(f.opts.Home, ".config")); string(got) != "parent replaced by user\n" {
		t.Fatal("cancellation touched configuration parent")
	}
}

func TestConfigurationInsideSetupStateIsRejectedBeforeWrites(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.opts.ConfigPath = userPaths(f.opts.Home).record
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "outside setup state") {
		t.Fatalf("state collision = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("configuration collision wrote files")
	}
}

func TestExistingConfigurationIsProtectedFromBackupMoves(t *testing.T) {
	for _, location := range []string{"state-alias", "skill-path", "skill-alias"} {
		t.Run(location, func(t *testing.T) {
			f := newDiscoveryTester(t)
			root := filepath.Join(agentRoot(f.opts.Home, "codex"), "daim-recall")
			f.opts.Migrate = true
			if location == "state-alias" {
				root = filepath.Join(userPaths(f.opts.Home).state, "config.yaml")
			}
			f.write(root, "user configuration\n")
			if location == "skill-path" {
				f.opts.ConfigPath = root
			} else {
				if err := os.MkdirAll(filepath.Dir(f.opts.ConfigPath), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(root, f.opts.ConfigPath); err != nil {
					t.Fatal(err)
				}
			}
			before := homeTree(t, f.opts.Home)
			p := f.plan()
			if location == "state-alias" {
				if err := p.Apply(); err != nil {
					t.Fatal(err)
				}
				if got, _ := os.ReadFile(root); string(got) != "user configuration\n" {
					t.Fatal("existing configuration in state directory changed")
				}
				return
			}
			if !strings.Contains(strings.Join(p.Problems, "\n"), "would relocate recall configuration") || p.Apply() == nil {
				t.Fatalf("unsafe backup was allowed: %v", p.Problems)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("overlap changed configuration")
			}
		})
	}
}

func TestActivationRecoveryProtectsConfigurationFromBackupMoves(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.Migrate = true
	root := filepath.Join(agentRoot(f.opts.Home, "claude"), "daim-recall")
	f.write(filepath.Join(root, "manual.md"), "manual skill\n")
	f.interruptAt(f.plan(), "after-intent")
	f.opts.ConfigPath = filepath.Join(root, "config.yaml")
	f.write(f.opts.ConfigPath, "sources: []\n")
	before := homeTree(t, f.opts.Home)
	p := f.plan()
	if !strings.Contains(strings.Join(p.Problems, "\n"), "would relocate recall configuration") || p.Apply() == nil {
		t.Fatalf("recovery moved configuration: %v", p.Problems)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("blocked recovery changed user files")
	}
}

func TestConfigurationCleanupSkipsVanishedFile(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	temp := filepath.Join(filepath.Dir(f.opts.ConfigPath), ".daim-config-123.tmp")
	f.write(temp, configurationMarker+"abandoned\n")
	if err := os.Chmod(temp, 0600); err != nil {
		t.Fatal(err)
	}
	p := f.plan()
	p.hooks.checkpoint = func(point string) error {
		if point == "before-config-temp-info" {
			return os.Remove(temp)
		}
		return nil
	}
	f.applyPlan(p)
	f.configured()
}

func TestConfigurationCleanupPreservesUnownedTemporaries(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	parent := filepath.Dir(f.opts.ConfigPath)
	files := map[string]string{
		".daim-config-123.tmp":   configurationMarker + "abandoned proposal\n",
		".daim-config-456.tmp":   "unrelated user data\n",
		".daim-config-notes.tmp": configurationMarker + "user notes\n",
		".daim-config-789.tmp":   configurationMarker + "public file\n",
	}
	for name, data := range files {
		f.write(filepath.Join(parent, name), data)
		if err := os.Chmod(filepath.Join(parent, name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(parent, ".daim-config-789.tmp"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, ".daim-config-101.tmp")
	if err := os.Symlink(".daim-config-456.tmp", link); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, ".daim-config-102.tmp")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := f.plan()
	if _, err := os.Lstat(filepath.Join(parent, ".daim-config-123.tmp")); err != nil {
		t.Fatal("preview cleaned a temporary")
	}
	f.applyPlan(p)
	if _, err := os.Lstat(filepath.Join(parent, ".daim-config-123.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("setup temporary was not cleaned")
	}
	for name, want := range files {
		if name == ".daim-config-123.tmp" {
			continue
		}
		if got, err := os.ReadFile(filepath.Join(parent, name)); err != nil || string(got) != want {
			t.Fatalf("changed foreign temporary %s", name)
		}
	}
	if got, err := os.Readlink(link); err != nil || got != ".daim-config-456.tmp" {
		t.Fatal("temporary symlink changed")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatal("temporary directory changed")
	}
}

func TestConfigurationPublicationSerializesCleanup(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	parent := filepath.Dir(f.opts.ConfigPath)
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := lockFile(filepath.Join(parent, ".daim-config.lock"))
	if err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(parent, ".daim-config-123.tmp")
	f.write(temp, configurationMarker+"active proposal\n")
	if err := os.Chmod(temp, 0600); err != nil {
		t.Fatal(err)
	}
	err = p.Apply()
	lock.Close()
	if err == nil {
		t.Fatal("configuration writer ignored lock")
	}
	if _, err := os.Lstat(temp); err != nil {
		t.Fatal("cleanup removed an active writer's file")
	}
	f.apply()
	f.configured()
}
