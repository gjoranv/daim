package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuerySetupHintPreservesJSONAndOutcome(t *testing.T) {
	for _, badState := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing-setup", true: "invalid-state"}[badState], func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", "")
			if err := os.Mkdir(filepath.Join(home, ".codex"), 0755); err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(home, ".local", "state", "daim")
			if badState {
				if err := os.MkdirAll(state, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(state, "setup.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cfg := filepath.Join(home, "config.yaml")
			if err := os.WriteFile(cfg, []byte("sources: [{name: empty, audience: team, role: docs, path: "+home+"}]\nquery_log: "+filepath.Join(home, "queries.jsonl")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--config", cfg, "--json", "fixture"}
			var plain, hinted, diagnostics bytes.Buffer
			want := runQuery(args, &plain)
			got := runQueryWithSetupHint(args, &hinted, &diagnostics)
			if got != nil || want != nil || plain.String() != hinted.String() {
				t.Fatalf("hint altered query output/outcome: %v, %v\n%s\n%s", want, got, plain.String(), hinted.String())
			}
			// The test binary is not part of a package, so missing setup
			// state alone gives no hint, while invalid state does.
			wantHints := map[bool]int{false: 0, true: 1}[badState]
			if strings.Count(diagnostics.String(), "\n") != wantHints {
				t.Fatalf("expected %d stderr hint(s): %q", wantHints, diagnostics.String())
			}
			if !badState {
				if _, err := os.Stat(state); !os.IsNotExist(err) {
					t.Fatalf("hint created setup state: %v", err)
				}
			}
			var failed, failedHint, failedDiagnostics bytes.Buffer
			missing := []string{"--config", filepath.Join(home, "missing.yaml"), "--json", "fixture"}
			first := runQuery(missing, &failed)
			second := runQueryWithSetupHint(missing, &failedHint, &failedDiagnostics)
			if first == nil || second == nil || first.Error() != second.Error() || failed.String() != failedHint.String() {
				t.Fatal("hint changed a failed query's outcome")
			}
		})
	}
}

func TestCaptureSourceAvailabilityDistinguishesAbsenceAndErrors(t *testing.T) {
	for _, mode := range []string{"absent", "empty-ready", "unavailable", "invalid-config"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			bundle := filepath.Join(root, "bundle")
			cfg := filepath.Join(root, "config.yaml")
			text := "sources: []\n"
			if mode == "empty-ready" || mode == "unavailable" {
				text = "sources:\n  - name: personal\n    audience: operator\n    role: bundle\n    path: " + bundle + "\n"
			}
			if mode == "empty-ready" {
				if err := os.Mkdir(bundle, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "invalid-config" {
				text = "sources: [\n"
			}
			if err := os.WriteFile(cfg, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			err := runSources([]string{"--config", cfg, "--json"}, &output)
			switch mode {
			case "absent":
				if err != nil || strings.TrimSpace(output.String()) != "[]" {
					t.Fatalf("no configured bundle was not represented as absence: %v, %s", err, output.String())
				}
			case "empty-ready":
				if err != nil || !strings.Contains(output.String(), `"status": "ready"`) {
					t.Fatalf("empty available bundle was not ready: %v, %s", err, output.String())
				}
			case "unavailable", "invalid-config":
				if err == nil {
					t.Fatalf("%s was silently treated as an absent bundle", mode)
				}
			}
		})
	}
}
