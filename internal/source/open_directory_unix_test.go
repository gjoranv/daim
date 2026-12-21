//go:build darwin || linux

package source

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A directory swapped for a FIFO after the confined reader checked it must
// fail to open instead of blocking a query until a writer appears.
func TestOpenDirectoryFailsOnFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "sub"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	done := make(chan error, 1)
	go func() {
		_, err := openDirectory(root, "sub")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("opened a FIFO as a directory")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("opening a FIFO as a directory blocked")
	}
}
