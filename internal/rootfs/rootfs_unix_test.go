//go:build darwin || linux

package rootfs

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

func TestOpenRootRejectsFIFOWithoutBlocking(t *testing.T) {
	const fixtureEnv = "DAIM_TEST_OPEN_ROOT_FIFO"
	if os.Getenv(fixtureEnv) == "true" {
		name := filepath.Join(t.TempDir(), "root")
		if err := unix.Mkfifo(name, 0600); err != nil {
			t.Fatal(err)
		}
		root, err := OpenRoot(name)
		if root != nil {
			root.Close()
			t.Fatal("opened a FIFO as a root")
		}
		if !errors.Is(err, unix.ENOTDIR) {
			t.Fatalf("FIFO root was not rejected: %v", err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOpenRootRejectsFIFOWithoutBlocking$")
	cmd.Env = append(os.Environ(), fixtureEnv+"=true")
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil || err != nil {
		t.Fatalf("root FIFO fixture failed or blocked: %v, %v\n%s", err, ctx.Err(), output)
	}
}
