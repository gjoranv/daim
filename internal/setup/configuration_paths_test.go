package setup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func TestConfigurationRejectsLiteralSkillPathsBeforeMigration(t *testing.T) {
	for _, root := range []string{".claude/skills", ".agents/skills", ".codex/skills"} {
		t.Run(root, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.opts.Migrate = true
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			skill := filepath.Join(f.opts.Home, root, "daim-recall")
			if err := os.MkdirAll(filepath.Dir(skill), 0755); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(f.base, "manual-skill")
			if err := os.Mkdir(target, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, skill); err != nil {
				t.Fatal(err)
			}
			f.opts.ConfigPath = filepath.Join(skill, "config.yaml")
			before := homeTree(t, f.opts.Home)
			if _, err := Preview(f.opts); !errors.Is(err, errConfigurationOverlap) {
				t.Fatalf("literal skill path accepted: %v", err)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("rejected location changed personal files")
			}
		})
	}
}

func TestConfigurationRejectsAbsentLegacySkillPath(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.opts.ConfigPath = filepath.Join(f.opts.Home, ".codex", "skills", "daim-recall", "config.yaml")
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); !errors.Is(err, errConfigurationOverlap) {
		t.Fatalf("legacy skill path accepted: %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("rejected legacy location changed personal files")
	}
}

func TestConfigurationParentResolutionPreservesSymlinkDotDot(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "outside", "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "outside", "child"), filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(base, "outside"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolvedConfigurationParent(base + "/alias/../new/parent/config.yaml")
	if err != nil || got != filepath.Join(want, "new", "parent") {
		t.Fatalf("resolved parent = %q, %v", got, err)
	}
	if _, err := resolvedConfigurationParent(base + "/absent/../config.yaml"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing parent before .. was silently cleaned: %v", err)
	}
}

func TestConfigurationSymlinkDotDotDependencyBlocksBackup(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.Migrate = true
	skill := filepath.Join(agentRoot(f.opts.Home, "claude"), "daim-recall")
	outside := filepath.Join(f.base, "outside")
	if err := os.MkdirAll(filepath.Join(outside, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "child"), filepath.Join(skill, "via")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(outside, "config.yaml"), "sources: []\n")
	f.opts.ConfigPath = skill + "/via/../config.yaml"
	before := homeTree(t, f.opts.Home)
	p := f.plan()
	if !strings.Contains(strings.Join(p.Problems, "\n"), "would relocate recall configuration") {
		t.Fatalf("backup ignored the intermediate symlink: %v", p.Problems)
	}
	if err := p.Apply(); err == nil {
		t.Fatalf("backup moved a configuration dependency: %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("rejected backup changed personal files")
	}
}

func TestConfigurationDestinationChangesRespectActivationBoundary(t *testing.T) {
	for _, replacement := range []string{"state", "skill", "other-directory", "same-path-replacement"} {
		t.Run(replacement, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			parent := filepath.Join(f.opts.Home, "allowed")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(f.opts.Home, "config-parent")
			if err := os.Symlink(parent, alias); err != nil {
				t.Fatal(err)
			}
			f.opts.ConfigPath = filepath.Join(alias, "config.yaml")
			p := f.plan()
			target := filepath.Join(f.opts.Home, "elsewhere")
			switch replacement {
			case "state":
				target = userPaths(f.opts.Home).state
			case "skill":
				target = filepath.Join(agentRoot(f.opts.Home, "claude"), "daim-recall")
			case "same-path-replacement":
				if err := os.Rename(parent, parent+"-saved"); err != nil {
					t.Fatal(err)
				}
				target = parent
			}
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(alias); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, alias); err != nil {
				t.Fatal(err)
			}
			before := homeTree(t, f.opts.Home)
			err := p.Apply()
			if replacement == "state" || replacement == "skill" {
				if !errors.Is(err, errConfigurationOverlap) {
					t.Fatalf("overlapping destination accepted: %v", err)
				}
				if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
					t.Fatal("overlapping destination allowed personal writes")
				}
				return
			}
			want := "skill activation committed; recall configuration failed: " +
				"configuration destination changed since preview"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("configuration identity change did not preserve activation: %v", err)
			}
			f.requireCommittedActivation()
			for _, dir := range []string{parent, target} {
				if _, err := os.Lstat(filepath.Join(dir, "config.yaml")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("wrote configuration after destination drift: %v", err)
				}
			}
		})
	}
}

func TestConfigurationInspectionFailurePreservesActivation(t *testing.T) {
	for _, failure := range []string{"missing-parent", "unreadable-parent"} {
		t.Run(failure, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			parent := filepath.Dir(f.opts.ConfigPath)
			if err := os.MkdirAll(parent, 0700); err != nil {
				t.Fatal(err)
			}
			p := f.plan()
			wantErr := os.ErrNotExist
			if failure == "missing-parent" {
				if err := os.Remove(parent); err != nil {
					t.Fatal(err)
				}
			} else {
				wantErr = os.ErrPermission
				if err := os.Chmod(parent, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(parent, 0700) })
			}
			err := p.Apply()
			if !errors.Is(err, wantErr) || !strings.Contains(err.Error(), "skill activation committed; recall configuration failed") {
				t.Fatalf("configuration inspection failure blocked activation: %v", err)
			}
			f.requireCommittedActivation()
		})
	}
}

func TestConfigurationWritesStayInValidatedParent(t *testing.T) {
	for _, point := range []string{"before-config-directory-create", "before-config-temp-info", "before-config-publish"} {
		t.Run(point, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			parent := filepath.Join(f.opts.Home, "allowed")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(f.opts.Home, "config-parent")
			if err := os.Symlink(parent, alias); err != nil {
				t.Fatal(err)
			}
			f.opts.ConfigPath = filepath.Join(alias, "config.yaml")
			state := userPaths(f.opts.Home).state
			name := ".daim-config-123.tmp"
			if point == "before-config-temp-info" {
				for _, dir := range []string{parent, state} {
					f.write(filepath.Join(dir, name), configurationMarker+"preserved outside the selected parent\n")
					if err := os.Chmod(filepath.Join(dir, name), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			p := f.plan()
			p.hooks.checkpoint = func(got string) error {
				if got == point {
					if err := os.Remove(alias); err != nil {
						return err
					}
					return os.Symlink(state, alias)
				}
				return nil
			}
			f.applyPlan(p)
			f.requireCommittedActivation()
			if _, err := config.Load(filepath.Join(parent, "config.yaml")); err != nil {
				t.Fatalf("configuration was not published in the validated parent: %v", err)
			}
			for _, name := range []string{"config.yaml", ".daim-config.lock"} {
				if _, err := os.Lstat(filepath.Join(state, name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("wrote %s through redirected parent: %v", name, err)
				}
			}
			if point == "before-config-temp-info" {
				if _, err := os.Lstat(filepath.Join(parent, name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("left the owned temporary: %v", err)
				}
				if data, err := os.ReadFile(filepath.Join(state, name)); err != nil || !strings.Contains(string(data), "preserved outside") {
					t.Fatalf("cleanup followed the redirected parent: %q, %v", data, err)
				}
			}
		})
	}
}

func TestConfigurationDestinationIsCheckedDuringActivationRevalidation(t *testing.T) {
	for _, locked := range []bool{false, true} {
		name := "before-lock"
		if locked {
			name = "under-lock"
		}
		t.Run(name, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			parent := filepath.Join(f.opts.Home, "allowed")
			state := userPaths(f.opts.Home).state
			for _, dir := range []string{parent, state} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			alias := filepath.Join(f.opts.Home, "config-parent")
			if err := os.Symlink(parent, alias); err != nil {
				t.Fatal(err)
			}
			f.opts.ConfigPath = filepath.Join(alias, "config.yaml")
			p := f.plan()
			calls := 0
			p.hooks.beforeVerify = func() {
				calls++
				if calls == 1 && !locked || calls == 2 && locked {
					if err := os.Remove(alias); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(state, alias); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := p.Apply(); !errors.Is(err, errConfigurationOverlap) {
				t.Fatalf("activation accepted a redirected configuration destination: %v", err)
			}
			for _, name := range []string{"setup.json", "setup.pending.json", "config.yaml", ".daim-config.lock"} {
				if _, err := os.Lstat(filepath.Join(state, name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("activation wrote %s despite the redirected destination: %v", name, err)
				}
			}
		})
	}
}

func TestConfigurationRefusesReplacementOfMissingParent(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	p.hooks.checkpoint = func(point string) error {
		if point == "before-config-directory-create" {
			return os.Symlink(filepath.Join(".local", "state", "daim"), filepath.Join(f.opts.Home, ".config"))
		}
		return nil
	}
	if err := p.Apply(); err == nil {
		t.Fatal("accepted a replaced missing parent")
	}
	f.requireCommittedActivation()
	if _, err := os.Lstat(filepath.Join(userPaths(f.opts.Home).state, "daim")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created configuration directories inside setup state: %v", err)
	}
}

func TestBackupProtectsIntermediateConfigurationLinks(t *testing.T) {
	for _, absolute := range []bool{true, false} {
		name := "absolute"
		if !absolute {
			name = "relative"
		}
		t.Run(name, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.opts.Migrate = true
			skill := filepath.Join(agentRoot(f.opts.Home, "claude"), "daim-recall")
			target := filepath.Join(f.opts.Home, "external", "config.yaml")
			f.write(target, "sources: []\n")
			f.write(filepath.Join(skill, "manual.md"), "manual skill\n")
			middle := filepath.Join(skill, "through.yaml")
			link := func(target, name string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
					t.Fatal(err)
				}
				if !absolute {
					var err error
					target, err = filepath.Rel(filepath.Dir(name), target)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
			}
			link(target, middle)
			link(middle, f.opts.ConfigPath)
			before := homeTree(t, f.opts.Home)
			p := f.plan()
			if !strings.Contains(strings.Join(p.Problems, "\n"), "would relocate recall configuration") || p.Apply() == nil {
				t.Fatalf("moved intermediate configuration link: %v", p.Problems)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("rejected backup changed personal files")
			}
			f.configured()
		})
	}
}

func TestBackupRefusesUninspectableConfiguration(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.Migrate = true
	skill := filepath.Join(agentRoot(f.opts.Home, "claude"), "daim-recall")
	f.opts.ConfigPath = filepath.Join(skill, "private", "config.yaml")
	f.write(f.opts.ConfigPath, "sources: []\n")
	private := filepath.Dir(f.opts.ConfigPath)
	if err := os.Chmod(private, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(private, 0700) })
	if _, err := os.Lstat(f.opts.ConfigPath); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("fixture does not deny configuration inspection: %v", err)
	}
	p := f.plan()
	if !strings.Contains(strings.Join(p.Problems, "\n"), "inspect recall configuration before backup") || p.Apply() == nil {
		t.Fatalf("uninspectable configuration allowed a backup: %v", p.Problems)
	}
	if err := os.Chmod(private, 0700); err != nil {
		t.Fatal(err)
	}
	f.configured()
	if _, err := os.Lstat(userPaths(f.opts.Home).state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("blocked backup created setup state: %v", err)
	}
}
