package source

import (
	"errors"
	"fmt"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
)

// cachedGeneration pins and verifies a cached source's published generation
// for one command. A cache that cannot serve the declaration becomes an
// availability error naming the sync that repairs it, so recall can skip the
// source while strict commands report it.
func cachedGeneration(cacheDir string, sc config.Source) (*cache.Snapshot, error) {
	unavailable := func(location, status, problem, hint string, err error) error {
		return &AvailabilityError{Source: sc.Name, Location: location, Status: status, Problem: problem, Err: err, Hint: hint}
	}
	store, err := cache.For(cacheDir, sc.Name)
	if err != nil {
		return nil, unavailable(sc.Repo, "error", "the source name cannot select a cache directory", "rename the source", err)
	}
	snapshot, err := store.Open(cache.IdentityFor(sc))
	switch {
	case errors.Is(err, cache.ErrMissing):
		return nil, unavailable(store.Dir(), "missing", "the cache has not been synchronized", "run daim sync", nil)
	case errors.Is(err, cache.ErrIdentity):
		return nil, unavailable(store.Dir(), "missing", "the cache was synchronized for a different declaration", "run daim sync", nil)
	case err != nil:
		return nil, damagedCache(sc.Name, store.Dir(), err)
	}
	return snapshot, nil
}

// damagedCache reports a cache whose content cannot be trusted; replacing it
// with a forced sync is the repair.
func damagedCache(name, location string, err error) error {
	return &AvailabilityError{Source: name, Location: location, Status: "error",
		Problem: fmt.Sprintf("the cache cannot be read: %v", err), Hint: "run daim sync --force to replace the cache"}
}
