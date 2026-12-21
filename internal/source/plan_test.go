package source

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

const sampleIssue = `{
  "number": 54,
  "title": "Durable memory",
  "body": "## What\nThe body prose.",
  "url": "https://github.com/acme/notes/issues/54",
  "state": "OPEN",
  "createdAt": "2026-07-01T10:00:00Z",
  "updatedAt": "2026-07-11T12:00:00Z",
  "comments": [
    {
      "id": "IC_node1",
      "body": "### Steps\nStep prose.",
      "url": "https://github.com/acme/notes/issues/54#issuecomment-111",
      "createdAt": "2026-07-10T18:50:40Z"
    }
  ]
}`

// publishedPlanSource builds a reader for a mirror whose published generation
// holds the given issue files, as a successful sync leaves it.
func publishedPlanSource(t *testing.T, sc config.Source, files map[string]string) *planSource {
	t.Helper()
	cacheDir := t.TempDir()
	cachetest.Publish(t, cacheDir, sc, files)
	return newPlanSource(sc, cacheDir)
}

func TestPlanChunkingAndIDs(t *testing.T) {
	s := publishedPlanSource(t, config.Source{
		Name: "plans", Audience: "operator", Role: "plans", Repo: "acme/notes", Reviewed: boolPtr(false),
	}, map[string]string{"54.json": sampleIssue})

	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 chunks (body + 1 comment), got %d", len(entries))
	}

	byID := map[string]entry.Entry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	// Ids are owner-qualified so same-basename repos never collide.
	body, ok := byID["acme/notes#54/body"]
	if !ok {
		t.Errorf("missing body chunk id; got %v", ids(entries))
	}
	if c, ok := byID["acme/notes#54/comment-111"]; !ok {
		t.Errorf("missing comment chunk id (stable numeric); got %v", ids(entries))
	} else if c.Title != "Durable memory: Steps" {
		t.Errorf("comment title = %q", c.Title)
	}
	// Body chunk carries the issue's updatedAt, not a zero timestamp.
	if body.Timestamp.IsZero() {
		t.Error("body chunk should inherit the issue timestamp")
	}

	if !s.Owns("acme/notes#54/body") {
		t.Error("Owns should match its owner-qualified prefix")
	}
	e, ok, err := s.Get("acme/notes#54/comment-111")
	if err != nil || !ok {
		t.Fatalf("Get failed: ok=%v err=%v", ok, err)
	}
	if e.Body == "" {
		t.Error("comment body empty")
	}
}

func ids(entries []entry.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}

func TestPlanScanSuccessfulEmptyMirror(t *testing.T) {
	s := publishedPlanSource(t, config.Source{Name: "plans", Repo: "acme/notes"}, nil)
	entries, err := s.Scan()
	if err != nil || s.CheckAvailability() != nil {
		t.Fatalf("a synced empty mirror should be usable: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("want 0 entries, got %d", len(entries))
	}
}

// A mirror is usable only when a sync published a generation for the current
// declaration. The old plans directory is never read.
func TestPlanMirrorAvailability(t *testing.T) {
	sc := config.Source{Name: "plans", Repo: "acme/notes", State: "all"}
	publish := func(files map[string]string) func(*testing.T, string) {
		return func(t *testing.T, cacheDir string) { cachetest.Publish(t, cacheDir, sc, files) }
	}
	sample := func(change func(issue map[string]any)) map[string]string {
		return map[string]string{"54.json": cachedIssue(change)}
	}
	identified := func(id, url string) map[string]any {
		return map[string]any{"id": id, "body": "b", "url": url, "createdAt": "2026-07-10T18:50:40Z"}
	}
	for name, test := range map[string]struct {
		prepare func(t *testing.T, cacheDir string)
		status  string
		problem string
		// opened marks damage the cache finds when the source is opened,
		// before any issue is read.
		opened bool
	}{
		"never synced": {
			prepare: func(t *testing.T, cacheDir string) {
				writeFile(t, filepath.Join(cacheDir, "plans", "acme_notes"), "54.json", sampleIssue)
			},
			status: "missing", problem: "has not been synchronized",
		},
		"synced for another state filter": {
			prepare: func(t *testing.T, cacheDir string) {
				other := sc
				other.State = "open"
				cachetest.Publish(t, cacheDir, other, map[string]string{"54.json": sampleIssue})
			},
			status: "missing", problem: "different declaration",
		},
		"malformed issue file": {prepare: publish(map[string]string{"54.json": "{"}), status: "error", problem: "54.json is incomplete"},
		"removed issue file": {
			prepare: func(t *testing.T, cacheDir string) {
				cachetest.Publish(t, cacheDir, sc, map[string]string{"54.json": sampleIssue})
				removePublished(t, cacheDir, sc, "54.json")
			},
			status: "error", problem: `missing "54.json"`, opened: true,
		},
		"issue without a number":        {prepare: publish(sample(func(i map[string]any) { delete(i, "number") })), status: "error", problem: "missing number"},
		"null body":                     {prepare: publish(sample(func(i map[string]any) { i["body"] = nil })), status: "error", problem: "missing body"},
		"missing comments":              {prepare: publish(sample(func(i map[string]any) { delete(i, "comments") })), status: "error", problem: "missing comments"},
		"comment without a body":        {prepare: publish(sample(func(i map[string]any) { delete(i["comments"].([]any)[0].(map[string]any), "body") })), status: "error", problem: "comment: missing body"},
		"number differs from file name": {prepare: publish(map[string]string{"55.json": sampleIssue}), status: "error", problem: "does not describe issue 55"},
		"wrong field type":              {prepare: publish(sample(func(i map[string]any) { i["body"] = []any{} })), status: "error", problem: "cannot parse"},
		"comment without an identity":   {prepare: publish(sample(func(i map[string]any) { i["comments"] = []any{identified("", "")} })), status: "error", problem: "without an identity"},
		"repeated comment": {
			prepare: publish(sample(func(i map[string]any) {
				comment := identified("IC_1", "https://github.com/acme/notes/issues/54#issuecomment-111")
				i["comments"] = []any{comment, comment}
			})),
			status: "error", problem: "repeated comment",
		},
		"unexpected file": {prepare: publish(map[string]string{"notes.txt": "x"}), status: "error", problem: "unexpected entry"},
	} {
		t.Run(name, func(t *testing.T) {
			cacheDir := t.TempDir()
			test.prepare(t, cacheDir)
			s := newPlanSource(sc, cacheDir)
			// Damaged content is found when reading; a missing or mismatched
			// cache is known before any read.
			if err := s.CheckAvailability(); (err == nil) != (test.status == "error" && !test.opened) {
				t.Fatalf("CheckAvailability = %v", err)
			}
			hint := map[string]string{"missing": "run daim sync", "error": "daim sync --force"}[test.status]
			_, err := s.Scan()
			if AvailabilityStatus(err) != test.status || !strings.Contains(fmt.Sprint(err), test.problem) || !strings.Contains(fmt.Sprint(err), hint) {
				t.Fatalf("Scan = %v, want status %s with %q and hint %q", err, test.status, test.problem, hint)
			}
			if _, _, err := s.Get("acme/notes#54/body"); err == nil {
				t.Fatal("Get succeeded on an unusable mirror")
			}
		})
	}
}

// cachedIssue is the sample issue as sync stores it, after one change.
func cachedIssue(change func(issue map[string]any)) string {
	var issue map[string]any
	if err := json.Unmarshal([]byte(sampleIssue), &issue); err != nil {
		panic(err)
	}
	change(issue)
	data, _ := json.Marshal(issue)
	return string(data)
}

// removePublished deletes one file from a source's published generation, as
// outside damage to the cache would.
func removePublished(t *testing.T, cacheDir string, sc config.Source, name string) {
	t.Helper()
	store, err := cache.For(cacheDir, sc.Name)
	if err != nil {
		t.Fatal(err)
	}
	_, dir, err := store.Current(cache.IdentityFor(sc))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

// Every chunk of an issue carries that issue as its parent, so a consumer can
// recognize siblings without parsing ids. It is the canonical owner-qualified
// ref, not the shortened display form.
func TestPlanChunksCarryTheirParent(t *testing.T) {
	s := publishedPlanSource(t, config.Source{
		Name: "plans", Audience: "operator", Role: "plans", Repo: "acme/notes", Reviewed: boolPtr(false),
	}, map[string]string{"54.json": sampleIssue})

	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Parent != "acme/notes#54" {
			t.Errorf("%s: parent = %q, want acme/notes#54", e.ID, e.Parent)
		}
	}
}
