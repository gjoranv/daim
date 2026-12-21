// Package plansync mirrors GitHub plan issues to the local cache through the
// GraphQL API of the `gh` CLI. Using `gh` reuses the user's existing GitHub auth
// and keeps token management out of daim, at the cost of a runtime dependency
// on `gh` for issue sources only. Each refresh pages through every issue and
// comment and publishes a complete generation through the shared cache store.
package plansync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/procgroup"
)

// commandTimeout bounds the gh call, so an unreachable API fails the refresh
// instead of stalling the sync. Tests shorten it.
var commandTimeout = 2 * time.Minute

// Result describes one issue mirror's refresh.
type Result struct {
	Source  string
	Repo    string
	Outcome cache.Outcome
	Issues  int
	Err     error
}

// Sync refreshes one issue mirror. Without force, a mirror refreshed within the
// refresh interval for the same declaration is left alone. Cancelling ctx
// stops a running gh call.
func Sync(ctx context.Context, cacheDir string, sc config.Source, force bool, now time.Time) Result {
	result := Result{Source: sc.Name, Repo: sc.Repo}
	fail := func(err error) Result {
		result.Outcome, result.Err = cache.Failed, err
		return result
	}
	store, err := cache.For(cacheDir, sc.Name)
	if err != nil {
		return fail(err)
	}
	w, err := store.Lock()
	if errors.Is(err, cache.ErrBusy) {
		result.Outcome, result.Err = cache.Busy, err
		return result
	}
	if err != nil {
		return fail(err)
	}
	defer w.Close()
	identity := cache.IdentityFor(sc)
	previous, err := store.Load()
	if err != nil || !store.Usable(previous.Identity) {
		// A generation that no longer verifies is replaced, never reused as
		// fresh or unchanged.
		previous = nil
	}
	if previous != nil && !force && previous.Fresh(identity, now) {
		result.Outcome, result.Issues = cache.Fresh, previous.Count
		return result
	}

	issues, err := listIssues(ctx, sc)
	if err != nil {
		return fail(err)
	}
	result.Issues = len(issues)
	hash := listingHash(issues)
	if previous != nil && !force && previous.Identity.Equal(identity) && previous.ListingHash == hash {
		if err := w.Refresh(*previous, now); err != nil {
			return fail(err)
		}
		result.Outcome = cache.Unchanged
		return result
	}

	gen, err := w.NewGeneration(now)
	if err != nil {
		return fail(err)
	}
	for _, issue := range issues {
		if err := gen.WriteFile(strconv.Itoa(issue.Number)+".json", issue.Raw); err != nil {
			gen.Discard()
			return fail(err)
		}
	}
	next := cache.State{Identity: identity, ListingHash: hash, Count: len(issues)}
	// Publish owns the generation from here and discards it only when it was
	// not published.
	if err := w.Publish(gen, next, now); err != nil {
		return fail(err)
	}
	result.Outcome = cache.Published
	return result
}

// listedIssue is one complete issue. Raw is the stored file, in the shape the
// issue reader expects.
type listedIssue struct {
	Number int
	Raw    json.RawMessage
}

// issueFields are the issue attributes stored as GitHub returns them.
type issueFields struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	State     string `json:"state"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// issueRecord and commentRecord are the stored issue shape.
type issueRecord struct {
	issueFields
	Comments []commentRecord `json:"comments"`
}

type commentRecord struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	CreatedAt string `json:"createdAt"`
}

// The response types use pointers for required fields, so an absent or null
// field is an error rather than a zero value that reads as an empty listing.
type pageInfo struct {
	HasNextPage *bool  `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

func (p *pageInfo) present() bool { return p != nil && p.HasNextPage != nil }

type commentConnection struct {
	TotalCount *int               `json:"totalCount"`
	PageInfo   *pageInfo          `json:"pageInfo"`
	Nodes      *[]json.RawMessage `json:"nodes"`
}

func (c *commentConnection) present() bool {
	return c != nil && c.TotalCount != nil && c.PageInfo.present() && c.Nodes != nil
}

type issueConnection struct {
	PageInfo *pageInfo          `json:"pageInfo"`
	Nodes    *[]json.RawMessage `json:"nodes"`
}

// The fields every issue and comment must carry. GitHub never omits them, so
// an absent or null one means a broken response rather than an empty value.
var (
	issueFieldNames   = []string{"number", "title", "body", "url", "state", "createdAt", "updatedAt", "comments"}
	commentFieldNames = []string{"id", "body", "url", "createdAt"}
)

// decodeRecord decodes one issue or comment after checking that each of its
// required fields is present and not null, so a missing field cannot pass as
// an empty value. Empty strings are valid.
func decodeRecord(raw json.RawMessage, out any, fields []string) error {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(raw, &present); err != nil {
		return err
	}
	for _, field := range fields {
		if value, ok := present[field]; !ok || string(value) == "null" {
			return fmt.Errorf("missing %s", field)
		}
	}
	return json.Unmarshal(raw, out)
}

type issueNode struct {
	issueFields
	Comments *commentConnection `json:"comments"`
}

const commentFields = `totalCount pageInfo { hasNextPage endCursor } nodes { id body url createdAt }`

// issuesQuery pages through issues; the state filter is inserted from the
// validated declaration.
const issuesQuery = `query($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    issues(first: 100, after: $after, states: [%s], orderBy: {field: CREATED_AT, direction: ASC}) {
      pageInfo { hasNextPage endCursor }
      nodes { number title body url state createdAt updatedAt comments(first: 100) { ` + commentFields + ` } }
    }
  }
}`

const commentsQuery = `query($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) { comments(first: 100, after: $after) { ` + commentFields + ` } }
  }
}`

// issueStates maps the configured state filter to GraphQL issue states.
var issueStates = map[string]string{"all": "OPEN, CLOSED", "open": "OPEN", "closed": "CLOSED"}

// listIssues returns every issue matching the state filter, with every
// comment, ordered by issue number. The request goes to the declaration's own
// host and repository, so gh environment defaults cannot redirect it, and any
// incomplete or malformed response is an error.
func listIssues(ctx context.Context, sc config.Source) ([]listedIssue, error) {
	repo, err := config.ParseRepository(sc.Repo)
	if err != nil {
		return nil, err
	}
	states, ok := issueStates[sc.State]
	if !ok {
		return nil, fmt.Errorf("unknown issue state %q", sc.State)
	}
	api := graphQL{ctx: ctx, host: configuredHost(sc.Repo, repo), owner: repo.Owner, name: repo.Name}
	var issues []listedIssue
	seen := map[int]bool{}
	after := ""
	for {
		var page struct {
			Repository *struct {
				Issues *issueConnection `json:"issues"`
			} `json:"repository"`
		}
		if err := api.query(fmt.Sprintf(issuesQuery, states), after, 0, &page); err != nil {
			return nil, err
		}
		if page.Repository == nil {
			return nil, fmt.Errorf("repository %s was not found or is not accessible", repo.Slug())
		}
		listing := page.Repository.Issues
		if listing == nil || !listing.PageInfo.present() || listing.Nodes == nil {
			return nil, errors.New("issue listing is missing its issues or pagination; refusing an incomplete mirror")
		}
		for _, raw := range *listing.Nodes {
			var node issueNode
			if err := decodeRecord(raw, &node, issueFieldNames); err != nil {
				return nil, fmt.Errorf("issue listing has an incomplete issue: %w", err)
			}
			if node.Number <= 0 || seen[node.Number] || node.URL == "" {
				return nil, fmt.Errorf("issue listing has an invalid or repeated issue %d", node.Number)
			}
			seen[node.Number] = true
			comments, err := api.allComments(node)
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(issueRecord{issueFields: node.issueFields, Comments: comments})
			if err != nil {
				return nil, err
			}
			issues = append(issues, listedIssue{Number: node.Number, Raw: raw})
		}
		info := listing.PageInfo
		if !*info.HasNextPage {
			break
		}
		if info.EndCursor == "" || info.EndCursor == after {
			return nil, errors.New("issue listing did not advance; refusing an incomplete mirror")
		}
		after = info.EndCursor
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].Number < issues[j].Number })
	return issues, nil
}

// configuredHost keeps the host spelling of an explicit declaration, which
// gh uses to select its login, and uses github.com for shorthand.
func configuredHost(declared string, repo config.RepositoryIdentity) string {
	if parts := strings.Split(declared, "/"); len(parts) == 3 {
		return parts[0]
	}
	return repo.Host
}

type graphQL struct {
	ctx               context.Context
	host, owner, name string
}

// allComments completes an issue's first comment page and checks the total,
// so a comment list is never silently truncated, and checks that every
// comment has an identity of its own, since entry IDs are built from it.
func (g graphQL) allComments(node issueNode) ([]commentRecord, error) {
	if !node.Comments.present() {
		return nil, fmt.Errorf("issue %d is missing its comments or their pagination", node.Number)
	}
	raws := append([]json.RawMessage{}, *node.Comments.Nodes...)
	info := node.Comments.PageInfo
	for *info.HasNextPage {
		after := info.EndCursor
		var page struct {
			Repository *struct {
				Issue *struct {
					Comments *commentConnection `json:"comments"`
				} `json:"issue"`
			} `json:"repository"`
		}
		if err := g.query(commentsQuery, after, node.Number, &page); err != nil {
			return nil, err
		}
		if page.Repository == nil || page.Repository.Issue == nil {
			return nil, fmt.Errorf("issue %d disappeared while its comments were listed", node.Number)
		}
		next := page.Repository.Issue.Comments
		if !next.present() {
			return nil, fmt.Errorf("issue %d is missing its comments or their pagination", node.Number)
		}
		if *next.PageInfo.HasNextPage && (next.PageInfo.EndCursor == "" || next.PageInfo.EndCursor == after) {
			return nil, fmt.Errorf("comment listing of issue %d did not advance", node.Number)
		}
		raws = append(raws, *next.Nodes...)
		info = next.PageInfo
	}
	if len(raws) != *node.Comments.TotalCount {
		return nil, fmt.Errorf("issue %d listed %d of its %d comments; refusing an incomplete mirror", node.Number, len(raws), *node.Comments.TotalCount)
	}
	comments := make([]commentRecord, len(raws))
	for i, raw := range raws {
		if err := decodeRecord(raw, &comments[i], commentFieldNames); err != nil {
			return nil, fmt.Errorf("issue %d has an incomplete comment: %w", node.Number, err)
		}
	}
	ids, urls := map[string]bool{}, map[string]bool{}
	for _, c := range comments {
		if c.ID == "" || c.URL == "" || ids[c.ID] || urls[c.URL] {
			return nil, fmt.Errorf("issue %d has a comment without an ID or URL, or a repeated comment", node.Number)
		}
		ids[c.ID], urls[c.URL] = true, true
	}
	return comments, nil
}

// query runs one GraphQL request and decodes its data into out. Variables are
// passed as raw strings, except the issue number, so owner or repository names
// that look like numbers stay strings.
func (g graphQL) query(query, after string, number int, out any) error {
	args := []string{"api", "graphql", "--hostname", g.host, "-f", "query=" + query,
		"-f", "owner=" + g.owner, "-f", "name=" + g.name}
	if after != "" {
		args = append(args, "-f", "after="+after)
	}
	if number > 0 {
		args = append(args, "-F", "number="+strconv.Itoa(number))
	}
	data, err := runGH(g.ctx, args...)
	if err != nil {
		return err
	}
	var response struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return fmt.Errorf("parse GitHub response: %w", err)
	}
	if len(response.Errors) > 0 {
		return fmt.Errorf("GitHub API: %s", response.Errors[0].Message)
	}
	if len(response.Data) == 0 || string(response.Data) == "null" {
		return errors.New("GitHub response has no data")
	}
	if err := json.Unmarshal(response.Data, out); err != nil {
		return fmt.Errorf("parse GitHub response: %w", err)
	}
	return nil
}

// listingHash identifies a listing's content independently of the order gh
// returns it in, so an unchanged listing refreshes without a new generation.
func listingHash(issues []listedIssue) string {
	h := sha256.New()
	for _, issue := range issues {
		fmt.Fprintf(h, "%d\n%s\n", issue.Number, issue.Raw)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// runGH runs gh without prompts and with a deadline, so a missing login or an
// unreachable API fails the refresh instead of waiting. Stopping it stops any
// process it started.
func runGH(ctx context.Context, args ...string) ([]byte, error) {
	out, err := procgroup.Run(ctx, procgroup.Command{
		Label: "gh " + strings.Join(args[:2], " "), Name: "gh", Args: args,
		Env: append(os.Environ(), "GH_PROMPT_DISABLED=1"), Timeout: commandTimeout,
	})
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("gh is not installed or not on PATH; install and authenticate gh to mirror issues")
	}
	return out, err
}
