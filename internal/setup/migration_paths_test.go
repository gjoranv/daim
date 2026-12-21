package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/payload"
)

func TestMigrationRejectsLegacyClaudeRootAlias(t *testing.T) {
	f := newTester(t)
	f.apply()
	legacy := filepath.Join(f.opts.Home, ".codex", "skills")
	if err := os.Symlink(agentRoot(f.opts.Home, "claude"), legacy); err != nil {
		t.Fatal(err)
	}
	f.opts.Migrate = true
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "legacy Codex and Claude") {
		t.Fatalf("legacy/Claude alias error = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("aliased legacy migration changed personal files")
	}
	// Removal only touches the recorded active paths and remains available.
	f.removeOptions()
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("the legacy alias blocked owned-link removal")
	}
}

func TestMigrationRejectsMovingActivationSource(t *testing.T) {
	for _, source := range []string{"checkout", "package", "stable package"} {
		for _, destination := range []string{"claude", "legacy codex", "source ancestor"} {
			t.Run(source+"/"+destination, func(t *testing.T) {
				f := newTester(t)
				var sourceRoot string
				if source == "checkout" {
					sourceRoot = f.checkout()
					f.opts.Prefix, f.opts.Checkout = "", sourceRoot
				} else if source == "stable package" {
					sourceRoot, _ = f.homebrew()
				} else {
					sourceRoot = f.opts.Prefix
				}
				skillsRoot := filepath.Join(sourceRoot, payload.SkillsPath)
				if source == "checkout" {
					skillsRoot = filepath.Join(sourceRoot, "skills")
				}
				root := agentRoot(f.opts.Home, "claude")
				if destination == "legacy codex" {
					root = filepath.Join(f.opts.Home, ".codex", "skills")
				}
				if destination == "source ancestor" {
					// The conflict contains the whole source, rather than one skill.
					container := filepath.Join(f.base, "container")
					if err := os.Mkdir(container, 0755); err != nil {
						t.Fatal(err)
					}
					moved := filepath.Join(container, "daim-recall")
					if err := os.Rename(sourceRoot, moved); err != nil {
						t.Fatal(err)
					}
					if source == "checkout" {
						f.opts.Checkout = moved
					} else if source == "stable package" {
						opt := filepath.Join(f.base, "brew", "opt", "daim")
						if err := os.Remove(opt); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(moved, opt); err != nil {
							t.Fatal(err)
						}
						f.opts.Prefix = opt
					} else {
						f.opts.Prefix = moved
						f.opts.Executable = filepath.Join(moved, payload.BinaryPath)
						t.Setenv("PATH", filepath.Join(moved, "bin"))
					}
					sourceRoot, skillsRoot = moved, container
				}
				if err := os.Symlink(skillsRoot, root); err != nil {
					t.Fatal(err)
				}
				f.opts.Migrate = true
				beforeHome, beforeSource := homeTree(t, f.opts.Home), homeTree(t, sourceRoot)
				plan := f.plan()
				if !strings.Contains(strings.Join(plan.Problems, "\n"), "activation source") || plan.Apply() == nil {
					t.Fatalf("source-moving migration accepted: %v", plan.Problems)
				}
				if !reflect.DeepEqual(beforeHome, homeTree(t, f.opts.Home)) || !reflect.DeepEqual(beforeSource, homeTree(t, sourceRoot)) {
					t.Fatal("refused migration changed personal files or the activation source")
				}
			})
		}
	}
}

func TestMigrationPreservesOrdinaryLinksThroughAliasedRoots(t *testing.T) {
	for _, source := range []string{"checkout", "package"} {
		t.Run(source, func(t *testing.T) {
			f := newTester(t)
			sourceRoot := f.opts.Prefix
			if source == "checkout" {
				sourceRoot = f.checkout()
				f.opts.Prefix, f.opts.Checkout = "", sourceRoot
			}
			manual := filepath.Join(f.base, "manual-skills")
			if err := os.Mkdir(manual, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(manual, agentRoot(f.opts.Home, "claude")); err != nil {
				t.Fatal(err)
			}
			selected, err := selectedSource(f.opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, skill := range payload.SupportedSkills() {
				if err := os.Symlink(selected.target(skill), filepath.Join(manual, skill)); err != nil {
					t.Fatal(err)
				}
			}
			before := homeTree(t, sourceRoot)
			f.opts.Migrate = true
			plan := f.apply()
			if len(plan.progress.Backups) != len(payload.SupportedSkills()) {
				t.Fatalf("manual link backups = %d", len(plan.progress.Backups))
			}
			for _, move := range plan.progress.Backups {
				if err := checkSnapshot(move.Destination, &move.Original); err != nil {
					t.Fatal("manual link was not preserved:", err)
				}
			}
			for _, link := range f.record().Links {
				if _, err := os.ReadFile(filepath.Join(link.Destination, "SKILL.md")); err != nil {
					t.Fatal("migrated skill is unavailable:", err)
				}
			}
			if !reflect.DeepEqual(before, homeTree(t, sourceRoot)) {
				t.Fatal("ordinary link migration changed the activation source")
			}
		})
	}
}

func TestMigrationRejectsMovingSourcePrefixLink(t *testing.T) {
	f := newTester(t)
	root := agentRoot(f.opts.Home, "claude")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(root, "daim-recall")
	if err := os.Symlink(f.opts.Prefix, prefix); err != nil {
		t.Fatal(err)
	}
	f.opts.Prefix, f.opts.Migrate = prefix, true
	before := homeTree(t, f.opts.Home)
	plan := f.plan()
	if !strings.Contains(strings.Join(plan.Problems, "\n"), "activation source") || plan.Apply() == nil {
		t.Fatalf("migration accepted moving the source prefix link: %v", plan.Problems)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("refused prefix-link migration changed personal files")
	}
}
