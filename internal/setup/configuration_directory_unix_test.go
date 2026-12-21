//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestConfigurationDirectoryRejectsFIFOWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_CONFIGURATION_FIFO_ROOT"
	const componentEnv = "DAIM_TEST_CONFIGURATION_FIFO_COMPONENT"
	if base := os.Getenv(fixtureEnv); base != "" {
		ancestor := filepath.Join(base, "ancestor")
		if err := os.Mkdir(ancestor, 0700); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(ancestor)
		if err != nil {
			t.Fatal(err)
		}
		destination := configurationDestination{Parent: ancestor, Ancestor: ancestor, Identity: info}
		if os.Getenv(componentEnv) == "ancestor" {
			if err := os.Remove(ancestor); err != nil {
				t.Fatal(err)
			}
		} else {
			destination.Parent = filepath.Join(ancestor, "child")
		}
		if err := unix.Mkfifo(destination.Parent, 0600); err != nil {
			t.Fatal(err)
		}
		root, err := destination.open()
		if root != nil {
			root.Close()
			t.Fatal("opened a FIFO as a configuration directory")
		}
		if !errors.Is(err, unix.ENOTDIR) {
			t.Fatalf("FIFO was not rejected as a non-directory: %v", err)
		}
		return
	}
	for _, component := range []string{"ancestor", "child"} {
		t.Run(component, func(t *testing.T) {
			// A subprocess lets the test kill a regressed blocking open.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfigurationDirectoryRejectsFIFOWithoutBlocking$")
			cmd.Env = append(os.Environ(), fixtureEnv+"="+t.TempDir(), componentEnv+"="+component)
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("opening the FIFO %s blocked: %v\n%s", component, ctx.Err(), output)
			}
			if err != nil {
				t.Fatalf("FIFO fixture failed: %v\n%s", err, output)
			}
		})
	}
}
