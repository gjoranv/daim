// Package querylog appends query and fetch events to a local JSONL log with
// caller attribution. This starts the agent-vs-human query-behavior
// dataset from the phase-1 CLI, before any search engine exists. The log is
// local state and is never committed.
package querylog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Caller distinguishes who issued the request. It is set explicitly (via
// --caller or $DAIM_CALLER), never inferred, since it is the field the whole
// dataset pivots on.
type Caller string

const (
	Human Caller = "human"
	Agent Caller = "agent"
)

// Normalize validates a caller string. An empty value defaults to human
// (interactive use); an unknown value is rejected rather than silently mapped,
// because caller attribution is the field the whole dataset pivots on.
func Normalize(s string) (Caller, error) {
	switch Caller(s) {
	case "", Human:
		return Human, nil
	case Agent:
		return Agent, nil
	default:
		return "", fmt.Errorf("unknown caller %q (use agent or human)", s)
	}
}

// Purpose distinguishes why a request was issued. Where Caller records who
// asked, Purpose records why: a genuine recall, or a diagnostic query run to
// verify daim's own behavior (the paired queries a mislabel scan issues).
// Recall-frequency consumers count only recall records, so a verification sweep
// does not credit entries nobody was recalling. Diagnostic queries are still
// logged: they are agent query behavior, which the log exists to study, and
// suppressing them would bias the dataset toward one query class.
type Purpose string

const (
	Recall     Purpose = "recall"
	Diagnostic Purpose = "diagnostic"
)

// NormalizePurpose validates a purpose string. An empty value defaults to
// recall, since the flag marks the exception. An unknown value is rejected
// rather than mapped, as for Caller: a typo must not silently label a
// diagnostic query as a recall.
//
// Deliberately no environment default (no $DAIM_PURPOSE counterpart to
// $DAIM_CALLER): purpose is declared per query, not per session. A skill that
// runs verification queries also runs genuine recalls, so a session-wide
// setting would mislabel one of the two.
func NormalizePurpose(s string) (Purpose, error) {
	switch Purpose(s) {
	case "", Recall:
		return Recall, nil
	case Diagnostic:
		return Diagnostic, nil
	default:
		return "", fmt.Errorf("unknown purpose %q (use recall or diagnostic)", s)
	}
}

// Event is one logged action.
type Event struct {
	Time   time.Time `json:"time"`
	Caller Caller    `json:"caller"`
	// Purpose has no omitempty: recall is the default value, so omitting it
	// would make a genuine recall indistinguishable from a record written
	// before the field existed. Recall-frequency ranking must count the former
	// and ignore the latter, so the field is written on every record.
	Purpose   Purpose `json:"purpose"`
	Action    string  `json:"action"` // "query" or "fetch"
	Query     string  `json:"query,omitempty"`
	Type      string  `json:"type,omitempty"`
	AppliesTo string  `json:"applies_to,omitempty"`
	// ResultCount has no omitempty: a zero-hit query is the single most
	// interesting record for the phase-2 recall-miss trigger, so it must
	// be distinguishable from "not recorded". It is the returned (post-limit)
	// count; Total is the pre-limit match count.
	ResultCount int      `json:"result_count"`
	ResultIDs   []string `json:"result_ids,omitempty"`
	// Total is the number of matches before --limit truncation. Recorded when
	// it adds information (a non-empty match set); paired with ResultCount it
	// shows how much of the match set the caller actually saw.
	Total int `json:"total,omitempty"`
	// Fallback records that the strict AND pass matched nothing so the OR
	// fallback pass ran. This is the phase-2 recall-miss instrument: a query whose
	// literal terms did not all co-occur, for which recall was loosened. It is
	// recorded even when the fallback rescues nothing (result_count 0), so the
	// miss classification can tell "fallback rescued nothing" from "fallback not
	// attempted"; the latter (a clean AND match) omits the flag entirely.
	Fallback bool `json:"fallback,omitempty"`
	// ToppedUp records that the AND pass matched something but underfilled the
	// page, so OR near-misses were appended. A distinct recall-miss
	// class from Fallback: the literal terms co-occurred in at least one entry,
	// but too few for the requested page, so recall was widened. Kept separate so
	// the miss-classification does not conflate a topped-up query with a
	// clean AND match or a zero-AND fallback.
	ToppedUp bool   `json:"topped_up,omitempty"`
	FetchID  string `json:"fetch_id,omitempty"`
}

// Logger appends events to a JSONL file.
type Logger struct {
	path string
}

// New returns a logger writing to path. An empty path disables logging.
func New(path string) *Logger {
	return &Logger{path: path}
}

// Append writes one event as a JSON line, stamping the time. Logging failures
// are returned but are non-fatal to the caller's primary action.
func (l *Logger) Append(e Event) error {
	if l == nil || l.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	e.Time = time.Now()
	// The always-written purpose field must never be the empty string, so the
	// default is applied at the write boundary rather than trusted from callers.
	if e.Purpose == "" {
		e.Purpose = Recall
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	line = append(line, '\n')
	_, err = f.Write(line)
	return err
}

// countLine credits one log record's result ids, ignoring records that are not
// counted recalls and lines that do not parse.
func (l *Logger) countLine(line string, keep func(id string) bool, counts map[string]*RecallCount) {
	var e Event
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		return
	}
	if e.Action != "query" || e.Purpose != Recall {
		return
	}
	for _, id := range e.ResultIDs {
		if keep != nil && !keep(id) {
			continue
		}
		c := counts[id]
		if c == nil {
			c = &RecallCount{ID: id}
			counts[id] = c
		}
		c.Count++
		if e.Time.After(c.Last) {
			c.Last = e.Time
		}
	}
}

// RecallCount is one entry's recall frequency: how many genuine recalls
// returned it, and when it was last returned.
type RecallCount struct {
	ID    string    `json:"id"`
	Count int       `json:"count"`
	Last  time.Time `json:"last_recalled"`
}

// Recalls aggregates the log's result ids into per-entry recall counts, ranked
// by count then most recent, and ties broken by id for a stable order. A missing
// log file is not an error: it means nothing has been recalled yet.
//
// Only query events declaring purpose recall are counted. That filter also
// excludes records written before the purpose field existed, which decode with
// an empty purpose: those queries mix genuine recalls with the diagnostic ones
// this instrument exists to discount, so counting them would carry the very
// pollution the field was added to remove. Fetches are not counted either; the
// frequency signal the promotion flow ranks on is hit-list appearance.
//
// A malformed line is skipped rather than failing the whole aggregation: the log
// is append-only local state, and one truncated write (a killed process) must
// not make the ranking unavailable. For the same reason records are read with a
// bufio.Reader and no size ceiling: a record carries one id per returned hit, so
// `query --limit 0` over a large corpus writes an arbitrarily long line, and any
// fixed limit would eventually make one such query take out the whole ranking.
//
// Ids are reported as logged, without checking that the entry still exists. The
// log records what was recalled; reconciling it against the current entry set is
// the caller's job, and a stale id is itself information.
func (l *Logger) Recalls(keep func(id string) bool) ([]RecallCount, error) {
	if l == nil || l.path == "" {
		return nil, nil
	}
	f, err := os.Open(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	counts := map[string]*RecallCount{}
	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadString('\n')
		// ReadString returns what it read before the error, so a final record
		// without a trailing newline is still processed before the loop ends.
		if line != "" {
			l.countLine(line, keep, counts)
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return nil, readErr
		}
	}

	out := make([]RecallCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if !out[i].Last.Equal(out[j].Last) {
			return out[i].Last.After(out[j].Last)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
