package setup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/payload"
)

func (f *tester) homebrew() (string, string) {
	f.t.Helper()
	brew := filepath.Join(f.base, "brew")
	keg := filepath.Join(brew, "Cellar", "daim", "0.1.0")
	if err := os.MkdirAll(filepath.Dir(keg), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(f.opts.Prefix, keg); err != nil {
		f.t.Fatal(err)
	}
	opt := filepath.Join(brew, "opt", "daim")
	bin := filepath.Join(brew, "bin")
	for _, name := range []string{filepath.Dir(opt), bin} {
		if err := os.MkdirAll(name, 0755); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := os.Symlink(keg, opt); err != nil {
		f.t.Fatal(err)
	}
	f.opts.Executable = filepath.Join(bin, "daim")
	if err := os.Symlink(filepath.Join(opt, payload.BinaryPath), f.opts.Executable); err != nil {
		f.t.Fatal(err)
	}
	f.opts.Prefix = ""
	f.t.Setenv("PATH", bin)
	return keg, opt
}

func TestBareSetupInfersStableHomebrewPrefix(t *testing.T) {
	f := newTester(t)
	_, opt := f.homebrew()
	before := homeTree(t, f.opts.Home)
	plan := f.plan()
	if plan.RequiresConfirmation() || !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("additive preview prompted or changed personal files")
	}
	f.apply()
	for _, link := range f.record().Links {
		if link.Source.Root != opt || link.Target != filepath.Join(opt, payload.SkillsPath, link.Skill) {
			t.Fatalf("inferred activation did not retain opt: %+v", link)
		}
	}
}

func TestInferenceRejectsAnotherKegAndApplyTimeOptChanges(t *testing.T) {
	for _, when := range []string{"before-preview", "before-apply"} {
		t.Run(when, func(t *testing.T) {
			f := newTester(t)
			keg, opt := f.homebrew()
			// Keep the running path tied to the original executable even if opt moves.
			f.opts.Executable = filepath.Join(keg, payload.BinaryPath)
			var plan *Plan
			if when == "before-apply" {
				plan = f.plan()
			}
			other := filepath.Join(filepath.Dir(keg), "0.2.0")
			if err := os.Mkdir(other, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(opt); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, opt); err != nil {
				t.Fatal(err)
			}
			before := homeTree(t, f.opts.Home)
			var err error
			if plan == nil {
				_, err = Preview(f.opts)
			} else {
				err = plan.Apply()
			}
			if err == nil || !strings.Contains(err.Error(), "running executable's keg") {
				t.Fatalf("opt mismatch error = %v", err)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("opt mismatch caused personal writes")
			}
		})
	}
}

func TestNoAgentsAndNondefaultRootsMakeNoWrites(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "nondefault"}[custom], func(t *testing.T) {
			f := newTester(t)
			// Existing recall configuration isolates agent detection from source setup.
			f.opts.ConfigPath = filepath.Join(f.base, "config.yaml")
			f.write(f.opts.ConfigPath, "sources: []\n")
			if custom {
				t.Setenv("CODEX_HOME", filepath.Join(f.base, "custom-codex"))
				t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(f.base, "custom-claude"))
			} else {
				for _, name := range []string{".codex", ".claude"} {
					if err := os.Remove(filepath.Join(f.opts.Home, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := homeTree(t, f.opts.Home)
			plan := f.plan()
			if !plan.Inactive || len(plan.Warnings) == 0 {
				t.Fatal("missing agents lacked a diagnostic")
			}
			if err := plan.Apply(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("setup wrote into unused agent locations")
			}
		})
	}
}

func (f *tester) retired(changed bool) string {
	f.t.Helper()
	record := f.record()
	link := record.Links[0]
	link.Skill = "daim-retired"
	link.Destination = filepath.Join(agentRoot(f.opts.Home, link.Agent), link.Skill)
	link.Target = link.Source.target(link.Skill)
	if changed {
		f.write(link.Destination, "personal replacement\n")
	} else if err := os.Symlink(link.Target, link.Destination); err != nil {
		f.t.Fatal(err)
	}
	record.Links = append(record.Links, link)
	f.writeJSON(userPaths(f.opts.Home).record, record)
	return link.Destination
}

func TestInventoryReconciliationRequiresConfirmationForRetiredCleanup(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "owned", true: "changed"}[changed], func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			f.apply()
			name := f.retired(changed)
			plan := f.plan()
			if plan.RequiresConfirmation() == changed {
				t.Fatal("confirmation did not distinguish retired deletion from preservation")
			}
			f.apply()
			if changed {
				if data, _ := os.ReadFile(name); string(data) != "personal replacement\n" || len(f.record().Links) != supportedSkillCount+1 {
					t.Fatal("changed retired destination or ownership was lost")
				}
			} else if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) || len(f.record().Links) != supportedSkillCount {
				t.Fatalf("retired owned link was not cleaned up: %v", err)
			}
		})
	}
}

func TestRemovalAndRecoveryDoNotRecreateMissingAgentRoots(t *testing.T) {
	f := newTester(t)
	f.apply()
	f.opts.Remove, f.opts.Prefix = true, ""
	f.interruptAt(f.plan(), "after-progress")
	for _, name := range []string{".agents", ".codex", ".claude"} {
		if err := os.RemoveAll(filepath.Join(f.opts.Home, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(filepath.Dir(f.opts.Executable)); err != nil {
		t.Fatal(err)
	}
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("all-owned removal retained absent links")
	}
	for _, name := range []string{".agents", ".codex", ".claude"} {
		if _, err := os.Lstat(filepath.Join(f.opts.Home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("removal recreated %s: %v", name, err)
		}
	}
}

func TestActivationRecoveryUsesFrozenRootsDespiteDiscoveryChanges(t *testing.T) {
	f := newTester(t)
	f.interruptAt(f.plan(), "after-progress")
	if err := os.RemoveAll(filepath.Join(f.opts.Home, ".claude")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", filepath.Join(f.base, "new-codex-root"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(f.base, "new-claude-root"))
	f.apply()
	if len(f.record().Links) != 2*supportedSkillCount {
		t.Fatal("discovery changes blocked the frozen activation")
	}
}

func TestAgentAppearingAfterPreviewRequiresNewPlan(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	plan := f.plan()
	if err := os.Mkdir(filepath.Join(f.opts.Home, ".claude"), 0755); err != nil {
		t.Fatal(err)
	}
	before := homeTree(t, f.opts.Home)
	if err := plan.Apply(); err == nil || !strings.Contains(err.Error(), "changed since preview") {
		t.Fatalf("changed discovery error = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("stale discovery preview caused writes")
	}
}

func TestMissingSupportedInventoryIsAddedWithoutConfirmation(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.apply()
	record := f.record()
	missing := record.Links[0]
	if err := os.Remove(missing.Destination); err != nil {
		t.Fatal(err)
	}
	record.Links = record.Links[1:]
	f.writeJSON(userPaths(f.opts.Home).record, record)
	if f.plan().RequiresConfirmation() {
		t.Fatal("adding newly supported inventory required confirmation")
	}
	f.apply()
	if len(f.record().Links) != supportedSkillCount {
		t.Fatal("setup did not add all supported skills")
	}
}

func TestBackupRecoverySurvivesRemovedSourceParent(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.opts.Migrate = true
	f.write(filepath.Join(f.destination(), "user.md"), "preserved backup\n")
	plan := f.plan()
	f.interruptAt(plan, "after-backup-rename")
	if err := os.RemoveAll(agentRoot(f.opts.Home, "codex")); err != nil {
		t.Fatal(err)
	}
	f.apply()
	data, err := os.ReadFile(filepath.Join(plan.progress.Backups[0].Destination, "user.md"))
	if err != nil || string(data) != "preserved backup\n" || len(f.record().Links) != supportedSkillCount {
		t.Fatalf("backup recovery with missing source parent: %v", err)
	}
}

func TestRetiredCleanupDoesNotRequireRediscoveringTheAgent(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.apply()
	name := f.retired(false)
	if err := os.Remove(filepath.Join(f.opts.Home, ".codex")); err != nil {
		t.Fatal(err)
	}
	plan := f.plan()
	if plan.Inactive || !plan.RequiresConfirmation() {
		t.Fatal("retired cleanup was skipped or did not require confirmation")
	}
	f.interruptAt(plan, "after-progress")
	f.apply()
	if _, err := os.Lstat(name); !os.IsNotExist(err) || len(f.record().Links) != supportedSkillCount {
		t.Fatalf("retired cleanup required rediscovery: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.opts.Home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("retired cleanup recreated an agent configuration root: %v", err)
	}
}
