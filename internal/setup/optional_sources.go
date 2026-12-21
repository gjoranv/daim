package setup

import (
	"fmt"
	"io"
	"strings"

	"github.com/gjoranv/daim/internal/config"
)

// sourcesGuide documents source declarations when the distribution supplies
// no guide of its own for its suggestions.
const sourcesGuide = "https://github.com/gjoranv/daim/blob/main/docs/sources.md"

func (p *Plan) printOptionalSources(out io.Writer) {
	suggestions := p.opts.Profile.Suggestions
	if p.opts.Remove || p.pending != nil || p.finished != nil || len(p.Problems) != 0 || len(suggestions) == 0 {
		return
	}
	fmt.Fprintf(out, "\nOptional recall sources: add chosen declarations to %s.\n", p.configuration.Path)
	for _, suggestion := range suggestions {
		fmt.Fprintf(out, "  %s: %s (%s).\n", suggestion.Purpose, suggestion.Source.Repo, describeScope(suggestion.Source))
	}
	fmt.Fprintln(out, "Cached file sources need Git access. Personal plans, notes, and agent-memory staging use your own repositories or paths.")
	guide := p.opts.Profile.Guides.OptionalSources
	if guide == "" {
		guide = sourcesGuide
	}
	fmt.Fprintln(out, "Configuration examples:", guide)
}

// describeScope summarizes what a suggested declaration reads, from the
// declaration itself, so the summary cannot contradict it.
func describeScope(sc config.Source) string {
	if sc.IsIssueMirror() {
		state := sc.State
		if state == "" {
			state = "all"
		}
		return state + " issues; needs authenticated gh and daim sync"
	}
	parts := []string{"repository root"}
	if sc.Subpath != "" {
		parts[0] = sc.Subpath
	}
	if len(sc.Include) != 0 {
		parts = append(parts, "include "+strings.Join(sc.Include, ", "))
	}
	if len(sc.Exclude) != 0 {
		parts = append(parts, "exclude "+strings.Join(sc.Exclude, ", "))
	}
	return strings.Join(parts, "; ")
}
