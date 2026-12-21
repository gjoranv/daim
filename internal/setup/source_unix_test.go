//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCheckoutRejectsMetadataFIFOWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_CHECKOUT_METADATA_FIFO"
	if name := os.Getenv(fixtureEnv); name != "" {
		f := newTester(t)
		checkout := f.checkout()
		path := filepath.Join(checkout, filepath.FromSlash(name))
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		_, err := validateCheckout(checkout)
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("FIFO metadata was not rejected: %v", err)
		}
		return
	}
	for _, name := range []string{"go.mod", "internal/payload/supported-skills.json"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCheckoutRejectsMetadataFIFOWithoutBlocking$")
			cmd.Env = append(os.Environ(), fixtureEnv+"="+name)
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil || err != nil {
				t.Fatalf("metadata FIFO fixture failed or blocked: %v, %v\n%s", err, ctx.Err(), output)
			}
		})
	}
}

func TestCheckoutRejectsDirectoryFIFOReplacementWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_CHECKOUT_DIRECTORY_FIFO"
	if os.Getenv(fixtureEnv) == "true" {
		f := newTester(t)
		checkout := f.checkout()
		const target = "skills/daim-capture/assets"
		swapped := false
		walk := func(tree fs.FS, root string, visit fs.WalkDirFunc) error {
			return fs.WalkDir(tree, root, func(name string, entry fs.DirEntry, err error) error {
				if err := visit(name, entry, err); err != nil {
					return err
				}
				if name == target && entry.IsDir() {
					path := filepath.Join(checkout, filepath.FromSlash(name))
					if err := os.Rename(path, path+"-saved"); err != nil {
						return err
					}
					swapped = true
					return unix.Mkfifo(path, 0600)
				}
				return nil
			})
		}
		_, err := validateCheckoutWithWalk(checkout, walk)
		if !swapped || !errors.Is(err, unix.ENOTDIR) {
			t.Fatalf("checkout directory replacement was not rejected: swapped=%t, err=%v", swapped, err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCheckoutRejectsDirectoryFIFOReplacementWithoutBlocking$")
	cmd.Env = append(os.Environ(), fixtureEnv+"=true")
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil || err != nil {
		t.Fatalf("checkout FIFO fixture failed or blocked: %v, %v\n%s", err, ctx.Err(), output)
	}
}
