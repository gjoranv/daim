//go:build unix

package source

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRegularFileOpenRejectsFIFOReplacementWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_FIFO_REPLACEMENT_ROOT"
	if root := os.Getenv(fixtureEnv); root != "" {
		boundary, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		defer boundary.Close()
		observed := readScopeEntry(t, boundary, "entry.md")
		name := filepath.Join(root, "entry.md")
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(name, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := openRegularFile(boundary, observed)
		if file != nil {
			file.Close()
			t.Fatal("replacement FIFO returned an open file")
		}
		if err == nil || !strings.Contains(err.Error(), "changed while opening") {
			t.Fatalf("FIFO replacement was not rejected: %v", err)
		}
		return
	}
	f := newScopeTester(t)
	writeFile(t, f.dir, "entry.md", "# Allowed\n")
	// A child process lets the test terminate even if a blocking open regresses.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRegularFileOpenRejectsFIFOReplacementWithoutBlocking$")
	cmd.Env = append(os.Environ(), fixtureEnv+"="+f.dir)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("opening the replacement FIFO blocked: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("FIFO replacement fixture failed: %v\n%s", err, output)
	}
}
