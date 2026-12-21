//go:build darwin || linux

package payload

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

	"github.com/gjoranv/daim/internal/rootfs"
)

func TestPayloadRejectsFileFIFOReplacementWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_PAYLOAD_FILE_FIFO"
	if name := os.Getenv(fixtureEnv); name != "" {
		f := newFixture(t)
		root, err := rootfs.OpenRoot(f.prefix)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		swapped := false
		file, err := regularFileWithStat(root, name, func(path string) (os.FileInfo, error) {
			info, err := root.Lstat(path)
			if err == nil && path == name {
				if err := root.Rename(path, path+"-saved"); err != nil {
					t.Fatal(err)
				}
				if err := unix.Mkfifo(filepath.Join(f.prefix, path), 0600); err != nil {
					t.Fatal(err)
				}
				swapped = true
			}
			return info, err
		})
		if file != nil {
			file.Close()
		}
		if !swapped || err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("file replacement was not rejected: swapped=%t, err=%v", swapped, err)
		}
		return
	}
	for _, name := range []string{ManifestPath, BinaryPath, "share/daim/skills/daim-capture/assets/pr-body.md"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPayloadRejectsFileFIFOReplacementWithoutBlocking$")
			cmd.Env = append(os.Environ(), fixtureEnv+"="+name)
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil || err != nil {
				t.Fatalf("payload FIFO fixture failed or blocked: %v, %v\n%s", err, ctx.Err(), output)
			}
		})
	}
}

func TestInventoryRejectsDirectoryFIFOReplacementWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_INVENTORY_DIRECTORY_FIFO"
	if os.Getenv(fixtureEnv) == "true" {
		f := newFixture(t)
		const target = "share/daim/skills/daim-capture/assets"
		swapped := false
		walk := func(tree fs.FS, root string, visit fs.WalkDirFunc) error {
			return fs.WalkDir(tree, root, func(name string, entry fs.DirEntry, err error) error {
				if err := visit(name, entry, err); err != nil {
					return err
				}
				if name == target && entry.IsDir() {
					path := filepath.Join(f.prefix, filepath.FromSlash(name))
					if err := os.Rename(path, path+"-saved"); err != nil {
						return err
					}
					swapped = true
					return unix.Mkfifo(path, 0600)
				}
				return nil
			})
		}
		_, err := verifyWithWalk(f.prefix, f.executable, f.manifest.Identity, walk)
		if !swapped || !errors.Is(err, unix.ENOTDIR) {
			t.Fatalf("inventory directory replacement was not rejected: swapped=%t, err=%v", swapped, err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInventoryRejectsDirectoryFIFOReplacementWithoutBlocking$")
	cmd.Env = append(os.Environ(), fixtureEnv+"=true")
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil || err != nil {
		t.Fatalf("inventory FIFO fixture failed or blocked: %v, %v\n%s", err, ctx.Err(), output)
	}
}
