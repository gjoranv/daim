package source

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

// planSource exposes GitHub plan issues mirrored to the local cache by
// `daim sync`. Each issue is chunked per structural unit: one chunk for the
// body and one per comment (token-frugal retrieval). It reads only the
// published cache generation pinned when the source is built, never the
// network, so queries stay zero-infra and offline.
type planSource struct {
	cfg             config.Source
	snapshot        *cache.Snapshot
	unavailable     error
	claimedPrefixes map[string]bool
}

func newPlanSource(sc config.Source, cacheDir string) *planSource {
	snapshot, err := cachedGeneration(cacheDir, sc)
	return &planSource{cfg: sc, snapshot: snapshot, unavailable: err}
}

func (s *planSource) Name() string { return s.cfg.Name }

// CheckAvailability reports a mirror without a usable published generation.
// A successfully synchronized empty mirror is available.
func (s *planSource) CheckAvailability() error { return s.unavailable }

// repoBase is the short repo name used in ids (owner/name -> name).
func (s *planSource) repoBase() string {
	return filepath.Base(s.cfg.Repo)
}

// mirroredIssue is the subset of `gh issue view --json` daim mirrors.
type mirroredIssue struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	State     string `json:"state"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	Comments  []struct {
		ID        string `json:"id"`
		Body      string `json:"body"`
		URL       string `json:"url"`
		CreatedAt string `json:"createdAt"`
	} `json:"comments"`
}

// Scan reads every issue of the pinned generation. A generation is written
// by sync, so an unreadable or malformed file means a damaged cache.
func (s *planSource) Scan() ([]entry.Entry, error) {
	if s.unavailable != nil {
		return nil, s.unavailable
	}
	// Read through the handle verified when the source was built, and verify
	// again, so neither a replaced path nor a removed file goes unnoticed.
	root := s.snapshot.Root
	if err := s.snapshot.Verify(); err != nil {
		return nil, damagedCache(s.cfg.Name, s.snapshot.Dir, err)
	}
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, s.damaged("cannot list the published generation", err)
	}
	var entries []entry.Entry
	for _, f := range files {
		number, err := strconv.Atoi(strings.TrimSuffix(f.Name(), ".json"))
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".json") || err != nil || number <= 0 {
			return nil, s.damaged(fmt.Sprintf("unexpected entry %q in the published generation", f.Name()), nil)
		}
		data, err := root.ReadFile(f.Name())
		if err != nil {
			return nil, s.damaged("cannot read "+f.Name(), err)
		}
		if err := requireIssueFields(data); err != nil {
			return nil, s.damaged(fmt.Sprintf("%s is incomplete: %v", f.Name(), err), nil)
		}
		var iss mirroredIssue
		if err := json.Unmarshal(data, &iss); err != nil {
			return nil, s.damaged("cannot parse "+f.Name(), err)
		}
		// The file name and the issue's own number and URL must agree, so a
		// damaged file cannot mint an ID for an issue it does not describe.
		if iss.Number != number || iss.URL == "" {
			return nil, s.damaged(fmt.Sprintf("%s does not describe issue %d", f.Name(), number), nil)
		}
		// Comment chunk IDs come from each comment's identity, which must be
		// present and unique within the issue.
		comments := map[string]bool{}
		for _, c := range iss.Comments {
			id := commentID(c.URL, c.ID)
			if id == "" || comments[id] {
				return nil, s.damaged(fmt.Sprintf("%s has a comment without an identity or a repeated comment", f.Name()), nil)
			}
			comments[id] = true
		}
		entries = append(entries, s.chunk(iss)...)
	}
	return entries, nil
}

// The fields sync writes for every issue and comment. A cached file without
// one of them is damaged; an empty string or an empty comment list is valid.
var (
	issueFieldNames   = []string{"number", "title", "body", "url", "state", "createdAt", "updatedAt", "comments"}
	commentFieldNames = []string{"id", "body", "url", "createdAt"}
)

// requireIssueFields checks that a cached issue and each of its comments
// carry every field sync writes, present and not null, so a damaged file
// cannot read as an issue with empty content or without its comments.
func requireIssueFields(data []byte) error {
	issue, err := presentFields(data, issueFieldNames)
	if err != nil {
		return err
	}
	var comments []json.RawMessage
	if err := json.Unmarshal(issue["comments"], &comments); err != nil {
		return err
	}
	for _, comment := range comments {
		if _, err := presentFields(comment, commentFieldNames); err != nil {
			return fmt.Errorf("comment: %w", err)
		}
	}
	return nil
}

func presentFields(data []byte, fields []string) (map[string]json.RawMessage, error) {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return nil, err
	}
	for _, field := range fields {
		if value, ok := present[field]; !ok || string(value) == "null" {
			return nil, fmt.Errorf("missing %s", field)
		}
	}
	return present, nil
}

func (s *planSource) damaged(problem string, err error) error {
	return &AvailabilityError{Source: s.cfg.Name, Location: s.snapshot.Dir, Status: "error",
		Problem: problem, Err: err, Hint: "run daim sync --force to replace the cache"}
}

// chunk splits a mirrored issue into body and per-comment entries. Ids are
// owner-qualified (e.g. acme/notes#54/comment-123) so they are unique and
// self-describing across repos that share a basename; display shortens them.
func (s *planSource) chunk(iss mirroredIssue) []entry.Entry {
	ref := fmt.Sprintf("%s#%d", s.cfg.Repo, iss.Number)
	issueTime := iss.UpdatedAt
	if issueTime == "" {
		issueTime = iss.CreatedAt
	}

	var entries []entry.Entry
	entries = append(entries, s.makeEntry(
		ref+"/body",
		ref,
		iss.Title,
		iss.Body,
		iss.URL,
		issueTime,
	))
	for _, c := range iss.Comments {
		cid := commentID(c.URL, c.ID)
		title := fmt.Sprintf("%s: %s", iss.Title, headingTitle(c.Body))
		entries = append(entries, s.makeEntry(
			ref+"/comment-"+cid,
			ref,
			title,
			c.Body,
			c.URL,
			c.CreatedAt,
		))
	}
	return entries
}

// makeEntry builds one chunk. parent is the issue ref every chunk of an issue
// shares, carried on the entry so a consumer can recognize siblings without
// parsing ids.
func (s *planSource) makeEntry(id, parent, title, body, url, createdAt string) entry.Entry {
	e := entry.Entry{
		ID:          id,
		Parent:      parent,
		Title:       strings.TrimSpace(title),
		Description: entry.FirstProse(body),
		Type:        "plan",
		Sources:     []entry.Source{{Resource: url}},
		Audience:    s.cfg.Audience,
		Role:        s.cfg.Role,
		Reviewed:    s.cfg.EffectiveReviewed(),
		SourceName:  s.cfg.Name,
		Project:     s.repoBase(),
		Location:    url,
		Body:        strings.TrimRight(body, "\n"),
	}
	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		e.Timestamp = t
	}
	return e
}

func (s *planSource) Owns(id string) bool {
	_, ok := configuredIssueID(s.cfg, s.claimedPrefixes, id)
	return ok
}

func (s *planSource) Get(id string) (entry.Entry, bool, error) {
	id, ok := configuredIssueID(s.cfg, s.claimedPrefixes, id)
	if !ok {
		return entry.Entry{}, false, nil
	}
	entries, err := s.Scan()
	if err != nil {
		return entry.Entry{}, false, err
	}
	for _, e := range entries {
		if e.ID == id {
			return e, true, nil
		}
	}
	return entry.Entry{}, false, nil
}

// commentID extracts the stable numeric comment id from a comment URL
// (.../issues/54#issuecomment-4938509072); falls back to the node id.
func commentID(url, nodeID string) string {
	const marker = "#issuecomment-"
	if i := strings.Index(url, marker); i >= 0 {
		return url[i+len(marker):]
	}
	return nodeID
}

// headingTitle returns the first markdown heading text in a chunk body, used
// to label a comment chunk (e.g. "### Steps" -> "Steps").
func headingTitle(body string) string {
	for _, ln := range strings.Split(body, "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "#") {
			return strings.TrimSpace(strings.TrimLeft(t, "#"))
		}
	}
	return "comment"
}
