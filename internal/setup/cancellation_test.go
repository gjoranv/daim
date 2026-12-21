package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func (f *tester) removeOptions() {
	f.opts.Remove, f.opts.Migrate = true, false
	f.opts.Prefix, f.opts.Checkout = "", ""
}

func TestFreshRemovalIsWriteFree(t *testing.T) {
	f := newTester(t)
	f.removeOptions()
	before := homeTree(t, f.opts.Home)
	plan := f.plan()
	if !plan.Inactive || plan.RequiresConfirmation() {
		t.Fatal("empty removal was not a no-op")
	}
	if err := plan.Apply(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("fresh removal wrote personal state")
	}
}

func TestPermissionFailureBeforeFirstLinkClearsFreshJournal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission refusal requires an unprivileged user")
	}
	f := newTester(t)
	root := agentRoot(f.opts.Home, "claude")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0755) })
	plan := f.plan()
	if err := plan.Apply(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("apply error = %v", err)
	}
	if pending, err := plan.paths.readJournal(); err != nil || pending != nil {
		t.Fatalf("unchanged failure retained a stuck journal: %v, %+v", err, pending)
	}
	if f.record() != nil {
		t.Fatal("unchanged failure published successful setup")
	}
	if err := os.RemoveAll(f.opts.Prefix); err != nil {
		t.Fatal(err)
	}
	f.removeOptions()
	f.apply()
	if f.record() != nil {
		t.Fatal("empty removal published a record")
	}
}

func TestPartialPermissionFailureCancelsWithoutActivationSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission refusal requires an unprivileged user")
	}
	f := newTester(t)
	root := agentRoot(f.opts.Home, "codex")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0755) })
	if err := f.plan().Apply(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("partial failure = %v", err)
	}
	p := userPaths(f.opts.Home)
	pending, err := p.readJournal()
	if err != nil || pending == nil || len(pending.Created) != supportedSkillCount {
		t.Fatalf("partial progress evidence = %+v, %v", pending, err)
	}
	if err := os.RemoveAll(f.opts.Prefix); err != nil {
		t.Fatal(err)
	}
	f.removeOptions()
	plan := f.plan()
	if !plan.RequiresConfirmation() {
		t.Fatal("cancellation did not require confirmation")
	}
	f.apply()
	if record := f.record(); record == nil || len(record.Links) != 0 {
		t.Fatalf("cancellation result = %+v", record)
	}
	if pending, err := p.readJournal(); err != nil || pending != nil {
		t.Fatalf("completed cancellation retained a journal: %v", err)
	}
}

func TestCancellationRetainsOriginalEvidenceAcrossInterruptions(t *testing.T) {
	for _, point := range []string{"after-intent", "after-progress", "after-link-remove", "after-ready", "after-record"} {
		t.Run(point, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			f.apply()
			oldRecord := f.record()
			root := f.checkout()
			f.opts.Prefix, f.opts.Checkout, f.opts.Migrate = "", root, true
			activation := f.plan()
			f.interruptAt(activation, "after-progress") // The old first link is backed up; new creation has not run.
			original, err := activation.paths.readJournal()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			f.removeOptions()
			removal := f.plan()
			f.interruptAt(removal, point)
			pending, err := removal.paths.readJournal()
			if err != nil || pending == nil || pending.SchemaVersion != journalSchema || pending.CancelledActivation == nil {
				t.Fatalf("missing versioned cancellation: %+v %v", pending, err)
			}
			if !reflect.DeepEqual(pending.CancelledActivation, original) {
				t.Fatal("original activation evidence was discarded")
			}
			if point != "after-record" && !reflect.DeepEqual(f.record(), oldRecord) {
				t.Fatal("cancellation published intermediate successful activation")
			}
			completed := f.apply()
			if len(f.record().Links) != 0 {
				t.Fatal("cancellation did not complete")
			}
			var preview, result bytes.Buffer
			removal.Print(&preview)
			completed.PrintCompletion(&result)
			if strings.Contains(preview.String(), "resume unfinished operation") || strings.Count(preview.String(), "cancel pending activation") != 1 {
				t.Fatalf("conflicting cancellation preview: %s", preview.String())
			}
			if !strings.Contains(result.String(), "Cancellation complete") || strings.Contains(result.String(), "Setup complete") {
				t.Fatalf("cancellation completion = %s", result.String())
			}
			for _, move := range original.Backups {
				if move.Done && (!strings.Contains(result.String(), move.Destination) || !strings.Contains(result.String(), move.Source) || !strings.Contains(result.String(), "not restored")) {
					t.Fatalf("completion omitted a retained backup: %s", result.String())
				}
			}
			for _, move := range original.Backups {
				if move.Done {
					if err := checkSnapshot(move.Destination, &move.Original); err != nil {
						t.Fatal("backup lost during cancellation:", err)
					}
				} else if got, err := snapshot(move.Destination); err != nil || got != nil {
					t.Fatal("cancellation performed an outstanding backup move")
				}
			}
		})
	}
}

func TestCaughtFailureAfterCreationRetainsUnjournaledEvidence(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission refusal requires an unprivileged user")
	}
	f := newTester(t)
	f.codexOnly()
	plan := f.plan()
	t.Cleanup(func() { _ = os.Chmod(plan.paths.state, 0700) })
	plan.hooks.checkpoint = func(point string) error {
		if point == "after-link-create" {
			return os.Chmod(plan.paths.state, 0500)
		}
		return nil
	}
	if err := plan.Apply(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("post-create journal failure = %v", err)
	}
	if err := os.Chmod(plan.paths.state, 0700); err != nil {
		t.Fatal(err)
	}
	pending, err := plan.paths.readJournal()
	if err != nil || pending == nil || len(pending.Created) != 0 {
		t.Fatalf("unrecorded successful creation evidence = %+v, %v", pending, err)
	}
	if _, err := os.Readlink(f.destination()); err != nil {
		t.Fatal("successful creation was lost:", err)
	}
	f.removeOptions()
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "no durable post-create identity") {
		t.Fatalf("creation gap was adopted: %v", err)
	}
}

func TestFailureToClearUnchangedJournalIsReported(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission refusal requires an unprivileged user")
	}
	f := newTester(t)
	f.codexOnly()
	root := agentRoot(f.opts.Home, "codex")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	plan := f.plan()
	if err := os.Chmod(root, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0755); _ = os.Chmod(plan.paths.state, 0700) })
	plan.hooks.checkpoint = func(point string) error {
		if point == "after-intent" {
			return os.Chmod(plan.paths.state, 0500)
		}
		return nil
	}
	if err := plan.Apply(); err == nil || !strings.Contains(err.Error(), "clear failed-operation journal") {
		t.Fatalf("journal-clear failure was not reported: %v", err)
	}
	if err := os.Chmod(plan.paths.state, 0700); err != nil {
		t.Fatal(err)
	}
	if pending, err := plan.paths.readJournal(); err != nil || pending == nil {
		t.Fatalf("failed cleanup discarded evidence: %v", err)
	}
}

func TestProvenCreatedLinkCancellationResumesAfterDeletion(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-progress")
	f.removeOptions()
	f.interruptAt(f.plan(), "after-link-remove")
	pending, err := userPaths(f.opts.Home).readJournal()
	if err != nil || pending.CancelledActivation == nil || len(pending.CancelledActivation.Created) != 1 {
		t.Fatalf("post-delete cancellation lost original creation evidence: %+v, %v", pending, err)
	}
	if f.record() != nil {
		t.Fatal("partial cancellation published an activation record")
	}
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("cancellation did not finish after its link was already absent")
	}
}

func TestCancellationPreservesChangedUncommittedDestinations(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-progress")
	if err := os.Remove(f.destination()); err != nil {
		t.Fatal(err)
	}
	f.write(f.destination(), "personal replacement\n")
	f.removeOptions()
	plan := f.plan()
	if !strings.Contains(strings.Join(plan.Warnings, "\n"), "preserve changed uncommitted") {
		t.Fatal("changed destination lacked a diagnostic")
	}
	f.apply()
	if data, _ := os.ReadFile(f.destination()); string(data) != "personal replacement\n" {
		t.Fatal("cancellation changed an uncommitted replacement")
	}
}

func TestCancellationRefusesCreationGapWithoutChangingEvidence(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-link-create")
	f.removeOptions()
	before := homeTree(t, f.opts.Home)
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "no durable post-create identity") || !strings.Contains(err.Error(), "recover-manually-without-losing-evidence") {
		t.Fatalf("uncertain ownership diagnostic = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("uncertain cancellation changed evidence")
	}
}

func TestLegacyJournalRemainsReadableWithoutUnusedSelectorState(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-intent")
	p := userPaths(f.opts.Home)
	data, err := os.ReadFile(p.pending)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	value["schema_version"] = float64(1)
	delete(value, "creates")
	value["selection"].(map[string]any)["skills"] = []string{"all"}
	f.writeJSON(p.pending, value)
	decoded, err := p.readJournal()
	if err != nil {
		t.Fatal(err)
	}
	expected := selection{Agents: []string{"codex"}, Source: activationSource{Kind: "package", Root: f.opts.Prefix}}
	if !reflect.DeepEqual(decoded.Selection, expected) {
		t.Fatalf("legacy decoding retained hidden selection state: %+v", decoded.Selection)
	}
	f.removeOptions()
	f.apply()
	if len(f.record().Links) != 0 {
		t.Fatal("legacy cancellation failed")
	}
}

func TestCaughtDirectorySyncFailureRetainsSuccessfulActionEvidence(t *testing.T) {
	for _, kind := range []string{"link", "backup"} {
		t.Run(kind, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			if kind == "backup" {
				f.opts.Migrate = true
				f.write(filepath.Join(f.destination(), "user.md"), "preserved original\n")
			}
			plan := f.plan()
			failure := errors.New("injected directory sync failure")
			plan.hooks.syncDirectory = func(string) error { return failure }
			if err := plan.Apply(); !errors.Is(err, failure) {
				t.Fatalf("sync failure = %v", err)
			}
			pending, err := plan.paths.readJournal()
			if err != nil || pending == nil {
				t.Fatalf("sync failure lost original intent: %+v, %v", pending, err)
			}
			if kind == "link" {
				if len(pending.Created) != 1 {
					t.Fatal("sync failure did not save the post-create identity")
				}
				if err := checkSnapshot(f.destination(), &pending.Created[0].Identity); err != nil {
					t.Fatal(err)
				}
				f.removeOptions()
				f.apply()
				if len(f.record().Links) != 0 {
					t.Fatal("saved identity did not allow safe cancellation")
				}
			} else {
				move := pending.Backups[0]
				if move.Done {
					t.Fatal("failed sync claimed a durable backup completion")
				}
				if err := checkSnapshot(move.Destination, &move.Original); err != nil {
					t.Fatal(err)
				}
				f.removeOptions()
				f.apply()
				data, err := os.ReadFile(filepath.Join(move.Destination, "user.md"))
				if err != nil || string(data) != "preserved original\n" {
					t.Fatal("cancellation after sync failure lost backup data")
				}
			}
		})
	}
}

func TestSyncFailureReportsAnUnsuccessfulPostCreateJournalSave(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission refusal requires an unprivileged user")
	}
	f := newTester(t)
	f.codexOnly()
	plan := f.plan()
	failure := errors.New("injected directory sync failure")
	plan.hooks.syncDirectory = func(string) error {
		if err := os.Chmod(plan.paths.state, 0500); err != nil {
			t.Fatal(err)
		}
		return failure
	}
	t.Cleanup(func() { _ = os.Chmod(plan.paths.state, 0700) })
	if err := plan.Apply(); !errors.Is(err, failure) || !strings.Contains(err.Error(), "could not save post-create identity") {
		t.Fatalf("unsaved identity error = %v", err)
	}
	if err := os.Chmod(plan.paths.state, 0700); err != nil {
		t.Fatal(err)
	}
	pending, err := plan.paths.readJournal()
	if err != nil || pending == nil || len(pending.Created) != 0 {
		t.Fatalf("unsaved identity incorrectly became durable: %+v, %v", pending, err)
	}
	f.removeOptions()
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "no durable post-create identity") {
		t.Fatalf("unproven link was adopted: %v", err)
	}
}

func TestLegacySelectionFieldIsRejectedInCurrentJournalSchema(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-intent")
	paths := userPaths(f.opts.Home)
	data, err := os.ReadFile(paths.pending)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	value["selection"].(map[string]any)["skills"] = []string{"all"}
	f.writeJSON(paths.pending, value)
	before := homeTree(t, f.opts.Home)
	if _, err := paths.readJournal(); err == nil || !strings.Contains(err.Error(), "only in journal schema 1") {
		t.Fatalf("current-schema legacy field error = %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("invalid journal decoding changed personal state")
	}
}

func TestFutureNestedJournalKeepsCompatibilityDiagnostic(t *testing.T) {
	f := newTester(t)
	f.codexOnly()
	f.interruptAt(f.plan(), "after-intent")
	f.removeOptions()
	f.interruptAt(f.plan(), "after-intent")
	paths := userPaths(f.opts.Home)
	data, err := os.ReadFile(paths.pending)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	original := value["cancelled_activation"].(map[string]any)
	original["schema_version"] = float64(journalSchema + 1)
	original["selection"] = []string{"future-selection-shape"}
	f.writeJSON(paths.pending, value)
	if _, err := paths.readJournal(); err == nil || !strings.Contains(err.Error(), "compatible newer binary") {
		t.Fatalf("nested schema diagnostic = %v", err)
	}
}
