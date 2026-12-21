package source

import (
	"fmt"

	"github.com/gjoranv/daim/internal/entry"
)

// RecallScanner retains safe entries when individual documentation files are
// rejected. A non-nil error means the source is unavailable. A successful empty
// scan still represents a usable source.
// Scan remains the complete, strict validation path for other commands.
type RecallScanner interface {
	ScanForRecall() ([]entry.Entry, []error, error)
}

// RejectedFile identifies one entry that could not be read safely.
type RejectedFile struct {
	Source, ID, Location, Problem string
	Err                           error
}

func (e *RejectedFile) Error() string {
	return fmt.Sprintf("source %q rejected file %q: %s; use a regular, readable file or exclude it from this source", e.Source, e.Location, e.Problem)
}

func (e *RejectedFile) Unwrap() error { return e.Err }

func (s *filesSource) ScanForRecall() ([]entry.Entry, []error, error) {
	roots, err := s.roots()
	if err != nil {
		return nil, nil, err
	}
	var entries []entry.Entry
	var rejected []error
	for _, r := range roots {
		var es []entry.Entry
		if s.cfg.Role == "docs" || s.cfg.IsRepositoryFiles() {
			es, err = s.scanConfinedRootWith(r, func(e *RejectedFile) error {
				rejected = append(rejected, e)
				return nil
			})
		} else {
			es, err = s.scanRoot(r)
		}
		if err != nil {
			return nil, rejected, err
		}
		entries = append(entries, es...)
	}
	return entries, rejected, nil
}
