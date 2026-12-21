//go:build darwin || linux

package procgroup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shell(script string, timeout time.Duration) Command {
	return Command{Label: "tool run", Name: "sh", Args: []string{"-c", script}, Env: os.Environ(), Timeout: timeout}
}

// hangingChild is a script that starts a child, records its process ID in
// pidFile, and waits for it.
func hangingChild(pidFile string) string {
	return "sleep 30 & echo $! > " + pidFile + "; wait"
}

func expectKilled(t *testing.T, pidFile string) {
	t.Helper()
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("child did not start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("child %s survived", strings.TrimSpace(string(pid)))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunReturnsOutput(t *testing.T) {
	out, err := Run(context.Background(), shell("echo hello", time.Minute))
	if err != nil || string(out) != "hello\n" {
		t.Fatalf("Run = %q, %v", out, err)
	}
}

func TestRunReportsTheFirstDiagnostic(t *testing.T) {
	_, err := Run(context.Background(), shell("echo 'warning: noise' >&2; echo 'fatal: cause' >&2; echo advice >&2; exit 1", time.Minute))
	if err == nil || err.Error() != "tool run: fatal: cause" {
		t.Fatalf("Run error = %v", err)
	}
}

func TestRunReportsMissingTool(t *testing.T) {
	_, err := Run(context.Background(), Command{Label: "tool run", Name: "daim-test-no-such-tool", Timeout: time.Minute})
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("Run error = %v, want exec.ErrNotFound", err)
	}
}

func TestTimeoutKillsTheProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	// Long enough for the shell to start its child under load.
	_, err := Run(context.Background(), shell(hangingChild(pidFile), 2*time.Second))
	if err == nil || !strings.Contains(err.Error(), "tool run: timed out after 2s") {
		t.Fatalf("Run error = %v", err)
	}
	expectKilled(t, pidFile)
}

// A tool that exits while a descendant keeps running must not leave it behind,
// whether the descendant still holds the tool's output or detached from it.
func TestExitKillsRemainingDescendants(t *testing.T) {
	for name, script := range map[string]string{
		"holding output":  "sleep 30 & echo $! > %s; exit 0",
		"detached output": "sleep 30 >/dev/null 2>&1 & echo $! > %s; exit 0",
	} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "child.pid")
			started := time.Now()
			Run(context.Background(), shell(fmt.Sprintf(script, pidFile), time.Minute))
			if time.Since(started) > 10*time.Second {
				t.Fatalf("Run waited %s for a descendant", time.Since(started))
			}
			expectKilled(t, pidFile)
		})
	}
}

func TestInterruptKillsTheProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(pidFile); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	_, err := Run(ctx, shell(hangingChild(pidFile), time.Minute))
	if err == nil || err.Error() != "tool run: interrupted" {
		t.Fatalf("Run error = %v", err)
	}
	expectKilled(t, pidFile)
}
