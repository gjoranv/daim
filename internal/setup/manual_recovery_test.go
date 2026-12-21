package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedManualRecoveryPreservesEvidenceAndUnblocksSetup(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(t.TempDir(), "daim")
	build := exec.Command(goTool, "build", "-o", cli, "./cmd/daim")
	build.Dir = repo
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build recovery CLI: %v\n%s", err, output)
	}
	doc, err := os.ReadFile(filepath.Join(repo, "docs", "setup.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, procedure, ok := strings.Cut(string(doc), "### Recover manually without losing evidence")
	if !ok {
		t.Fatal("published manual procedure is missing")
	}
	var commands []string
	inside := false
	for _, line := range strings.Split(procedure, "\n") {
		if line == "```text" {
			inside = true
			continue
		}
		if line == "```" {
			inside = false
			continue
		}
		if inside && line != "" {
			commands = append(commands, line)
		}
	}
	if len(commands) != 7 {
		t.Fatalf("manual commands changed; verify the complete procedure: %v", commands)
	}
	for _, scenario := range []string{"creation-gap", "legacy-creation-gap", "ambiguous-backup", "unavailable-checkout"} {
		t.Run(scenario, func(t *testing.T) {
			f := newTester(t)
			f.codexOnly()
			packageRoot := f.opts.Prefix
			var backupPath string
			if scenario == "ambiguous-backup" {
				f.apply()
				if err := os.Remove(f.destination()); err != nil {
					t.Fatal(err)
				}
				f.write(filepath.Join(f.destination(), "user.md"), "original personal contents\n")
				f.opts.Migrate = true
				plan := f.plan()
				f.interruptAt(plan, "after-intent")
				backupPath = plan.progress.Backups[0].Destination
				f.write(backupPath, "foreign occupied backup\n")
			} else {
				if scenario == "unavailable-checkout" {
					f.opts.Checkout = f.checkout()
					f.opts.Prefix = ""
				}
				f.interruptAt(f.plan(), "after-link-create")
				if scenario == "unavailable-checkout" {
					if err := os.RemoveAll(f.opts.Checkout); err != nil {
						t.Fatal(err)
					}
				}
			}
			paths := userPaths(f.opts.Home)
			if scenario == "legacy-creation-gap" {
				pending, err := paths.readJournal()
				if err != nil {
					t.Fatal(err)
				}
				pending.SchemaVersion, pending.Creates = 1, nil
				f.writeJSON(paths.pending, pending)
			}
			originalJournal, err := os.ReadFile(paths.pending)
			if err != nil {
				t.Fatal(err)
			}
			originalRecord, recordErr := os.ReadFile(paths.record)
			config := filepath.Join(f.opts.Home, ".config", "daim", "config.yaml")
			f.write(config, "preserved configuration\n")
			f.write(filepath.Join(f.opts.Home, "knowledge", "entry.md"), "preserved knowledge\n")
			f.removeOptions()
			if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "recover manually using docs/setup.md#recover-manually-without-losing-evidence") {
				t.Fatalf("manual fixture did not reach the published recovery boundary: %v", err)
			}
			archive := ""
			run := func(words []string) string {
				t.Helper()
				for i, word := range words {
					word = strings.ReplaceAll(word, "<archive>", archive)
					word = strings.ReplaceAll(word, "<uncommitted-destination>", f.destination())
					if strings.HasPrefix(word, "~/") {
						word = filepath.Join(f.opts.Home, strings.TrimPrefix(word, "~/"))
					}
					words[i] = word
				}
				binary := words[0]
				if binary == "daim" {
					binary = cli
				} else {
					binary = ""
					for _, dir := range filepath.SplitList(f.systemPath) {
						candidate := filepath.Join(dir, words[0])
						if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
							binary = candidate
							break
						}
					}
					if binary == "" {
						t.Fatalf("manual prerequisite unavailable: %s", words[0])
					}
				}
				command := exec.Command(binary, words[1:]...)
				command.Dir = f.opts.WorkingDir
				command.Env = append(os.Environ(), "HOME="+f.opts.Home, "DAIM_CONFIG="+config)
				output, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("published command %v failed: %v\n%s", words, err, output)
				}
				return strings.TrimSpace(string(output))
			}
			run([]string{"ls", "-ld", "<uncommitted-destination>"})
			if info, _ := os.Lstat(f.destination()); info.Mode()&os.ModeSymlink != 0 {
				run([]string{"readlink", "<uncommitted-destination>"})
			}
			for _, line := range commands {
				result := run(strings.Fields(line))
				if strings.HasPrefix(line, "mktemp ") {
					archive = result
				}
			}
			for _, name := range []string{"setup.pending.json", filepath.Join("state", "setup.pending.json")} {
				data, err := os.ReadFile(filepath.Join(archive, name))
				if err != nil || string(data) != string(originalJournal) {
					t.Fatalf("journal evidence was not preserved at %s: %v", name, err)
				}
			}
			if recordErr == nil {
				data, err := os.ReadFile(filepath.Join(archive, "state", "setup.json"))
				if err != nil || string(data) != string(originalRecord) {
					t.Fatal("original committed ownership was not preserved")
				}
			}
			if backupPath != "" {
				relativeBackup, err := filepath.Rel(paths.state, backupPath)
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{backupPath, filepath.Join(archive, "state", relativeBackup), filepath.Join(archive, "uncertain-entry", "user.md")} {
					data, err := os.ReadFile(name)
					want := "foreign occupied backup\n"
					if strings.HasSuffix(name, "user.md") {
						want = "original personal contents\n"
					}
					if err != nil || string(data) != want {
						t.Fatalf("manual recovery lost %s: %v", name, err)
					}
				}
			} else if _, err := os.Readlink(filepath.Join(archive, "uncertain-entry")); err != nil {
				t.Fatal("uncertain symlink or its target was not preserved:", err)
			}
			if pending, err := paths.readJournal(); err != nil || pending != nil {
				t.Fatalf("manual procedure did not retire the blocking journal: %v", err)
			}
			if record := f.record(); record != nil && len(record.Links) != 0 {
				t.Fatalf("manual deactivation left owned links: %+v", record.Links)
			}
			for name, want := range map[string]string{config: "preserved configuration\n", filepath.Join(f.opts.Home, "knowledge", "entry.md"): "preserved knowledge\n"} {
				if data, _ := os.ReadFile(name); string(data) != want {
					t.Fatalf("manual procedure changed %s", name)
				}
			}
			f.opts.Remove, f.opts.Prefix = false, packageRoot
			f.apply()
			if len(f.record().Links) != supportedSkillCount {
				t.Fatal("manual procedure did not reach usable activation")
			}
		})
	}
}
