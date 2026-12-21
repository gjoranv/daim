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

	"github.com/gjoranv/daim/internal/config"
)

func TestBundleScanRejectsFIFOWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_BUNDLE_FIFO_ROOT"
	const linkEnv = "DAIM_TEST_BUNDLE_FIFO_LINK"
	if root := os.Getenv(fixtureEnv); root != "" {
		name := filepath.Join(root, "knowledge.md")
		fifo := name
		if os.Getenv(linkEnv) == "true" {
			fifo = filepath.Join(root, "pipe")
			if err := os.Symlink(fifo, name); err != nil {
				t.Fatal(err)
			}
		}
		if err := syscall.Mkfifo(fifo, 0600); err != nil {
			t.Fatal(err)
		}
		s := newFilesSource(config.Source{Name: "common", Role: "bundle", Audience: "team", Path: root})
		if _, err := s.Scan(); err == nil || !strings.Contains(err.Error(), "entry is not a regular file") || !strings.Contains(err.Error(), "knowledge.md") {
			t.Fatalf("FIFO entry was not rejected: %v", err)
		}
		return
	}
	for _, link := range []string{"false", "true"} {
		t.Run("symlink="+link, func(t *testing.T) {
			// A subprocess bounds the test if the nonblocking open regresses.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBundleScanRejectsFIFOWithoutBlocking$")
			cmd.Env = append(os.Environ(), fixtureEnv+"="+t.TempDir(), linkEnv+"="+link)
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("bundle FIFO scan blocked: %v\n%s", ctx.Err(), output)
			}
			if err != nil {
				t.Fatalf("bundle FIFO fixture failed: %v\n%s", err, output)
			}
		})
	}
}
