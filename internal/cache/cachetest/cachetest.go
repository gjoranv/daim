// Package cachetest publishes cache generations for tests of cache readers.
package cachetest

import (
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
)

// Publish stores files as the published generation of a cached source, with
// the identity of its declaration, as a successful sync would.
func Publish(t *testing.T, cacheDir string, sc config.Source, files map[string]string) {
	t.Helper()
	store, err := cache.For(cacheDir, sc.Name)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	now := time.Now()
	g, err := w.NewGeneration(now)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range files {
		if err := g.WriteFile(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Publish(g, cache.State{Identity: cache.IdentityFor(sc), Count: len(files)}, now); err != nil {
		t.Fatal(err)
	}
}
