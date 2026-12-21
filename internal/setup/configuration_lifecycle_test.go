package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func (f *tester) withoutAgents() {
	f.t.Helper()
	for _, agent := range []string{".codex", ".claude"} {
		if err := os.RemoveAll(filepath.Join(f.opts.Home, agent)); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *tester) requireCommittedActivation() {
	f.t.Helper()
	record := f.record()
	if record == nil || len(record.Links) == 0 {
		f.t.Fatal("activation did not commit its owned links")
	}
	for _, link := range record.Links {
		if target, err := os.Readlink(link.Destination); err != nil || target != link.Target {
			f.t.Fatalf("activation link %s = %q, %v", link.Destination, target, err)
		}
	}
	if _, err := os.Lstat(userPaths(f.opts.Home).pending); !errors.Is(err, os.ErrNotExist) {
		f.t.Fatalf("activation journal remains: %v", err)
	}
}

func TestConfigurationOnlySetupPreservesLaterActivationHint(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.apply()
	f.configured()
	if f.record() != nil {
		t.Fatal("configuration-only setup wrote an activation record")
	}
	if _, err := os.Lstat(userPaths(f.opts.Home).pending); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("configuration-only setup wrote an activation journal")
	}
	if err := os.Mkdir(filepath.Join(f.opts.Home, ".claude"), 0755); err != nil {
		t.Fatal(err)
	}
	// The hint for a later agent applies to a packaged installation.
	f.homebrew()
	if hint := Hint(f.opts.Home, f.opts.Executable); !strings.Contains(hint, "setup has not completed") {
		t.Fatalf("later agent install hint = %q", hint)
	}
}

func TestConfigurationIgnoresUnrelatedDanglingAgentRoot(t *testing.T) {
	for _, existing := range []bool{true, false} {
		name := "absent"
		if existing {
			name = "existing"
		}
		t.Run(name, func(t *testing.T) {
			f := newDiscoveryTester(t)
			if err := os.RemoveAll(filepath.Join(f.opts.Home, ".codex")); err != nil {
				t.Fatal(err)
			}
			root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			data := "sources:\n  - name: product-docs\n    audience: team\n    role: docs\n    path: " + filepath.Join(root, "docs") + "\n"
			if existing {
				f.write(f.opts.ConfigPath, data)
			}
			if err := os.MkdirAll(filepath.Join(f.opts.Home, ".agents"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("gone", agentRoot(f.opts.Home, "codex")); err != nil {
				t.Fatal(err)
			}
			f.apply()
			f.requireCommittedActivation()
			f.apply()
			if existing {
				if got, err := os.ReadFile(f.opts.ConfigPath); err != nil || string(got) != data {
					t.Fatal("existing configuration changed")
				}
			} else {
				f.configured()
			}
		})
	}
}

func TestConfigurationFailureLeavesActivationCommitted(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	parent := filepath.Join(f.opts.Home, ".config")
	if err := os.Mkdir(parent, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0700) })
	err := f.plan().Apply()
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("configuration write error = %v", err)
	}
	f.requireCommittedActivation()
	if !strings.Contains(err.Error(), "activation") || !strings.Contains(err.Error(), "run daim setup again") {
		t.Fatalf("missing independent outcomes and retry instruction: %v", err)
	}
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	f.apply()
	f.configured()
}

func TestActivationRecoveryDoesNotRequireRecallCheckout(t *testing.T) {
	for _, failure := range []string{"moved", "missing-git"} {
		t.Run(failure, func(t *testing.T) {
			f := newDiscoveryTester(t)
			root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.interruptAt(f.plan(), "after-progress")
			if failure == "moved" {
				if err := os.Rename(root, filepath.Join(f.base, "moved-product")); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv("PATH", filepath.Dir(f.opts.Executable))
			}
			f.apply()
			f.requireCommittedActivation()
		})
	}
}

func TestMistypedBindingBlocksConfigurationButKeepsActivation(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
	f.opts.Bindings = map[string]string{"product": filepath.Join(f.opts.Home, "git", "clod")}
	p := f.plan()
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "binding") {
		t.Fatalf("mistyped binding error = %v", err)
	}
	f.requireCommittedActivation()
	if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("mistyped binding created partial configuration")
	}
}

func TestUnusableExplicitScopeBlocksConfigurationButKeepsActivation(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
	root := f.repositoryCheckout(filepath.Join(f.base, "product"), "https://github.com/acme/product")
	if err := os.RemoveAll(filepath.Join(root, "docs")); err != nil {
		t.Fatal(err)
	}
	f.opts.Bindings = map[string]string{"product": root}
	if err := f.plan().Apply(); err == nil || !strings.Contains(err.Error(), "binding") {
		t.Fatalf("unusable binding error = %v", err)
	}
	f.requireCommittedActivation()
	if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unusable explicit scope created partial configuration")
	}
}

func TestConfigurationOnlySetupSkipsActivationPATHCheck(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(git))
	f.apply()
	f.configured()
	if f.record() != nil {
		t.Fatal("configuration-only setup wrote an activation record")
	}
}

func TestDiscoveryForkAndHostAliasRemotes(t *testing.T) {
	for _, remote := range []string{"fork", "host-alias"} {
		for _, explicit := range []bool{false, true} {
			name := remote + "/automatic"
			if explicit {
				name = remote + "/explicit"
			}
			t.Run(name, func(t *testing.T) {
				f := newDiscoveryTester(t)
				root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
				origin := "git@github-acme:acme/product.git"
				if remote == "fork" {
					origin = "https://github.com/contributor/product.git"
					f.git("-C", root, "config", "remote.upstream.url", "https://github.com/acme/product.git")
				}
				f.git("-C", root, "config", "remote.origin.url", origin)
				if explicit {
					f.opts.Bindings = map[string]string{"product": root}
				}
				p := f.apply()
				if remote == "host-alias" && !explicit {
					if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("automatic discovery resolved an SSH host alias")
					}
					return
				}
				if f.configured().Checkouts["product"] != root {
					t.Fatal("checkout was not selected")
				}
				if remote == "host-alias" && !strings.Contains(strings.Join(p.Warnings, "\n"), "origin") {
					t.Fatal("explicit override did not name the remote")
				}
			})
		}
	}
}
