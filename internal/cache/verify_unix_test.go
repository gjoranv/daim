//go:build darwin || linux

package cache

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A file replaced by a FIFO after it was listed must fail verification
// promptly instead of blocking until a writer appears.
func TestFileReplacedByFIFOFailsWithoutBlocking(t *testing.T) {
	c := newTester(t)
	c.publish(testStart, "a.md")
	snapshot, err := c.store.Open(testIdentity)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Root.Close()
	entries, err := fs.ReadDir(snapshot.Root.FS(), ".")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	path := filepath.Join(snapshot.Dir, "a.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- openListedFile(snapshot.Root, entries[0]) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a replacement FIFO passed verification")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("verification blocked on a replacement FIFO")
	}
}

// expectPrompt fails the test when f blocks instead of returning.
func expectPrompt(t *testing.T, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("blocked on a FIFO")
		return nil
	}
}

// A directory swapped for a FIFO after it was checked must fail to open
// instead of blocking until a writer appears.
func TestDirectoryReplacedByFIFOFailsWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "sub"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := expectPrompt(t, func() error { _, err := openDirectory(root, "sub"); return err }); err == nil {
		t.Fatal("opened a FIFO as a directory")
	}
}

// A FIFO in place of a published subdirectory is a damaged generation.
func TestSubdirectoryReplacedByFIFOIsDamaged(t *testing.T) {
	c := newTester(t)
	c.publish(testStart, "a.md", "nested/b.md")
	_, dir := c.current()
	if err := os.RemoveAll(filepath.Join(dir, "nested")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := expectPrompt(t, func() error { _, err := c.store.Open(testIdentity); return err }); err == nil {
		t.Fatal("a generation with a FIFO in place of a directory verified")
	}
}
