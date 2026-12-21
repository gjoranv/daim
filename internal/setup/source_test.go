package setup

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/payload"
)

func (f *tester) checkout() string {
	f.t.Helper()
	f.t.Setenv("PATH", filepath.Join(f.opts.Prefix, "bin")+string(os.PathListSeparator)+f.systemPath)
	root := filepath.Join(f.base, "checkout")
	f.write(filepath.Join(root, "go.mod"), "module github.com/gjoranv/daim\n\ngo 1.26\n")
	f.writeJSON(filepath.Join(root, "internal", "payload", "supported-skills.json"), payload.SupportedSkills())
	for _, skill := range payload.SupportedSkills() {
		f.write(filepath.Join(root, "skills", skill, "SKILL.md"), "live development skill\n")
		f.write(filepath.Join(root, "skills", skill, "assets", "example.md"), "live asset\n")
	}
	command := exec.Command("git", "init", "--quiet", root)
	if output, err := command.CombinedOutput(); err != nil {
		f.t.Fatalf("git init: %v\n%s", err, output)
	}
	return root
}

func TestCheckoutActivationPreservesTrailingWhitespace(t *testing.T) {
	for _, test := range []struct{ name, suffix string }{
		{"space", " "}, {"tab", "\t"}, {"newline", "\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			original := f.checkout()
			root := original + test.suffix
			if err := os.Rename(original, root); err != nil {
				t.Fatal(err)
			}
			f.opts.Prefix, f.opts.Checkout = "", root
			f.apply()
			links := f.record().Links
			if len(links) != len(payload.SupportedSkills()) {
				t.Fatalf("activation omitted skill links: %+v", links)
			}
			for _, link := range links {
				want := filepath.Join(root, "skills", link.Skill)
				got, err := os.Readlink(link.Destination)
				if err != nil || got != want || link.Source.Root != root || link.Target != want {
					t.Fatalf("activation lost checkout whitespace: %+v, target=%q, err=%v", link, got, err)
				}
			}
		})
	}
}

func TestCheckoutActivationReadsLiveEditsWithoutPackageRefresh(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := f.checkout()
	alias := filepath.Join(f.base, "checkout-alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	f.opts.Prefix, f.opts.Checkout = "", alias
	before := homeTree(t, f.opts.Home)
	plan := f.plan()
	var preview bytes.Buffer
	plan.Print(&preview)
	if !strings.Contains(preview.String(), "Mutable skills: edits are live") || !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("checkout preview omitted the mutable-source diagnostic or wrote personal files")
	}
	f.apply()
	link := f.record().Links[0]
	if link.Source.Kind != "checkout" || link.Source.Root != root || link.Target != filepath.Join(root, "skills", link.Skill) {
		t.Fatalf("checkout activation did not retain the resolved source: %+v", link)
	}
	original, _ := snapshot(f.destination())
	for path, contents := range map[string]string{"SKILL.md": "edited instructions\n", "assets/example.md": "edited supporting asset\n"} {
		f.write(filepath.Join(root, "skills", "daim-recall", path), contents)
		got, err := os.ReadFile(filepath.Join(f.destination(), path))
		if err != nil || string(got) != contents {
			t.Fatalf("live checkout edit unavailable at %s: %v", path, err)
		}
	}
	f.opts.Identity.Version = "rebuilt-development-cli"
	f.apply()
	if err := checkSnapshot(f.destination(), original); err != nil {
		t.Fatal("repeat activation replaced the live link:", err)
	}
	if len(f.record().Links) != supportedSkillCount {
		t.Fatal("supported skills were omitted")
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	f.opts.Checkout, f.opts.Remove = "", true
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("removal required the old checkout")
	}
}

func TestSourceSwitchRequiresExplicitBackupMigration(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := f.checkout()
	packageRoot := f.opts.Prefix
	f.apply()
	packageTarget, _ := os.Readlink(f.destination())
	f.opts.Prefix, f.opts.Checkout = "", root
	for _, next := range []string{"checkout", "package"} {
		before := homeTree(t, f.opts.Home)
		plan := f.plan()
		if len(plan.Problems) == 0 || plan.Apply() == nil || !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
			t.Fatal("source switch changed a link without explicit migration")
		}
		oldTarget, _ := os.Readlink(f.destination())
		f.opts.Migrate = true
		plan = f.apply()
		if len(plan.progress.Backups) != supportedSkillCount {
			t.Fatal("source switch did not back up the prior link")
		}
		if got, err := os.Readlink(plan.progress.Backups[0].Destination); err != nil || got != oldTarget {
			t.Fatalf("source switch lost the prior link: %q, %v", got, err)
		}
		if f.record().Links[0].Source.Kind != next {
			t.Fatalf("wrong recorded source: %+v", f.record().Links[0])
		}
		f.opts.Migrate = false
		f.opts.Checkout, f.opts.Prefix = "", packageRoot
	}
	if got, err := os.Readlink(f.destination()); err != nil || got != packageTarget {
		t.Fatalf("return to package source failed: %q %v", got, err)
	}
}

func TestCheckoutRecoveryRetainsSourceAndPostCreateEvidence(t *testing.T) {
	for _, point := range []string{"after-intent", "after-link-create", "after-progress", "after-ready", "after-record"} {
		t.Run(point, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			root := f.checkout()
			packageRoot := f.opts.Prefix
			f.opts.Prefix, f.opts.Checkout = "", root
			f.interruptAt(f.plan(), point)
			if point != "after-record" {
				if f.record() != nil {
					t.Fatal("unfinished operation published success")
				}
				f.opts.Prefix, f.opts.Checkout = packageRoot, ""
				before := homeTree(t, f.opts.Home)
				if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "resume source") {
					t.Fatalf("pending checkout operation accepted another source: %v", err)
				}
				if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
					t.Fatal("source mismatch changed personal files")
				}
				f.opts.Prefix, f.opts.Checkout = "", root
			}
			if point == "after-link-create" {
				if plan := f.plan(); len(plan.Problems) == 0 {
					t.Fatal("unproven checkout link was adopted")
				}
				f.opts.Migrate = true
			}
			f.apply()
			if got := f.record().Links; len(got) != supportedSkillCount || got[0].Source.Kind != "checkout" || got[0].Source.Root != root {
				t.Fatalf("wrong recovered ownership: %+v", got)
			}
		})
	}
}

func TestCheckoutRecoveryRejectsSourceSpecificTargetMismatch(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := f.checkout()
	f.opts.Prefix, f.opts.Checkout = "", root
	f.interruptAt(f.plan(), "after-progress")
	p := userPaths(f.opts.Home)
	pending, err := p.readJournal()
	if err != nil {
		t.Fatal(err)
	}
	pending.Created[0].Link.Target = filepath.Join(root, payload.SkillsPath, "daim-recall")
	pending.Created[0].Identity.Target = pending.Created[0].Link.Target
	f.writeJSON(p.pending, pending)
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "invalid recorded link paths") {
		t.Fatalf("checkout journal accepted a package-style target: %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("invalid journal caused writes")
	}
}

func TestCheckoutValidationRefusesInvalidSourcesBeforeWrites(t *testing.T) {
	for _, test := range []string{"subdirectory", "module", "allowlist", "missing skill", "symlink skill", "symlink asset"} {
		t.Run(test, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			root := f.checkout()
			f.opts.Prefix, f.opts.Checkout = "", root
			skillRoot := filepath.Join(root, "skills", "daim-recall")
			want := ""
			switch test {
			case "subdirectory":
				f.opts.Checkout = filepath.Join(root, "skills")
				want = "Git checkout root"
			case "module":
				f.write(filepath.Join(root, "go.mod"), "module example.org/unrelated\n")
				want = "must identify"
			case "allowlist":
				f.writeJSON(filepath.Join(root, "internal", "payload", "supported-skills.json"), []string{"daim-unsupported"})
				want = "supported skills differ"
			case "missing skill":
				if err := os.Remove(filepath.Join(skillRoot, "SKILL.md")); err != nil {
					t.Fatal(err)
				}
				want = "requires a regular SKILL.md"
			case "symlink skill", "symlink asset":
				name := skillRoot
				if test == "symlink asset" {
					name = filepath.Join(skillRoot, "assets", "example.md")
				}
				if err := os.Rename(name, name+"-saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(name+"-saved", name); err != nil {
					t.Fatal(err)
				}
				want = "without symlinks"
			}
			before := homeTree(t, f.opts.Home)
			if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("checkout validation error = %v; want %q", err, want)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("invalid source caused personal writes")
			}
		})
	}
}

func TestPackageVerificationRemainsRequiredWithCheckoutSupport(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.write(filepath.Join(f.opts.Prefix, payload.SkillsPath, "daim-recall", "SKILL.md"), "unhashed package edit\n")
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("package activation accepted an unhashed edit: %v", err)
	}
}
