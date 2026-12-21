package source

import (
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

type Backend string

const (
	LocalBackend      Backend = "local"
	RepositoryBackend Backend = "repository-cache"
	IssueBackend      Backend = "issue-cache"
	// RefreshInterval measures successful complete refreshes, not attempts.
	RefreshInterval = cache.RefreshInterval
)

// View describes the materialization used by a reader. Cached providers must
// pin a complete generation for each read and document the lifetime of paths
// exposed to callers. Storage and generation retention belong to the provider.
type View struct {
	Backend     Backend
	ReadPath    string
	Revision    string
	WorkingTree string
	RefreshedAt *time.Time
}

// Editable is a backend capability, not an audience/role or filesystem-mode
// inference. A local view still needs the caller's normal write preflight.
func (v View) Editable() bool { return v.Backend == LocalBackend }

// CacheAgeSeconds reports successful-refresh age. Nil preserves unknown
// freshness for legacy caches; filesystem timestamps do not establish it.
func (v View) CacheAgeSeconds(now time.Time) *int64 {
	if v.RefreshedAt == nil {
		return nil
	}
	seconds := max(int64(0), int64(now.Sub(*v.RefreshedAt)/time.Second))
	return &seconds
}

// ViewSource extends a reader with backend metadata. Cache implementations
// provide this alongside Source, without adding storage details to config.
type ViewSource interface {
	Source
	View() View
}

// ViewOf fails closed for providers that do not expose a recognized backend.
func ViewOf(provider Source) View {
	if described, ok := provider.(ViewSource); ok {
		return described.View()
	}
	return View{}
}

func (s *filesSource) View() View {
	if s.cfg.IsRepositoryFiles() {
		view := View{Backend: RepositoryBackend, ReadPath: s.cfg.Path}
		if s.snapshot != nil {
			refreshed := s.snapshot.State.RefreshedAt
			view.Revision, view.RefreshedAt = s.snapshot.State.Commit, &refreshed
		}
		return view
	}
	return View{Backend: LocalBackend, ReadPath: s.cfg.Path, WorkingTree: "live"}
}

func (s *planSource) View() View {
	if s.snapshot == nil {
		return View{Backend: IssueBackend}
	}
	refreshed := s.snapshot.State.RefreshedAt
	return View{Backend: IssueBackend, ReadPath: s.snapshot.Dir, RefreshedAt: &refreshed}
}

// unavailableSource stands in for a cached source without a usable published
// generation. It keeps the source's IDs and reports the repair on every use.
type unavailableSource struct {
	cfg config.Source
	err error
}

func (s *unavailableSource) Name() string                 { return s.cfg.Name }
func (s *unavailableSource) View() View                   { return View{Backend: RepositoryBackend} }
func (s *unavailableSource) CheckAvailability() error     { return s.err }
func (s *unavailableSource) Scan() ([]entry.Entry, error) { return nil, s.err }

func (s *unavailableSource) Owns(id string) bool {
	return strings.HasPrefix(id, s.cfg.Name+":")
}

func (s *unavailableSource) Get(id string) (entry.Entry, bool, error) {
	if !s.Owns(id) {
		return entry.Entry{}, false, nil
	}
	return entry.Entry{}, false, s.err
}
