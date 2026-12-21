package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/payload"
)

func TestPendingActivationValidationErrorsOfferCancellation(t *testing.T) {
	for _, reason := range []string{"inferred prefix changed", "verified package no longer resolves", "unsupported skill"} {
		t.Run(reason, func(t *testing.T) {
			f := newTester(t)
			var keg, opt string
			if reason != "unsupported skill" {
				keg, opt = f.homebrew()
			}
			f.interruptAt(f.plan(), "after-intent")
			var validate func() error
			switch reason {
			case "inferred prefix changed":
				oldRoot := filepath.Dir(filepath.Dir(filepath.Dir(keg)))
				newRoot := filepath.Join(f.base, "moved-brew")
				if err := os.Rename(oldRoot, newRoot); err != nil {
					t.Fatal(err)
				}
				newKeg := filepath.Join(newRoot, "Cellar", "daim", "0.1.0")
				newOpt := filepath.Join(newRoot, "opt", "daim")
				if err := os.Remove(newOpt); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(newKeg, newOpt); err != nil {
					t.Fatal(err)
				}
				f.opts.Executable = filepath.Join(newKeg, payload.BinaryPath)
				validate = func() error { _, err := Preview(f.opts); return err }
			case "verified package no longer resolves":
				other := newTester(t)
				t.Setenv("PATH", filepath.Dir(f.opts.Executable))
				plan := f.plan()
				plan.hooks.beforeVerify = func() {
					if err := os.Remove(opt); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(other.opts.Prefix, opt); err != nil {
						t.Fatal(err)
					}
				}
				validate = plan.Apply
			case "unsupported skill":
				paths := userPaths(f.opts.Home)
				pending, err := paths.readJournal()
				if err != nil {
					t.Fatal(err)
				}
				retired := pending.After.Links[0]
				retired.Skill = "daim-retired"
				retired.Destination = filepath.Join(agentRoot(f.opts.Home, retired.Agent), retired.Skill)
				retired.Target = retired.Source.target(retired.Skill)
				pending.Skills = append(pending.Skills, retired.Skill)
				pending.Creates = append(pending.Creates, retired)
				pending.After.Links = append(pending.After.Links, retired)
				f.writeJSON(paths.pending, pending)
				validate = func() error { _, err := Preview(f.opts); return err }
			}
			before := homeTree(t, f.opts.Home)
			if err := validate(); err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "daim setup --remove") {
				t.Fatalf("resume diagnostic = %v; want %q and a cancellation route", err, reason)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("failed resume validation changed personal state")
			}
			f.removeOptions()
			f.apply()
			if len(f.record().Links) != 0 {
				t.Fatal("advertised cancellation route did not complete")
			}
		})
	}
}
