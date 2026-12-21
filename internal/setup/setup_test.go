package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/distribution/distributiontest"
	"github.com/gjoranv/daim/internal/payload"
	"github.com/gjoranv/daim/internal/testgit"
)

type tester struct {
	t          *testing.T
	opts       Options
	base       string
	systemPath string
}

// supportedSkillCount is the number of skills one activation links for each
// agent, so the expected link counts follow the reviewed allowlist.
var supportedSkillCount = len(payload.SupportedSkills())

func newTester(t *testing.T) *tester {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &tester{t: t, base: base, systemPath: os.Getenv("PATH")}
	prefix := filepath.Join(base, "package")
	err = filepath.WalkDir("../payload/testdata/package", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("../payload/testdata/package", name)
		if err != nil {
			return err
		}
		target := filepath.Join(prefix, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(prefix, payload.ManifestPath))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := payload.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	f.opts = Options{Home: filepath.Join(base, "home"), Prefix: prefix, Executable: filepath.Join(prefix, payload.BinaryPath),
		WorkingDir: filepath.Join(base, "work"), ConfigPath: filepath.Join(base, "existing-config.yaml"), Identity: manifest.Identity,
		Profile: distributiontest.Setup()}
	f.write(f.opts.ConfigPath, "sources: []\n")
	for _, dir := range []string{f.opts.Home, f.opts.WorkingDir, filepath.Join(f.opts.Home, ".codex"), filepath.Join(f.opts.Home, ".claude")} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(f.opts.Executable, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HOME", f.opts.Home)
	testgit.BlockNetwork(t, f.opts.Home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", filepath.Join(prefix, "bin"))
	return f
}

func (f *tester) codexOnly() {
	f.t.Helper()
	if err := os.RemoveAll(filepath.Join(f.opts.Home, ".claude")); err != nil {
		f.t.Fatal(err)
	}
}

func (f *tester) plan() *Plan {
	f.t.Helper()
	plan, err := Preview(f.opts)
	if err != nil {
		f.t.Fatal(err)
	}
	plan.hooks.acquire = fixtureUnavailableSnapshot
	return plan
}

func (f *tester) apply() *Plan {
	f.t.Helper()
	return f.applyPlan(f.plan())
}

func (f *tester) applyPlan(plan *Plan) *Plan {
	f.t.Helper()
	if len(plan.Problems) != 0 {
		f.t.Fatalf("conflicts: %v", plan.Problems)
	}
	// The fixture intentionally cannot acquire remote defaults. These tests
	// inspect activation or local configuration; acquisition tests check status.
	if err := plan.Apply(); err != nil && errors.Unwrap(err) != errDefaultSourceUnavailable {
		f.t.Fatal(err)
	}
	return plan
}

func (f *tester) record() *Record {
	f.t.Helper()
	record, err := userPaths(f.opts.Home).readRecord()
	if err != nil {
		f.t.Fatal(err)
	}
	return record
}

func (f *tester) destination() string {
	return filepath.Join(agentRoot(f.opts.Home, "codex"), "daim-recall")
}

func (f *tester) write(name, contents string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *tester) writeJSON(name string, value any) {
	f.t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(name, string(data))
}

func (f *tester) interruptAt(plan *Plan, point string) {
	f.t.Helper()
	plan.hooks.checkpoint = func(got string) error {
		if got == point {
			return fmt.Errorf("interrupted at %s", point)
		}
		return nil
	}
	if err := plan.Apply(); err == nil || !strings.Contains(err.Error(), "interrupted at "+point) {
		f.t.Fatalf("error = %v, want interruption at %s", err, point)
	}
}

func homeTree(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			result[name] = "directory"
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(name)
			result[name] = "link:" + target
			return err
		}
		data, err := os.ReadFile(name)
		result[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPreviewMakesNoPersonalWrites(t *testing.T) {
	f := newTester(t)
	before := homeTree(t, f.opts.Home)
	plan := f.plan()
	if len(plan.actions) != 2*supportedSkillCount || len(plan.Problems) != 0 {
		t.Fatalf("actions=%v conflicts=%v", plan.actions, plan.Problems)
	}
	if after := homeTree(t, f.opts.Home); !reflect.DeepEqual(before, after) {
		t.Fatal("preview wrote personal files")
	}
}

func TestActivationRepeatAndAllOwnedRemoval(t *testing.T) {
	f := newTester(t)
	config := filepath.Join(f.opts.Home, ".config", "daim", "config.yaml")
	unrelated := filepath.Join(agentRoot(f.opts.Home, "codex"), "unrelated", "SKILL.md")
	f.write(config, "unreadable as daim configuration; preserve verbatim\n")
	f.write(unrelated, "unrelated skill\n")
	f.apply()
	before := map[string]*identity{}
	for _, link := range f.record().Links {
		if !strings.HasPrefix(link.Target, f.opts.Prefix+"/") {
			t.Fatalf("wrong activation target: %+v", link)
		}
		before[link.Destination], _ = snapshot(link.Destination)
	}
	f.apply()
	for name, want := range before {
		if err := checkSnapshot(name, want); err != nil {
			t.Fatalf("repeat setup replaced a link: %v", err)
		}
	}
	f.opts.Remove, f.opts.Prefix = true, ""
	f.apply()
	if _, err := os.Lstat(f.destination()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("owned link not removed: %v", err)
	}
	if len(f.record().Links) != 0 || f.record().SetupRevision != 1 {
		t.Fatal("empty ownership history was not retained")
	}
	for path, want := range map[string]string{config: "unreadable as daim configuration; preserve verbatim\n", unrelated: "unrelated skill\n"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("personal file changed: %s: %v", path, err)
		}
	}
}

func TestRemovalWithoutPayloadPreservesChangedDestinations(t *testing.T) {
	f := newTester(t)
	f.apply()
	name := f.destination()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/foreign/target", name); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.opts.Prefix); err != nil {
		t.Fatal(err)
	}
	f.opts.Remove, f.opts.Prefix = true, ""
	f.apply()
	if target, err := os.Readlink(name); err != nil || target != "/foreign/target" {
		t.Fatalf("foreign link changed: %q %v", target, err)
	}
	if len(f.record().Links) != 1 {
		t.Fatal("changed destination should remain recorded but untouched")
	}
}

func TestForeignMatchingLinkRequiresMigration(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	if err := os.MkdirAll(filepath.Dir(f.destination()), 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.opts.Prefix, payload.SkillsPath, "daim-recall")
	if err := os.Symlink(target, f.destination()); err != nil {
		t.Fatal(err)
	}
	before := homeTree(t, f.opts.Home)
	plan := f.plan()
	if len(plan.Problems) == 0 || plan.Apply() == nil {
		t.Fatal("unowned matching target was adopted")
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("conflict refusal wrote personal files")
	}
	f.opts.Migrate = true
	plan = f.apply()
	if len(plan.progress.Backups) != 1 {
		t.Fatal("migration did not preserve the unowned link")
	}
	if got, err := os.Readlink(plan.progress.Backups[0].Destination); err != nil || got != target {
		t.Fatalf("backup target = %q: %v", got, err)
	}
}

func TestDirectoryAndLegacyMigrationPreserveAssets(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.write(filepath.Join(f.destination(), "assets", "user.md"), "personal edits\n")
	legacy := filepath.Join(f.opts.Home, ".codex", "skills", "daim-recall")
	if err := os.MkdirAll(filepath.Dir(legacy), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/old/checkout/daim-recall", legacy); err != nil {
		t.Fatal(err)
	}
	f.opts.Migrate = true
	plan := f.apply()
	if len(plan.progress.Backups) != 2 {
		t.Fatalf("backups = %v", plan.progress.Backups)
	}
	for _, move := range plan.progress.Backups {
		if within(move.Destination, agentRoot(f.opts.Home, "codex")) {
			t.Fatal("backup is in agent discovery")
		}
		if move.Source == f.destination() {
			data, err := os.ReadFile(filepath.Join(move.Destination, "assets", "user.md"))
			if err != nil || string(data) != "personal edits\n" {
				t.Fatalf("asset lost: %v", err)
			}
		} else if target, err := os.Readlink(move.Destination); err != nil || target != "/old/checkout/daim-recall" {
			t.Fatalf("legacy link lost: %v", err)
		}
	}
}

func TestBackupRecoveryAcrossInterruptionPoints(t *testing.T) {
	for _, point := range []string{"after-intent", "after-backup-rename", "after-progress"} {
		t.Run(point, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			f.opts.Migrate = true
			f.write(filepath.Join(f.destination(), "user.md"), "keep me\n")
			plan := f.plan()
			original, _ := snapshot(f.destination())
			f.interruptAt(plan, point)
			if f.record() != nil {
				t.Fatal("interruption recorded successful setup")
			}
			f.apply()
			move := plan.progress.Backups[0]
			if err := checkSnapshot(move.Destination, original); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(move.Destination, "user.md"))
			if err != nil || string(data) != "keep me\n" {
				t.Fatalf("backup contents changed: %v", err)
			}
		})
	}
}

func TestLinkRecoveryRequiresPostCreateEvidence(t *testing.T) {
	for _, point := range []string{"after-link-create", "after-progress", "before-record", "after-ready", "after-record"} {
		t.Run(point, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			f.interruptAt(f.plan(), point)
			original, _ := snapshot(f.destination())
			if point == "after-link-create" {
				plan := f.plan()
				if len(plan.Problems) == 0 || plan.Apply() == nil {
					t.Fatal("creation without durable evidence was adopted")
				}
				f.opts.Migrate = true
				plan = f.apply()
				if err := checkSnapshot(plan.progress.Backups[0].Destination, original); err != nil {
					t.Fatal(err)
				}
			} else {
				f.apply()
				if err := checkSnapshot(f.destination(), original); err != nil {
					t.Fatal("recovery replaced a proven link:", err)
				}
			}
			if len(f.record().Links) != supportedSkillCount {
				t.Fatal("recovery lost ownership")
			}
		})
	}
}

func TestCommittedJournalDoesNotBlockRemovalAfterUninstall(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-record")
	if len(f.record().Links) != supportedSkillCount {
		t.Fatal("successful record was not committed")
	}
	if err := os.RemoveAll(f.opts.Prefix); err != nil {
		t.Fatal(err)
	}
	f.opts.Prefix, f.opts.Remove = "", true
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("completed journal prevented cleanup without the old package")
	}
}

func TestInterruptedRemovalResumesWithoutPackage(t *testing.T) {
	f := newTester(t)
	f.apply()
	f.opts.Prefix, f.opts.Remove = "", true
	f.interruptAt(f.plan(), "after-progress")
	if len(f.record().Links) != 2*supportedSkillCount {
		t.Fatal("partial removal advanced successful ownership")
	}
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("removal did not finish")
	}
}

func TestCompatibilityAndMalformedStateRefuseWrites(t *testing.T) {
	for _, test := range []struct {
		filename, contents, want string
	}{
		{"setup.json", `{"schema_version":2,"setup_revision":1,"future":true}`, "compatible newer binary"},
		{"setup.json", `{"schema_version":1,"setup_revision":2}`, "compatible newer binary"},
		{"setup.pending.json", `{"schema_version":3,"setup_revision":1,"future":true}`, "compatible newer binary"},
		{"setup.pending.json", `{"schema_version":1,"setup_revision":2}`, "compatible newer binary"},
		{"setup.json", `{"schema_version":1}`, "invalid revisions"},
		{"setup.json", `{`, "read"},
	} {
		for _, remove := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/remove=%t", test.filename, test.contents, remove), func(t *testing.T) {
				f := newTester(t)
				f.opts.Remove = remove
				if remove {
					f.opts.Prefix = ""
				}
				f.write(filepath.Join(userPaths(f.opts.Home).state, test.filename), test.contents)
				before := homeTree(t, f.opts.Home)
				if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("error = %v, want %q", err, test.want)
				}
				if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
					t.Fatal("invalid state caused personal writes")
				}
			})
		}
	}
}

func TestInvalidRecordedPathsCannotRemoveForeignFiles(t *testing.T) {
	f := newTester(t)
	f.apply()
	record := f.record()
	victim := filepath.Join(f.opts.Home, "foreign")
	f.write(victim, "preserve me")
	record.Links[0].Destination = victim
	f.writeJSON(userPaths(f.opts.Home).record, record)
	f.opts.Prefix, f.opts.Remove = "", true
	if _, err := Preview(f.opts); err == nil {
		t.Fatal("invalid recorded destination was trusted")
	}
	if data, _ := os.ReadFile(victim); string(data) != "preserve me" {
		t.Fatal("foreign file changed")
	}
}

func TestStalePreviewCannotOverwriteNewDestination(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	plan := f.plan()
	f.write(f.destination(), "appeared after preview")
	before := homeTree(t, f.opts.Home)
	if err := plan.Apply(); err == nil || !strings.Contains(err.Error(), "changed since preview") {
		t.Fatalf("stale preview error = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("stale preview caused writes")
	}
}

func TestBackupNeverReplacesOccupiedDestination(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.opts.Migrate = true
	f.write(f.destination(), "original")
	plan := f.plan()
	backupPath := plan.progress.Backups[0].Destination
	plan.hooks.checkpoint = func(point string) error {
		if point == "after-intent" {
			f.write(backupPath, "occupied")
		}
		return nil
	}
	if err := plan.Apply(); err == nil {
		t.Fatal("occupied backup was replaced")
	}
	for name, want := range map[string]string{f.destination(): "original", backupPath: "occupied"} {
		if data, _ := os.ReadFile(name); string(data) != want {
			t.Fatalf("lost data at %s", name)
		}
	}
	if f.record() != nil {
		t.Fatal("failed backup recorded success")
	}
}

func TestCrossFilesystemBackupPreflightRefusesCopyFallback(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.opts.Migrate = true
	f.write(f.destination(), "original")
	plan := &Plan{opts: f.opts, paths: userPaths(f.opts.Home)}
	original, err := snapshot(f.destination())
	if err != nil {
		t.Fatal(err)
	}
	// Supply the identity that a source on a different filesystem would have.
	original.Device++
	before := homeTree(t, f.opts.Home)
	plan.addBackup(f.destination(), original)
	if len(plan.actions) != 0 || len(plan.Problems) != 1 || !strings.Contains(plan.Problems[0], "cross-filesystem") {
		t.Fatalf("cross-filesystem preflight: %v %v", plan.actions, plan.Problems)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("cross-filesystem refusal changed files")
	}
}

func TestPATHShadowingBlocksActivationButNotRemoval(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.apply()
	other := filepath.Join(f.base, "other-bin", "daim")
	f.write(other, "another executable\n")
	if err := os.Chmod(other, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(other))
	if plan := f.plan(); len(plan.Problems) == 0 || plan.Apply() == nil {
		t.Fatal("shadowed activation was allowed")
	}
	f.opts.Prefix, f.opts.Remove = "", true
	plan := f.apply()
	if len(plan.Warnings) == 0 || len(f.record().Links) != 0 {
		t.Fatal("removal should diagnose shadowing and still remove owned links")
	}
}

func TestProjectDuplicatesRequireManualMigration(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.opts.Migrate = true
	project := filepath.Join(f.opts.WorkingDir, ".agents", "skills", "daim-recall", "SKILL.md")
	f.write(project, "project skill")
	plan := f.plan()
	if len(plan.Problems) == 0 || plan.Apply() == nil {
		t.Fatal("project duplicate was ignored")
	}
	if data, _ := os.ReadFile(project); string(data) != "project skill" {
		t.Fatal("project skill changed")
	}
}

func TestSetupLockSerializesApplies(t *testing.T) {
	f := newTester(t)
	plan := f.plan()
	if err := mkdirDurable(plan.paths.state, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := lockFile(plan.paths.lock)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := plan.Apply(); err == nil || !strings.Contains(err.Error(), "another setup") {
		t.Fatalf("lock error = %v", err)
	}
	if f.record() != nil {
		t.Fatal("blocked apply recorded success")
	}
}

func TestStablePrefixSurvivesUpgradeAndCleanup(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	oldPackage := f.opts.Prefix
	stable := filepath.Join(f.base, "opt", "daim")
	if err := os.MkdirAll(filepath.Dir(stable), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(oldPackage, stable); err != nil {
		t.Fatal(err)
	}
	f.opts.Prefix, f.opts.Executable = stable, filepath.Join(stable, payload.BinaryPath)
	t.Setenv("PATH", filepath.Join(stable, "bin"))
	f.apply()
	linkBefore, _ := snapshot(f.destination())
	newPackage := filepath.Join(f.base, "package-v2")
	if err := os.Rename(oldPackage, newPackage); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stable); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(newPackage, stable); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(newPackage, payload.ManifestPath)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := payload.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Identity.Version = "v0.2.0"
	f.writeJSON(manifestPath, manifest)
	f.opts.Identity = manifest.Identity
	if _, err := os.ReadFile(filepath.Join(f.destination(), "SKILL.md")); err != nil {
		t.Fatal("activation stopped following opt:", err)
	}
	if f.record().LastSetupVersion != "v0.1.0" {
		t.Fatal("package replacement changed setup history")
	}
	f.plan()
	if f.record().LastSetupVersion != "v0.1.0" {
		t.Fatal("preview changed setup history")
	}
	f.apply()
	if f.record().LastSetupVersion != "v0.2.0" {
		t.Fatal("successful setup did not update provenance")
	}
	if err := checkSnapshot(f.destination(), linkBefore); err != nil {
		t.Fatal("upgrade replaced the stable activation link:", err)
	}
}

func TestRecoveryFreezesAgentsBeforeRediscovery(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-progress")
	if err := os.Mkdir(filepath.Join(f.opts.Home, ".claude"), 0755); err != nil {
		t.Fatal(err)
	}
	f.apply()
	if len(f.record().Links) != supportedSkillCount {
		t.Fatal("recovery widened the frozen operation")
	}
	if _, err := os.Stat(agentRoot(f.opts.Home, "claude")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery activated a newly discovered agent: %v", err)
	}
	f.apply()
	if len(f.record().Links) != 2*supportedSkillCount {
		t.Fatal("a later setup did not activate the new agent")
	}
}

func TestBackupRecoveryPreservesChangedSourceAndOccupiedBackup(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.opts.Migrate = true
	f.write(f.destination(), "original")
	plan := f.plan()
	f.interruptAt(plan, "after-intent")
	saved := filepath.Join(f.opts.Home, "original-saved-manually")
	if err := os.Rename(f.destination(), saved); err != nil {
		t.Fatal(err)
	}
	f.write(f.destination(), "replacement")
	f.write(plan.progress.Backups[0].Destination, "occupied backup")
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "recover manually") {
		t.Fatalf("ambiguous recovery error = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("ambiguous recovery changed user files")
	}
}

func TestUnselectedAgentDirectoryDoesNotBlockRemoval(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.apply()
	f.write(filepath.Join(f.opts.Home, ".claude", "skills"), "unrelated file")
	f.opts.Prefix, f.opts.Remove = "", true
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("unrelated agent root blocked scoped removal")
	}
}

func TestStateAndBackupsCannotOverlapAgentDiscovery(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := agentRoot(f.opts.Home, "codex")
	state := userPaths(f.opts.Home).state
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(root), 0755); err != nil {
		t.Fatal(err)
	}
	// The alternate case spelling aliases the state directory on default APFS.
	alternate := filepath.Join(filepath.Dir(state), strings.ToUpper(filepath.Base(state)))
	if _, err := os.Stat(alternate); err == nil {
		state = alternate
	}
	if err := os.Symlink(state, root); err != nil {
		t.Fatal(err)
	}
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "outside agent discovery") {
		t.Fatalf("overlapping state error = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("overlapping layout caused writes")
	}
}

func TestSymlinkedStateDirectoryIsPreserved(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	foreign := filepath.Join(f.base, "foreign-state")
	if err := os.Mkdir(foreign, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, filepath.Join(f.opts.Home, ".local")); err != nil {
		t.Fatal(err)
	}
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "without symlinks") {
		t.Fatalf("state symlink error = %v", err)
	}
	if entries, _ := os.ReadDir(foreign); len(entries) != 0 {
		t.Fatal("setup followed the state symlink")
	}
}
