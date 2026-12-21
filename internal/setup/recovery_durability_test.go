package setup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRecoverySyncsLinkParentsBeforeCommitting(t *testing.T) {
	for _, operation := range []string{"remove", "cancel", "create", "cancel with missing root"} {
		t.Run(operation, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			root := agentRoot(f.opts.Home, "codex")
			failure := errors.New("injected recovery directory sync failure")
			switch operation {
			case "remove":
				f.apply()
				record := f.record()
				record.Links = record.Links[:1]
				f.writeJSON(userPaths(f.opts.Home).record, record)
				f.removeOptions()
				f.interruptAt(f.plan(), "after-link-remove")
			case "cancel", "cancel with missing root":
				f.interruptAt(f.plan(), "after-progress")
				f.removeOptions()
				f.interruptAt(f.plan(), "after-link-remove")
			case "create":
				f.apply()
				record := f.record()
				if err := os.Remove(record.Links[0].Destination); err != nil {
					t.Fatal(err)
				}
				record.Links = record.Links[1:]
				f.writeJSON(userPaths(f.opts.Home).record, record)
				plan := f.plan()
				plan.hooks.syncDirectory = func(string) error { return failure }
				if err := plan.Apply(); !errors.Is(err, failure) {
					t.Fatalf("post-create sync failure = %v", err)
				}
			}
			parent := root
			if operation == "cancel with missing root" {
				if err := os.RemoveAll(filepath.Dir(root)); err != nil {
					t.Fatal(err)
				}
				parent = f.opts.Home
			}
			before := f.record()
			plan := f.plan()
			plan.hooks.syncDirectory = func(name string) error {
				if name == parent {
					return failure
				}
				return syncDir(name)
			}
			if err := plan.Apply(); !errors.Is(err, failure) {
				t.Fatalf("recovery committed without syncing %s: %v", parent, err)
			}
			if !reflect.DeepEqual(before, f.record()) {
				t.Fatal("failed recovery sync advanced the ownership record")
			}
			pending, err := plan.paths.readJournal()
			if err != nil || pending == nil || pending.Ready {
				t.Fatalf("failed recovery sync lost unfinished evidence: %+v, %v", pending, err)
			}
			f.apply()
			want := 0
			if operation == "create" {
				want = supportedSkillCount
			}
			if len(f.record().Links) != want {
				t.Fatalf("recovered links = %d, want %d", len(f.record().Links), want)
			}
			if operation == "cancel with missing root" {
				if _, err := os.Lstat(filepath.Dir(root)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("recovery recreated the missing agent root: %v", err)
				}
			}
		})
	}
}
