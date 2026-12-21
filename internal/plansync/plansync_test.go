package plansync

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
)

var testStart = time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

// fakeGH records each invocation on one line and answers GraphQL requests
// from page files chosen by the after cursor and issue number, or fails or
// hangs as the environment asks.
const fakeGH = `#!/bin/sh
printf '%s ' "$@" | tr '\n' ' ' >> "$GH_CALL_LOG"; echo >> "$GH_CALL_LOG"
if [ -n "$GH_FAIL" ]; then echo "$GH_FAIL" >&2; exit 1; fi
if [ -n "$GH_HANG" ]; then exec sleep 30; fi
after=first; number=
for a in "$@"; do
  case "$a" in after=*) after=${a#after=} ;; number=*) number=${a#number=} ;; esac
done
if [ -n "$number" ]; then cat "$GH_PAGES/comments-$number-$after.json"; else cat "$GH_PAGES/issues-$after.json"; fi
`

// fixtureIssue is one issue served by the fake API. Comments beyond the
// first page are served by commentPage.
type fixtureIssue struct {
	number   int
	body     string
	comments []commentRecord
	total    int
	next     string
}

func comment(issue, n int) commentRecord {
	return commentRecord{ID: fmt.Sprintf("IC_%d_%d", issue, n), Body: fmt.Sprintf("comment %d", n),
		URL: fmt.Sprintf("https://github.com/acme/notes/issues/%d#issuecomment-%d%03d", issue, issue, n), CreatedAt: "2026-01-03T00:00:00Z"}
}

func simpleIssue(number int, comments int) fixtureIssue {
	issue := fixtureIssue{number: number, body: fmt.Sprintf("body %d", number), total: comments}
	for n := 1; n <= comments; n++ {
		issue.comments = append(issue.comments, comment(number, n))
	}
	return issue
}

func (f fixtureIssue) node() map[string]any {
	if f.comments == nil {
		f.comments = []commentRecord{}
	}
	return map[string]any{
		"number": f.number, "title": fmt.Sprintf("Issue %d", f.number), "body": f.body,
		"url": fmt.Sprintf("https://github.com/acme/notes/issues/%d", f.number), "state": "OPEN",
		"createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-02T00:00:00Z",
		"comments": map[string]any{"totalCount": f.total, "nodes": f.comments,
			"pageInfo": map[string]any{"hasNextPage": f.next != "", "endCursor": f.next}},
	}
}

// tester syncs one issue mirror against a fake gh into a temporary cache.
type tester struct {
	t        *testing.T
	cacheDir string
	source   config.Source
	pages    string
	calls    string
}

func newTester(t *testing.T) *tester {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	c := &tester{
		t: t, cacheDir: filepath.Join(dir, "cache"),
		source: config.Source{Name: "plans", Audience: "operator", Role: "plans", Repo: "acme/notes", State: "all"},
		pages:  filepath.Join(dir, "pages"), calls: filepath.Join(dir, "calls"),
	}
	if err := os.Mkdir(c.pages, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_PAGES", c.pages)
	t.Setenv("GH_CALL_LOG", c.calls)
	c.list(simpleIssue(1, 1), simpleIssue(2, 0))
	return c
}

// serve writes one response file for the fake API.
func (c *tester) serve(name string, response string) {
	c.t.Helper()
	if err := os.WriteFile(filepath.Join(c.pages, name+".json"), []byte(response), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func issuesResponse(next string, issues ...fixtureIssue) string {
	nodes := []map[string]any{}
	for _, issue := range issues {
		nodes = append(nodes, issue.node())
	}
	data, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"issues": map[string]any{
		"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": next != "", "endCursor": next}}}}})
	return string(data)
}

// list serves the given issues as one complete page.
func (c *tester) list(issues ...fixtureIssue) {
	c.t.Helper()
	c.serve("issues-first", issuesResponse("", issues...))
}

func (c *tester) sync(at time.Time, force bool) Result {
	c.t.Helper()
	return Sync(context.Background(), c.cacheDir, c.source, force, at)
}

func (c *tester) mustSync(at time.Time, force bool, want cache.Outcome) Result {
	c.t.Helper()
	r := c.sync(at, force)
	if r.Outcome != want || r.Err != nil {
		c.t.Fatalf("outcome = %s, err = %v, want %s", r.Outcome, r.Err, want)
	}
	return r
}

func (c *tester) expectFailure(want string) {
	c.t.Helper()
	r := c.sync(testStart, false)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), want) {
		c.t.Fatalf("result = %+v, want failure containing %q", r, want)
	}
}

func (c *tester) current() (*cache.State, string) {
	c.t.Helper()
	store, err := cache.For(c.cacheDir, c.source.Name)
	if err != nil {
		c.t.Fatal(err)
	}
	state, dir, err := store.Current(cache.IdentityFor(c.source))
	if err != nil {
		c.t.Fatal(err)
	}
	return state, dir
}

func (c *tester) files() []string {
	c.t.Helper()
	_, dir := c.current()
	entries, err := os.ReadDir(dir)
	if err != nil {
		c.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (c *tester) stored(number int) issueRecord {
	c.t.Helper()
	_, dir := c.current()
	data, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%d.json", number)))
	if err != nil {
		c.t.Fatal(err)
	}
	var issue issueRecord
	if err := json.Unmarshal(data, &issue); err != nil {
		c.t.Fatal(err)
	}
	return issue
}

func (c *tester) callLog() []string {
	c.t.Helper()
	data, _ := os.ReadFile(c.calls)
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestSyncPublishesCompleteListing(t *testing.T) {
	c := newTester(t)
	r := c.mustSync(testStart, false, cache.Published)
	if r.Issues != 2 || !slices.Equal(c.files(), []string{"1.json", "2.json"}) {
		t.Fatalf("result = %+v, files = %v", r, c.files())
	}
	issue := c.stored(1)
	if issue.Number != 1 || issue.Title != "Issue 1" || issue.Body != "body 1" || issue.State != "OPEN" ||
		issue.URL != "https://github.com/acme/notes/issues/1" || !slices.Equal(issue.Comments, []commentRecord{comment(1, 1)}) {
		t.Fatalf("stored issue = %+v", issue)
	}
	calls := c.callLog()
	for _, want := range []string{"api graphql", "--hostname github.com", "owner=acme", "name=notes", "states: [OPEN, CLOSED]"} {
		if len(calls) != 1 || !strings.Contains(calls[0], want) {
			t.Errorf("gh calls should be one request containing %q: %v", want, calls)
		}
	}
}

func TestIssuesAndCommentsArePaginatedCompletely(t *testing.T) {
	c := newTester(t)
	long := simpleIssue(1, 0)
	long.comments, long.total, long.next = []commentRecord{comment(1, 1), comment(1, 2)}, 3, "k1"
	c.serve("issues-first", issuesResponse("p1", long))
	c.serve("issues-p1", issuesResponse("", simpleIssue(2, 0)))
	rest, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"issue": map[string]any{
		"comments": map[string]any{"totalCount": 3, "nodes": []commentRecord{comment(1, 3)},
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}}}}})
	c.serve("comments-1-k1", string(rest))
	c.mustSync(testStart, false, cache.Published)
	if got := c.stored(1).Comments; !slices.Equal(got, []commentRecord{comment(1, 1), comment(1, 2), comment(1, 3)}) {
		t.Fatalf("comments = %+v", got)
	}
	if !slices.Equal(c.files(), []string{"1.json", "2.json"}) || len(c.callLog()) != 3 {
		t.Fatalf("files = %v after calls %v", c.files(), c.callLog())
	}
}

func TestTruncatedCommentsFail(t *testing.T) {
	c := newTester(t)
	short := simpleIssue(1, 2)
	short.total = 161
	c.list(short)
	c.expectFailure("listed 2 of its 161 comments")
}

func TestMalformedResponsesFailWithoutPublishing(t *testing.T) {
	for name, test := range map[string]struct {
		response string
		want     string
	}{
		"null":                     {"null", "no data"},
		"null data":                {`{"data":null}`, "no data"},
		"missing repository":       {`{"data":{"repository":null}}`, "not found"},
		"API error":                {`{"data":null,"errors":[{"message":"Could not resolve"}]}`, "Could not resolve"},
		"stalled pagination":       {`{"data":{"repository":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":""}}}}}`, "did not advance"},
		"not a JSON response":      {"<html>", "parse GitHub response"},
		"repeated issue":           {issuesResponse("", simpleIssue(1, 0), simpleIssue(1, 0)), "invalid or repeated"},
		"missing issues":           {`{"data":{"repository":{}}}`, "missing its issues"},
		"null issues":              {`{"data":{"repository":{"issues":null}}}`, "missing its issues"},
		"null pageInfo":            {`{"data":{"repository":{"issues":{"nodes":[],"pageInfo":null}}}}`, "missing its issues"},
		"missing hasNextPage":      {`{"data":{"repository":{"issues":{"nodes":[],"pageInfo":{}}}}}`, "missing its issues"},
		"null nodes":               {`{"data":{"repository":{"issues":{"nodes":null,"pageInfo":{"hasNextPage":false}}}}}`, "missing its issues"},
		"missing number":           {issueWith("number", absent), "incomplete issue: missing number"},
		"invalid number":           {issueWith("number", 0), "invalid or repeated"},
		"empty url":                {issueWith("url", ""), "invalid or repeated"},
		"null title":               {issueWith("title", nil), "incomplete issue: missing title"},
		"missing state":            {issueWith("state", absent), "incomplete issue: missing state"},
		"missing timestamp":        {issueWith("updatedAt", absent), "incomplete issue: missing updatedAt"},
		"wrong field type":         {issueWith("body", []string{}), "cannot unmarshal"},
		"missing comments":         {issueWith("comments", absent), "incomplete issue: missing comments"},
		"missing total":            {issueWith("comments", map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false}}), "missing its comments"},
		"null comment nodes":       {issueWith("comments", map[string]any{"totalCount": 0, "nodes": nil, "pageInfo": map[string]any{"hasNextPage": false}}), "missing its comments"},
		"empty comment":            {issueWith("comments", commentsOf(map[string]any{})), "incomplete comment: missing id"},
		"comment without body":     {issueWith("comments", commentsOf(map[string]any{"id": "IC_1", "url": "u", "createdAt": "2026-01-03T00:00:00Z"})), "incomplete comment: missing body"},
		"comment without identity": {issueWith("comments", commentsOf(map[string]any{"id": "", "body": "b", "url": "", "createdAt": "2026-01-03T00:00:00Z"})), "without an ID or URL"},
		"repeated comment":         {issuesResponse("", repeatedComment()), "repeated comment"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTester(t)
			c.mustSync(testStart.Add(-2*time.Hour), false, cache.Published)
			before, _ := c.current()
			c.serve("issues-first", test.response)
			c.expectFailure(test.want)
			after, _ := c.current()
			if after.Generation != before.Generation || !after.RefreshedAt.Equal(before.RefreshedAt) {
				t.Fatalf("a malformed response replaced the mirror: %+v", after)
			}
		})
	}
}

// absent marks a field that issueWith removes rather than sets.
var absent = struct{}{}

// issueWith serves issue 1 complete except for one changed or removed field.
func issueWith(field string, value any) string {
	node := simpleIssue(1, 0).node()
	if value == absent {
		delete(node, field)
	} else {
		node[field] = value
	}
	data, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"issues": map[string]any{
		"nodes": []any{node}, "pageInfo": map[string]any{"hasNextPage": false}}}}})
	return string(data)
}

// commentsOf is a complete comment connection holding the given comments.
func commentsOf(comments ...map[string]any) map[string]any {
	return map[string]any{"totalCount": len(comments), "nodes": comments, "pageInfo": map[string]any{"hasNextPage": false}}
}

func repeatedComment() fixtureIssue {
	issue := simpleIssue(1, 0)
	issue.comments, issue.total = []commentRecord{comment(1, 1), comment(1, 1)}, 2
	return issue
}

func TestEmptyBodiesArePublished(t *testing.T) {
	c := newTester(t)
	empty := simpleIssue(1, 1)
	empty.body = ""
	empty.comments[0].Body = ""
	c.list(empty)
	c.mustSync(testStart, false, cache.Published)
	if issue := c.stored(1); issue.Body != "" || issue.Comments[0].Body != "" {
		t.Fatalf("stored issue = %+v", issue)
	}
}

func TestRequestsTargetTheDeclaredHost(t *testing.T) {
	c := newTester(t)
	t.Setenv("GH_HOST", "github.enterprise.test")
	t.Setenv("GH_REPO", "other/repo")
	c.mustSync(testStart, false, cache.Published)
	if call := c.callLog()[0]; !strings.Contains(call, "--hostname github.com") || !strings.Contains(call, "owner=acme") {
		t.Fatalf("shorthand declaration followed gh defaults: %s", call)
	}
	c.source.Repo = "GitHub.acme.test/acme/notes"
	c.mustSync(testStart, true, cache.Published)
	if call := c.callLog()[1]; !strings.Contains(call, "--hostname GitHub.acme.test") {
		t.Fatalf("Enterprise host spelling changed: %s", call)
	}
}

func TestStateFilterSelectsIssueStates(t *testing.T) {
	c := newTester(t)
	c.source.State = "open"
	c.mustSync(testStart, false, cache.Published)
	if call := c.callLog()[0]; !strings.Contains(call, "states: [OPEN]") {
		t.Fatalf("open filter request: %s", call)
	}
}

func TestSuccessfulEmptyListingIsPublished(t *testing.T) {
	c := newTester(t)
	c.list()
	r := c.mustSync(testStart, false, cache.Published)
	state, _ := c.current()
	if r.Issues != 0 || state.Count != 0 || len(c.files()) != 0 {
		t.Fatalf("result = %+v, state = %+v", r, state)
	}
}

func TestUnchangedListingAdvancesFreshnessOnly(t *testing.T) {
	c := newTester(t)
	c.mustSync(testStart, false, cache.Published)
	before, _ := c.current()
	c.list(simpleIssue(2, 0), simpleIssue(1, 1))
	later := testStart.Add(2 * time.Hour)
	c.mustSync(later, false, cache.Unchanged)
	after, _ := c.current()
	if after.Generation != before.Generation || !after.RefreshedAt.Equal(later) {
		t.Fatalf("state = %+v", after)
	}
}

func TestChangedListingPublishesWithoutRemovedIssues(t *testing.T) {
	c := newTester(t)
	c.mustSync(testStart, false, cache.Published)
	edited := simpleIssue(1, 1)
	edited.body = "edited"
	c.list(edited)
	c.mustSync(testStart.Add(2*time.Hour), false, cache.Published)
	if got := c.files(); !slices.Equal(got, []string{"1.json"}) || c.stored(1).Body != "edited" {
		t.Fatalf("files = %v", got)
	}
}

func TestFreshMirrorIsNotFetchedUnlessForced(t *testing.T) {
	c := newTester(t)
	c.mustSync(testStart, false, cache.Published)
	before, _ := c.current()
	if r := c.mustSync(testStart.Add(30*time.Minute), false, cache.Fresh); r.Issues != 2 || len(c.callLog()) != 1 {
		t.Fatalf("fresh result = %+v after gh calls %v", r, c.callLog())
	}
	c.mustSync(testStart.Add(31*time.Minute), true, cache.Published)
	after, _ := c.current()
	if after.Generation == before.Generation || len(c.callLog()) != 2 {
		t.Fatalf("forced refresh reused generation or skipped gh: %+v", after)
	}
}

func TestChangedStateFilterIsRefetched(t *testing.T) {
	c := newTester(t)
	c.mustSync(testStart, false, cache.Published)
	c.source.State = "open"
	c.list(simpleIssue(1, 1))
	c.mustSync(testStart.Add(time.Minute), false, cache.Published)
	if got := c.files(); !slices.Equal(got, []string{"1.json"}) {
		t.Fatalf("files = %v", got)
	}
}

func TestFailedListingKeepsPublishedState(t *testing.T) {
	c := newTester(t)
	c.mustSync(testStart, false, cache.Published)
	before, _ := c.current()
	t.Setenv("GH_FAIL", "HTTP 401: Bad credentials")
	r := c.sync(testStart.Add(2*time.Hour), false)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "Bad credentials") {
		t.Fatalf("result = %+v", r)
	}
	after, _ := c.current()
	if after.Generation != before.Generation || !after.RefreshedAt.Equal(testStart) {
		t.Fatalf("state after failure = %+v", after)
	}
}

func TestMissingGHFails(t *testing.T) {
	c := newTester(t)
	t.Setenv("PATH", t.TempDir())
	c.expectFailure("install and authenticate gh")
}

// Killing the process group is covered by the procgroup tests; these check
// that issue sync reports a hung gh.
func TestHungGHTimesOut(t *testing.T) {
	c := newTester(t)
	t.Setenv("GH_HANG", "1")
	original := commandTimeout
	commandTimeout = 300 * time.Millisecond
	t.Cleanup(func() { commandTimeout = original })
	started := time.Now()
	c.expectFailure("timed out")
	if time.Since(started) > 10*time.Second {
		t.Fatalf("timeout took %s", time.Since(started))
	}
}

func TestInterruptedSyncFails(t *testing.T) {
	c := newTester(t)
	t.Setenv("GH_HANG", "1")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	r := Sync(ctx, c.cacheDir, c.source, false, testStart)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "interrupted") {
		t.Fatalf("result = %+v", r)
	}
}

// A previously published mirror that no longer verifies is fetched again
// rather than reported as fresh.
func TestDamagedMirrorIsReplacedNotReused(t *testing.T) {
	c := newTester(t)
	c.mustSync(testStart, false, cache.Published)
	_, dir := c.current()
	if err := os.Remove(filepath.Join(dir, "1.json")); err != nil {
		t.Fatal(err)
	}
	c.mustSync(testStart.Add(time.Minute), false, cache.Published)
	if got := c.files(); !slices.Equal(got, []string{"1.json", "2.json"}) {
		t.Fatalf("files = %v", got)
	}
}
