//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestConfigurationCleanupRejectsReplacementBeforeReading(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_CONFIGURATION_CLEANUP_REPLACEMENT"
	if replacement := os.Getenv(fixtureEnv); replacement != "" {
		f := newDiscoveryTester(t)
		f.withoutAgents()
		f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
		name := filepath.Join(filepath.Dir(f.opts.ConfigPath), ".daim-config-123.tmp")
		f.write(name, configurationMarker+"abandoned\n")
		if err := os.Chmod(name, 0600); err != nil {
			t.Fatal(err)
		}
		p := f.plan()
		replaced, read := false, false
		p.hooks.checkpoint = func(point string) error {
			switch point {
			case "before-config-temp-open":
				if replacement == "unchanged" {
					return nil
				}
				if err := os.Rename(name, name+".saved"); err != nil {
					return err
				}
				if replacement == "fifo" {
					if err := unix.Mkfifo(name, 0600); err != nil {
						return err
					}
					// Keep a writer open without data so a read cannot return EOF.
					writer, err := os.OpenFile(name, os.O_RDWR|unix.O_NONBLOCK, 0)
					if err != nil {
						return err
					}
					t.Cleanup(func() { writer.Close() })
				} else {
					if err := os.WriteFile(name, []byte(configurationMarker+"foreign file\n"), 0600); err != nil {
						return err
					}
				}
				replaced = true
			case "before-config-temp-read":
				read = true
			}
			return nil
		}
		f.applyPlan(p)
		if replacement == "unchanged" {
			if !read {
				t.Fatal("verified temporary did not reach the marker read")
			}
			if _, err := os.Lstat(name); !os.IsNotExist(err) {
				t.Fatalf("verified temporary was not removed: %v", err)
			}
			f.configured()
			return
		}
		if !replaced || read {
			t.Fatalf("replacement was read before validation: replaced=%t read=%t", replaced, read)
		}
		info, err := os.Lstat(name)
		if err != nil {
			t.Fatalf("cleanup removed the replacement: %v", err)
		}
		if replacement == "fifo" {
			if info.Mode()&os.ModeNamedPipe == 0 {
				t.Fatal("cleanup changed the replacement FIFO")
			}
		} else if data, err := os.ReadFile(name); err != nil || string(data) != configurationMarker+"foreign file\n" {
			t.Fatalf("cleanup changed the replacement file: %v", err)
		}
		f.configured()
		return
	}
	for _, replacement := range []string{"unchanged", "fifo", "regular-file"} {
		t.Run(replacement, func(t *testing.T) {
			// A subprocess bounds a regressed FIFO read on every supported OS.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfigurationCleanupRejectsReplacementBeforeReading$")
			cmd.Env = append(os.Environ(), fixtureEnv+"="+replacement)
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("replacement cleanup blocked: %v\n%s", ctx.Err(), output)
			}
			if err != nil {
				t.Fatalf("replacement cleanup fixture failed: %v\n%s", err, output)
			}
		})
	}
}
