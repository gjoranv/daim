package source

import (
	"fmt"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

// planCfg builds a config of plan sources over the given owner/name repos.
func planCfg(repos ...string) *config.Config {
	c := &config.Config{}
	for i, r := range repos {
		c.Sources = append(c.Sources, config.Source{
			Name: fmt.Sprintf("p%d", i), Repo: r,
		})
	}
	return c
}

func TestExpandID(t *testing.T) {
	// Unambiguous short form expands to canonical.
	if got := ExpandID(planCfg("acme/notes"), "notes#54/body"); got != "acme/notes#54/body" {
		t.Errorf("expand = %q, want acme/notes#54/body", got)
	}
	// Ambiguous basename stays short (caller resolution then fails cleanly).
	if got := ExpandID(planCfg("acme/notes", "other/notes"), "notes#54/body"); got != "notes#54/body" {
		t.Errorf("ambiguous expand = %q, want unchanged", got)
	}
	// Already owner-qualified stays as-is.
	if got := ExpandID(planCfg("acme/notes"), "acme/notes#54/body"); got != "acme/notes#54/body" {
		t.Errorf("qualified expand = %q, want unchanged", got)
	}
	// A files id carries no '#', so it is never rewritten.
	if got := ExpandID(planCfg("acme/notes"), "common:net/tls.md"); got != "common:net/tls.md" {
		t.Errorf("files id = %q, want unchanged", got)
	}
}

func TestExpandIDUsesConfiguredIssueAliases(t *testing.T) {
	for _, test := range []struct {
		repos    []string
		id, want string
	}{
		{[]string{"github.com/acme/notes"}, "acme/notes#54/body", "github.com/acme/notes#54/body"},
		{[]string{"acme/notes"}, "github.com/acme/notes#54/body", "acme/notes#54/body"},
		{[]string{"acme/notes", "github.com/acme/notes"}, "github.com/acme/notes#54/body", "github.com/acme/notes#54/body"},
		{[]string{"github.com/acme/notes", "acme/notes"}, "acme/notes#54/body", "acme/notes#54/body"},
		{[]string{"GitHub.acme.test/Acme/Notes"}, "github.acme.test/Acme/Notes#54/body", "GitHub.acme.test/Acme/Notes#54/body"},
		{[]string{"GitHub.acme.test:8443/Acme/Notes"}, "github.acme.test:8443/Acme/Notes#54/body", "GitHub.acme.test:8443/Acme/Notes#54/body"},
		{[]string{"github.acme.test/acme/notes"}, "acme/notes#54/body", "acme/notes#54/body"},
		{[]string{"acme/notes"}, "github.acme.test/acme/notes#54/body", "github.acme.test/acme/notes#54/body"},
		{[]string{"acme/notes"}, "team/docs:entry.md#section", "team/docs:entry.md#section"},
	} {
		t.Run(test.id+"/"+test.repos[0], func(t *testing.T) {
			if got := ExpandID(planCfg(test.repos...), test.id); got != test.want {
				t.Fatalf("expanded ID = %q, want %q", got, test.want)
			}
		})
	}
}
