package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHintReadsLocalStateWithoutMutations(t *testing.T) {
	f := newTester(t)
	f.homebrew()
	before := homeTree(t, f.opts.Home)
	if got := Hint(f.opts.Home, f.opts.Executable); !strings.Contains(got, "run daim setup") {
		t.Fatalf("missing setup hint = %q", got)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("hint created personal state")
	}
	f.apply()
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("complete setup hint = %q", got)
	}
	record := f.record()
	record.LastSetupVersion, record.LastSetupCommit = "previous-build", strings.Repeat("b", 40)
	f.writeJSON(userPaths(f.opts.Home).record, record)
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("provenance-only difference demanded setup: %q", got)
	}
	if err := os.Remove(f.destination()); err != nil {
		t.Fatal(err)
	}
	if got := Hint(f.opts.Home, f.opts.Executable); !strings.Contains(got, "supported skills are missing") {
		t.Fatalf("missing supported skill hint = %q", got)
	}
}

func TestHintNamesDeveloperCommandAndRetiredSkills(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := f.checkout()
	f.opts.Prefix, f.opts.Checkout = "", root
	f.apply()
	f.retired(false)
	before := homeTree(t, f.opts.Home)
	if got := Hint(f.opts.Home, f.opts.Executable); !strings.Contains(got, "retired skill") || !strings.Contains(got, "daim setup --checkout "+quotePath(root)) {
		t.Fatalf("developer retired-skill hint = %q", got)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("retired-skill hint changed state")
	}
}

func TestHintDiagnosesMalformedAndNewerStateWithoutMutations(t *testing.T) {
	for _, contents := range []string{`{`, `{"schema_version":2,"setup_revision":1}`, `{"schema_version":1,"setup_revision":2}`} {
		t.Run(contents, func(t *testing.T) {
			f := newTester(t)
			f.write(filepath.Join(userPaths(f.opts.Home).state, "setup.json"), contents)
			before := homeTree(t, f.opts.Home)
			got := Hint(f.opts.Home, f.opts.Executable)
			if !strings.Contains(got, "state needs attention") || strings.Count(got, "\n") != 0 {
				t.Fatalf("malformed or newer-state diagnostic = %q", got)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("diagnostic rewrote incompatible state")
			}
		})
	}
}

func TestCommittedJournalDoesNotDemandAnotherSetup(t *testing.T) {
	f := newTester(t)
	f.interruptAt(f.plan(), "after-record")
	before := homeTree(t, f.opts.Home)
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("completed setup demanded another operation: %q", got)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("hint cleaned up a journal")
	}
}

func TestEmptyRemovalRecordSuppressesActivationHints(t *testing.T) {
	f := newTester(t)
	f.apply()
	f.removeOptions()
	f.apply()
	before := homeTree(t, f.opts.Home)
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("removal suggested reactivation: %q", got)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("inactive hint check changed state")
	}
	// Explicit activation still uses ordinary discovery and all supported skills.
	f.opts.Remove, f.opts.Prefix = false, filepath.Join(f.base, "package")
	f.apply()
	if len(f.record().Links) != 2*supportedSkillCount {
		t.Fatal("empty record prevented explicit setup")
	}
}

func TestFinalRetiredCleanupSuppressesNewAgentHints(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.apply()
	retired := f.retired(false)
	record := f.record()
	var remaining []Link
	for _, link := range record.Links {
		if link.Destination == retired {
			remaining = append(remaining, link)
		} else if err := os.Remove(link.Destination); err != nil {
			t.Fatal(err)
		}
	}
	record.Links = remaining
	f.writeJSON(userPaths(f.opts.Home).record, record)
	if err := os.Remove(filepath.Join(f.opts.Home, ".codex")); err != nil {
		t.Fatal(err)
	}
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("last retired links were not removed")
	}
	if err := os.Mkdir(filepath.Join(f.opts.Home, ".claude"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("retired cleanup suggested reactivation for a new agent: %q", got)
	}
}

func TestPendingHintUsesItsPackageSourceRatherThanOldCheckout(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := f.checkout()
	packageRoot := f.opts.Prefix
	f.opts.Prefix, f.opts.Checkout = "", root
	f.apply()
	f.opts.Prefix, f.opts.Checkout, f.opts.Migrate = packageRoot, "", true
	f.interruptAt(f.plan(), "after-intent")
	got := Hint(f.opts.Home, f.opts.Executable)
	if !strings.Contains(got, "daim setup --package "+quotePath(packageRoot)) || strings.Contains(got, "--checkout") {
		t.Fatalf("pending package hint was derived from old checkout links: %q", got)
	}
}

func TestPendingHintTakesPriorityOverInactiveRecordAndNamesCancellation(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	root := f.checkout()
	f.apply()
	f.removeOptions()
	f.apply()
	f.opts.Remove, f.opts.Checkout = false, root
	f.interruptAt(f.plan(), "after-progress")
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	got := Hint(f.opts.Home, f.opts.Executable)
	if !strings.Contains(got, "unavailable") || !strings.Contains(got, "--checkout "+quotePath(root)) || !strings.Contains(got, "cancel with daim setup --remove") {
		t.Fatalf("missing-source recovery hint = %q", got)
	}
	if _, err := Preview(f.opts); err == nil || strings.Contains(err.Error(), "switching sources") || !strings.Contains(err.Error(), "cancel") {
		t.Fatalf("missing checkout was misdiagnosed as switching sources: %v", err)
	}
	f.removeOptions()
	f.interruptAt(f.plan(), "after-intent")
	if got := Hint(f.opts.Home, f.opts.Executable); got != "unfinished setup; run daim setup --remove" {
		t.Fatalf("cancellation hint depended on the old checkout: %q", got)
	}
	f.apply()
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("completed cancellation suggested activation: %q", got)
	}
}

// A binary that is not part of a package may have had its skills linked by
// hand, and a bare daim setup cannot infer its package, so without setup
// state it gets no hint. A damaged package is still reported.
func TestHintWithoutSetupStateDependsOnThePackage(t *testing.T) {
	f := newTester(t)
	if got := Hint(f.opts.Home, f.opts.Executable); got != "" {
		t.Fatalf("binary outside a package got a hint: %q", got)
	}
	if got := Hint(f.opts.Home, filepath.Join(f.base, "missing", "daim")); got != "" {
		t.Fatalf("unresolvable binary got a hint: %q", got)
	}
	keg, opt := f.homebrew()
	if got := Hint(f.opts.Home, f.opts.Executable); !strings.Contains(got, "setup has not completed; run daim setup") {
		t.Fatalf("packaged binary hint = %q", got)
	}
	other := filepath.Join(filepath.Dir(keg), "0.0.9")
	if err := os.Mkdir(other, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(opt); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, opt); err != nil {
		t.Fatal(err)
	}
	if got := Hint(f.opts.Home, filepath.Join(keg, "bin", "daim")); !strings.Contains(got, "packaged daim needs attention") {
		t.Fatalf("damaged package hint = %q", got)
	}
}
