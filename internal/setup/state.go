// Package setup previews and applies personal skill activation. Recall source
// configuration is independent of its ownership and recovery records.
package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

const revision = 1
const journalSchema = 2

type Link struct {
	Agent       string           `json:"agent"`
	Skill       string           `json:"skill"`
	Destination string           `json:"destination"`
	Target      string           `json:"target"`
	Source      activationSource `json:"source"`
}

type Record struct {
	SchemaVersion    int    `json:"schema_version"`
	SetupRevision    int    `json:"setup_revision"`
	LastSetupVersion string `json:"last_setup_version"`
	LastSetupCommit  string `json:"last_setup_commit"`
	Links            []Link `json:"links"`
}

type identity struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
	Mode   uint32 `json:"mode"`
	Target string `json:"target,omitempty"`
}

type backup struct {
	Source      string   `json:"source"`
	Destination string   `json:"destination"`
	Original    identity `json:"original"`
	Done        bool     `json:"done"`
}

type created struct {
	Link     Link     `json:"link"`
	Identity identity `json:"identity"`
}

type selection struct {
	Agents   []string         `json:"agents"`
	Remove   bool             `json:"remove"`
	Source   activationSource `json:"source"`
	Inferred bool             `json:"inferred,omitempty"`
}

type journal struct {
	SchemaVersion       int       `json:"schema_version"`
	SetupRevision       int       `json:"setup_revision"`
	ID                  string    `json:"id"`
	Selection           selection `json:"selection"`
	Skills              []string  `json:"planned_skills"`
	Before              *Record   `json:"before"`
	After               *Record   `json:"after,omitempty"`
	Ready               bool      `json:"ready"`
	Backups             []backup  `json:"backups"`
	Created             []created `json:"created"`
	Creates             []Link    `json:"creates,omitempty"`
	CancelledActivation *journal  `json:"cancelled_activation,omitempty"`
	CancelledMoves      []string  `json:"cancelled_moves,omitempty"`
}

// UnmarshalJSON normalizes schema-1 selector metadata before decoding state.
func (j *journal) UnmarshalJSON(data []byte) error {
	var raw struct {
		SchemaVersion int             `json:"schema_version"`
		SetupRevision int             `json:"setup_revision"`
		Selection     json.RawMessage `json:"selection"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if err := checkRevision(raw.SchemaVersion, raw.SetupRevision, "recovery journal", journalSchema); err != nil {
		return err
	}
	if len(raw.Selection) != 0 {
		var selected map[string]json.RawMessage
		if err := json.Unmarshal(raw.Selection, &selected); err != nil {
			return err
		}
		if legacy, ok := selected["skills"]; ok {
			if raw.SchemaVersion != 1 {
				return fmt.Errorf("legacy selection.skills is supported only in journal schema 1")
			}
			var names []string
			if err := json.Unmarshal(legacy, &names); err != nil {
				return err
			}
			for _, name := range names {
				if name != "all" && !skillName.MatchString(name) {
					return fmt.Errorf("invalid legacy skill selection")
				}
			}
			delete(selected, "skills")
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				return err
			}
			selection, err := json.Marshal(selected)
			if err != nil {
				return err
			}
			fields["selection"] = selection
			data, err = json.Marshal(fields)
			if err != nil {
				return err
			}
		}
	}
	type plain journal
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*plain)(j))
}

type paths struct {
	home, state, record, pending, lock, backups string
}

func userPaths(home string) paths {
	state := filepath.Join(home, ".local", "state", "daim")
	return paths{home: home, state: state,
		record: filepath.Join(state, "setup.json"), pending: filepath.Join(state, "setup.pending.json"),
		lock: filepath.Join(state, "setup.lock"), backups: filepath.Join(state, "setup-backups")}
}

func agentRoot(home, agent string) string {
	if agent == "codex" {
		return filepath.Join(home, ".agents", "skills")
	}
	return filepath.Join(home, ".claude", "skills")
}

var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var operationID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (p paths) validLink(link Link) error {
	if link.Agent != "codex" && link.Agent != "claude" || !skillName.MatchString(link.Skill) {
		return fmt.Errorf("invalid recorded agent or skill: %q/%q", link.Agent, link.Skill)
	}
	want := filepath.Join(agentRoot(p.home, link.Agent), link.Skill)
	if link.Destination != want || !link.Source.valid() || link.Target != link.Source.target(link.Skill) {
		return fmt.Errorf("invalid recorded link paths for %s", want)
	}
	return nil
}

func checkRevision(schema, procedure int, filename string, supportedSchema int) error {
	if schema <= 0 || procedure <= 0 {
		return fmt.Errorf("%s has missing or invalid revisions; preserve the file and recover it manually", filename)
	}
	if schema > supportedSchema || procedure > revision {
		return fmt.Errorf("%s has schema %d and setup revision %d; this binary supports %d/%d; run a compatible newer binary to recover", filename, schema, procedure, supportedSchema, revision)
	}
	return nil
}

func (p paths) validRecord(record *Record) error {
	if record == nil {
		return nil
	}
	if err := checkRevision(record.SchemaVersion, record.SetupRevision, p.record, revision); err != nil {
		return err
	}
	if record.LastSetupVersion == "" || record.LastSetupCommit == "" {
		return fmt.Errorf("%s is missing successful-setup provenance", p.record)
	}
	seen := map[string]bool{}
	for _, link := range record.Links {
		if err := p.validLink(link); err != nil {
			return err
		}
		if seen[link.Destination] {
			return fmt.Errorf("duplicate recorded destination %s", link.Destination)
		}
		seen[link.Destination] = true
	}
	return nil
}

func (p paths) readRecord() (*Record, error) {
	var record *Record
	if err := readJSON(p.record, &record, revision); err != nil {
		return nil, err
	}
	return record, p.validRecord(record)
}

func (p paths) readJournal() (*journal, error) {
	var pending *journal
	if err := readJSON(p.pending, &pending, journalSchema); err != nil || pending == nil {
		return pending, err
	}
	return pending, p.validJournal(pending, true)
}

func (p paths) validJournal(pending *journal, allowCancellation bool) error {
	if err := checkRevision(pending.SchemaVersion, pending.SetupRevision, p.pending, journalSchema); err != nil {
		return err
	}
	if !operationID.MatchString(pending.ID) {
		return fmt.Errorf("invalid operation identity in %s", p.pending)
	}
	if err := p.validRecord(pending.Before); err != nil {
		return err
	}
	if err := p.validRecord(pending.After); err != nil {
		return err
	}
	if pending.After == nil {
		return fmt.Errorf("missing intended result in %s; preserve the journal and recover manually", p.pending)
	}
	for _, agent := range pending.Selection.Agents {
		if agent != "codex" && agent != "claude" {
			return fmt.Errorf("invalid agent in recovery journal")
		}
	}
	if len(pending.Selection.Agents) == 0 && !pending.Selection.Remove && (pending.Before == nil || len(pending.Before.Links) == 0) {
		return fmt.Errorf("missing agent selection in recovery journal")
	}
	for _, skill := range pending.Skills {
		if !skillName.MatchString(skill) {
			return fmt.Errorf("invalid skill in recovery journal")
		}
	}
	if !pending.Selection.Remove && !pending.Selection.Source.valid() {
		return fmt.Errorf("invalid activation source in recovery journal")
	}
	for _, move := range pending.Backups {
		validSource := false
		for _, agent := range pending.Selection.Agents {
			for _, skill := range pending.Skills {
				if move.Source == filepath.Join(agentRoot(p.home, agent), skill) ||
					agent == "codex" && move.Source == filepath.Join(p.home, ".codex", "skills", skill) {
					validSource = true
				}
			}
		}
		root := filepath.Join(p.backups, pending.ID)
		if !validSource || !within(move.Destination, root) || filepath.Dir(move.Destination) != root || filepath.Clean(move.Destination) != move.Destination || move.Original.Inode == 0 {
			return fmt.Errorf("invalid backup intent in %s", p.pending)
		}
	}
	for _, item := range pending.Created {
		if err := p.validLink(item.Link); err != nil {
			return err
		}
		selected := false
		for _, agent := range pending.Selection.Agents {
			selected = selected || item.Link.Agent == agent
		}
		if !selected || !slices.Contains(pending.Skills, item.Link.Skill) || pending.Selection.Remove || item.Identity.Inode == 0 || item.Identity.Target != item.Link.Target ||
			item.Link.Source != pending.Selection.Source || item.Link.Target != pending.Selection.Source.target(item.Link.Skill) {
			return fmt.Errorf("invalid post-create identity in %s", p.pending)
		}
	}
	if (len(pending.Creates) != 0 || pending.CancelledActivation != nil) && pending.SchemaVersion < 2 {
		return fmt.Errorf("creation and cancellation evidence requires journal schema 2")
	}
	seen := map[string]bool{}
	for _, link := range pending.Creates {
		if err := p.validLink(link); err != nil {
			return err
		}
		if pending.Selection.Remove || link.Source != pending.Selection.Source || !slices.Contains(pending.Selection.Agents, link.Agent) || !slices.Contains(pending.Skills, link.Skill) || seen[link.Destination] {
			return fmt.Errorf("invalid creation intent in %s", p.pending)
		}
		seen[link.Destination] = true
	}
	if original := pending.CancelledActivation; original != nil {
		if !allowCancellation || !pending.Selection.Remove || original.Selection.Remove || original.CancelledActivation != nil || !reflect.DeepEqual(pending.Before, original.Before) {
			return fmt.Errorf("invalid cancellation transition in %s", p.pending)
		}
		if err := p.validJournal(original, false); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, destination := range pending.CancelledMoves {
			found := false
			for _, move := range original.Backups {
				found = found || move.Destination == destination && !move.Done
			}
			if !found || seen[destination] {
				return fmt.Errorf("invalid cancelled backup move in %s", p.pending)
			}
			seen[destination] = true
		}
	} else if len(pending.CancelledMoves) != 0 {
		return fmt.Errorf("cancelled moves require activation evidence in %s", p.pending)
	}
	return nil
}

func within(name, root string) bool {
	return name == root || strings.HasPrefix(name, root+string(filepath.Separator))
}

func readJSON(filename string, value any, supportedSchema int) error {
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file; preserve it and recover manually", filename)
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	// Read compatibility fields before strict decoding, so a newer schema with
	// additional fields still produces the compatible-binary recovery guidance.
	var header struct {
		SchemaVersion int `json:"schema_version"`
		SetupRevision int `json:"setup_revision"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return fmt.Errorf("read %s: %w", filename, err)
	}
	if err := checkRevision(header.SchemaVersion, header.SetupRevision, filename, supportedSchema); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("read %s: %w", filename, err)
	}
	if reflect.ValueOf(value).Elem().IsNil() {
		return fmt.Errorf("%s contains null instead of a record", filename)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("%s must contain exactly one JSON record", filename)
	}
	return nil
}

func snapshot(filename string) (*identity, error) {
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dev, ino, err := fileID(info)
	if err != nil {
		return nil, err
	}
	result := &identity{Device: dev, Inode: ino, Mode: uint32(info.Mode())}
	if info.Mode()&os.ModeSymlink != 0 {
		result.Target, err = os.Readlink(filename)
	}
	return result, err
}

func checkSnapshot(filename string, want *identity) error {
	got, err := snapshot(filename)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("%s changed since preview; preserve it and run setup again", filename)
	}
	return nil
}

func syncDir(name string) error {
	dir, err := os.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func mkdirDurable(name string, mode os.FileMode) error {
	info, err := os.Stat(name)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", name)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := mkdirDurable(filepath.Dir(name), mode); err != nil {
		return err
	}
	if err := os.Mkdir(name, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return syncDir(filepath.Dir(name))
}

func writeJSON(filename string, value any, exclusive bool) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(filename), ".setup-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(append(data, '\n')); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if exclusive {
		err = renameExclusive(file.Name(), filename)
	} else {
		err = os.Rename(file.Name(), filename)
	}
	if err != nil {
		return err
	}
	return syncDir(filepath.Dir(filename))
}
