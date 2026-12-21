package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/payload"
)

func TestInstalledSkillsResolveAssetsAndCrossReferences(t *testing.T) {
	checkout, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	f := setupCLIEnv(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	meta := buildMetadata(debug.ReadBuildInfo)
	identity := payload.Identity{Version: meta.Version, Commit: meta.Commit, Dirty: meta.Dirty}
	keg := f.prefix + "-complete"
	manifest, err := payload.Assemble(payload.Build{Checkout: checkout, Executable: executable, Kind: "development", Identity: identity}, keg)
	if err != nil {
		t.Fatal(err)
	}
	opt := f.prefix + "-opt"
	if err := os.Symlink(keg, opt); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(opt, "bin"))
	if err := runSetup([]string{"--package", opt}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, skillsDir := range []string{filepath.Join(f.home, ".claude", "skills"), filepath.Join(f.home, ".agents", "skills")} {
		checkSkillCrossReferences(t, skillsDir)
		for _, file := range manifest.Files {
			rel, ok := strings.CutPrefix(file.Path, payload.SkillsPath+"/")
			if !ok {
				continue
			}
			installed, err := os.ReadFile(filepath.Join(skillsDir, filepath.FromSlash(rel)))
			if err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(filepath.Join(checkout, "skills", filepath.FromSlash(rel)))
			if err != nil || !bytes.Equal(installed, original) {
				t.Fatalf("installed skill asset differs: %s, %v", rel, err)
			}
		}
		references := 0
		fileReference := regexp.MustCompile("`([^`]*(?:SKILL\\.md|(?:assets|references)/[^`]+))`")
		for _, skill := range payload.SupportedSkills() {
			dir := filepath.Join(skillsDir, skill)
			// Reference files name paths from the skill's root, as SKILL.md does.
			docs, err := filepath.Glob(filepath.Join(dir, "references", "*.md"))
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range append([]string{filepath.Join(dir, "SKILL.md")}, docs...) {
				doc, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, match := range fileReference.FindAllStringSubmatch(string(doc), -1) {
					info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(match[1])))
					if err != nil || !info.Mode().IsRegular() {
						t.Fatalf("installed %s cannot resolve %s from %s: %v", skill, match[1], filepath.Base(path), err)
					}
					references++
				}
			}
		}
		if references < 5 {
			t.Fatalf("only checked %d installed file references", references)
		}
	}
}
