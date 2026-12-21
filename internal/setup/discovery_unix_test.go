//go:build unix

package setup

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

func TestDiscoveryRejectsBundleFIFOWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_DISCOVERY_BUNDLE_FIFO"
	if os.Getenv(fixtureEnv) == "true" {
		f := newDiscoveryTester(t)
		f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
		common := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
		name := filepath.Join(common, "knowledge.md")
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(name, 0600); err != nil {
			t.Fatal(err)
		}
		p := f.apply()
		f.requireCommittedActivation()
		cfg := f.configured()
		if len(cfg.Sources) != 1 || cfg.Sources[0].Name != "product-docs" {
			t.Fatalf("unsafe bundle was configured: %+v", cfg.Sources)
		}
		if !strings.Contains(strings.Join(p.Warnings, "\n"), "entry is not a regular file") {
			t.Fatalf("unsafe bundle was not diagnosed: %v", p.Warnings)
		}
		return
	}
	// Bound both discovery and its selected-checkout revalidation.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDiscoveryRejectsBundleFIFOWithoutBlocking$")
	cmd.Env = append(os.Environ(), fixtureEnv+"=true")
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("setup with a bundle FIFO blocked: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("bundle FIFO setup fixture failed: %v\n%s", err, output)
	}
}
