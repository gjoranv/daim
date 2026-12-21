// Package catalog generates the derived catalog sections of a managed bundle's
// index.md files: `## Entries`, which lists a directory's own entries, and
// `## Subdirectories`, which lists the child directories that hold entries.
package catalog

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
	"github.com/gjoranv/daim/internal/source"
)

// entriesHeading opens the machine-owned catalog section. The section runs from
// this heading to the next heading of the same or higher level, and generation
// owns everything between it: the heading is the region boundary, so the file
// needs no marker syntax to say where the generated content begins and ends.
//
// Ownership is what makes the section self-healing rather than something an
// operator maintains by hand: a directory holding entries but no section gets one,
// and a directory with no index.md at all gets the file. The accepted cost is that
// hand-written content inside the section is rewritten; framing prose belongs under
// a heading of its own.
const entriesHeading = "## Entries"

// subdirsHeading opens the machine-owned directory listing, the progressive
// disclosure step OKF's index files describe for subdirectories. It follows the
// same ownership rule as entriesHeading. It is a heading of its own rather than
// `## Contents` because bundles already keep hand-written prose under that name,
// which generation would otherwise rewrite.
const subdirsHeading = "## Subdirectories"

// The retired marker comments. They once delimited the generated region, which the
// heading now does. They are still recognized while regenerating, so one catalog run
// over a pre-heading-convention file removes them; they are never written back.
const (
	retiredStartMarker = "<!-- daim:catalog:start -->"
	retiredEndMarker   = "<!-- daim:catalog:end -->"
)

// Result summarizes one catalog generation run.
type Result struct {
	// Catalogs counts the index.md files carrying a managed section afterwards.
	Catalogs int
	// Entries counts the rows written across them. Since every entry-bearing
	// directory ends up with a section, this is the source's whole entry count,
	// never a catalogued subset of it.
	Entries int
	// Created lists the index.md files the run created. A new file is otherwise
	// easy to miss, and creating one is the most consequential thing a run does.
	Created []string
}

type row struct {
	file        string
	title       string
	typeName    string
	description string
}

type subdir struct {
	name        string
	description string
}

// scanRows resolves the bundle root and the per-directory entry rows a fresh
// catalog would carry. Generate and Check share it so a lint freshness check
// and a real regeneration always agree on the target content.
func scanRows(source config.Source) (string, map[string][]row, error) {
	root := source.Path
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	provider, err := buildSource(source)
	if err != nil {
		return "", nil, err
	}
	entries, err := provider.Scan()
	if err != nil {
		return "", nil, err
	}
	rowsByDir := make(map[string][]row)
	for _, item := range entries {
		dir := filepath.Dir(item.Location)
		rowsByDir[dir] = append(rowsByDir[dir], row{
			file: filepath.Base(item.Location), title: item.Title,
			typeName: item.Type, description: item.Description,
		})
	}
	for dir := range rowsByDir {
		sort.Slice(rowsByDir[dir], func(i, j int) bool { return rowsByDir[dir][i].file < rowsByDir[dir][j].file })
	}
	return root, rowsByDir, nil
}

// CatalogFinding reports one index.md that `daim catalog` would still change: its
// catalog section differs from a fresh regeneration, or the file does not exist yet.
type CatalogFinding struct {
	IndexPath string
	Reason    string
}

// indexState is what the walk observed about one directory's index.md.
type indexState struct {
	// path is the index.md, existing or (when exists is false) where it would go.
	path   string
	exists bool
	// text is the file's content when it exists. The parent's listing reads the
	// directory's description from it.
	text string
	// hasSection reports that the file already carries a catalog section of
	// either kind, so it stays managed even after its last entry or subdirectory
	// moves away.
	hasSection bool
}

// layout is what one generation run writes, shared by Generate and Check.
type layout struct {
	// dirs are the directories whose index.md carries a catalog, in path order.
	dirs   []string
	states map[string]indexState
	// children lists, per directory, the child directories whose subtree holds
	// entries, in path order.
	children map[string][]string
}

// plan resolves which directories must carry a catalog section, paired with what
// the walk found there. Three sets make up the list: every entry-bearing
// directory, which is what generation is for; every ancestor of one up to the
// bundle root, so the root's listing reaches every entry through one index per
// level; and every directory whose index.md already carries a section, which is
// how a table empties out when what it listed moves elsewhere instead of going on
// listing what is gone.
func plan(root string, rowsByDir map[string][]row) (layout, error) {
	states := map[string]indexState{}
	err := walkIndexes(root, func(path, text string) error {
		states[filepath.Dir(path)] = indexState{path: path, exists: true, text: text, hasSection: hasCatalog(text)}
		return nil
	})
	if err != nil {
		return layout{}, err
	}
	seen := map[string]bool{}
	var dirs []string
	add := func(dir string) {
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	children := map[string][]string{}
	for dir := range rowsByDir {
		add(dir)
		// Walk up to the root, linking each level to its parent. An entry outside
		// the root has no place in the root's tree, so it gets no ancestors.
		if !within(root, dir) {
			continue
		}
		for d := dir; d != root; {
			parent := filepath.Dir(d)
			if !seen[parent] {
				add(parent)
			}
			children[parent] = appendUnique(children[parent], d)
			d = parent
		}
	}
	for dir, st := range states {
		if st.hasSection {
			add(dir)
		}
	}
	sort.Strings(dirs)
	for dir := range children {
		sort.Strings(children[dir])
	}
	for _, dir := range dirs {
		if _, ok := states[dir]; !ok {
			states[dir] = indexState{path: filepath.Join(dir, "index.md")}
		}
	}
	return layout{dirs: dirs, states: states, children: children}, nil
}

// within reports whether dir is root or lies below it.
func within(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func appendUnique(list []string, value string) []string {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
}

// subdirRows renders dir's child listing: each child's name and its description,
// the first paragraph under the H1 of the child's own index.md. OKF allows no
// frontmatter in a non-root index.md, so that paragraph is the one place a
// directory describes itself, and the parent repeats it rather than keeping a
// second copy by hand. A child without one is listed with no description.
func (l layout) subdirRows(dir string) []subdir {
	var out []subdir
	for _, child := range l.children[dir] {
		st := l.states[child]
		out = append(out, subdir{name: filepath.Base(child), description: describe(st.text)})
	}
	return out
}

// Check reports whether `daim catalog` would change anything for the source,
// without writing. It is the gate lint runs: it regenerates each catalog section
// in memory and compares, so a stale table, a directory that has no section yet,
// and a directory that has no index.md at all all surface the same way. It shares
// Generate's own plan, so a clean lint means catalog is a no-op.
func Check(source config.Source) ([]CatalogFinding, error) {
	root, rowsByDir, err := scanRows(source)
	if err != nil {
		return nil, err
	}
	l, err := plan(root, rowsByDir)
	if err != nil {
		return nil, err
	}
	var findings []CatalogFinding
	for _, dir := range l.dirs {
		st := l.states[dir]
		if !st.exists {
			findings = append(findings, CatalogFinding{
				IndexPath: st.path,
				Reason:    "index.md does not exist; run daim catalog to create it",
			})
			continue
		}
		if desiredIndex(dir, st.text, true, rowsByDir[dir], l.subdirRows(dir)) != st.text {
			findings = append(findings, CatalogFinding{
				IndexPath: st.path,
				Reason:    "catalog section is stale; run daim catalog",
			})
		}
	}
	return findings, nil
}

// Generate brings every catalog section below the configured bundle path up to
// date, creating sections and index.md files where they are missing. Content
// outside the sections is never touched.
func Generate(source config.Source) (Result, error) {
	var result Result
	root, rowsByDir, err := scanRows(source)
	if err != nil {
		return result, err
	}
	l, err := plan(root, rowsByDir)
	if err != nil {
		return result, err
	}
	for _, dir := range l.dirs {
		st := l.states[dir]
		current, mode := st.text, os.FileMode(0o644)
		if st.exists {
			info, err := os.Stat(st.path)
			if err != nil {
				return result, err
			}
			mode = info.Mode()
		}
		result.Catalogs++
		result.Entries += len(rowsByDir[dir])
		want := desiredIndex(dir, current, st.exists, rowsByDir[dir], l.subdirRows(dir))
		if st.exists && want == current {
			continue
		}
		if !st.exists {
			result.Created = append(result.Created, st.path)
		}
		if err := writeAtomic(st.path, []byte(want), mode); err != nil {
			return result, err
		}
	}
	return result, nil
}

// desiredIndex returns the content dir's index.md must have. A file that does not
// exist yet is composed from scratch, with an H1 taken from the directory name so
// the created file reads as a page rather than a bare table.
//
// The entry section is written where there are entries to list or the section
// already exists, so an entry table that empties out stays in place, listing
// nothing, rather than going on listing what is gone. The subdirectory section is
// written only where there are subdirectories to list, and removed where it
// lists nothing: an empty listing is noise in a leaf directory, and a directory's
// own entry table already says where its last entry went.
func desiredIndex(dir, current string, exists bool, rows []row, subdirs []subdir) string {
	if !exists {
		var parts []string
		if len(subdirs) > 0 {
			parts = append(parts, strings.Join(subdirLines(subdirs), "\n"))
		}
		if len(rows) > 0 {
			parts = append(parts, strings.Join(entryLines(rows), "\n"))
		}
		return "# " + filepath.Base(dir) + "\n\n" + strings.Join(parts, "\n\n") + "\n"
	}
	d := newDoc(current)
	text := current
	if len(rows) > 0 || d.hasEntriesSection() {
		text = upsertSection(text, entriesHeading, entryLines(rows), true, "")
	}
	if len(subdirs) > 0 {
		text = upsertSection(text, subdirsHeading, subdirLines(subdirs), false, entriesHeading)
	} else {
		text = removeSection(text, subdirsHeading)
	}
	return text
}

// removeSection returns text without the section under heading, keeping one
// blank line between what came before and after it. Text without the section is
// returned unchanged.
func removeSection(text, heading string) string {
	d := newDoc(text)
	start, end := d.findSection(heading)
	if start < 0 {
		return text
	}
	head := d.lines[:start]
	for len(head) > 0 && strings.TrimSpace(head[len(head)-1]) == "" {
		head = head[:len(head)-1]
	}
	tail := d.lines[end:]
	for len(tail) > 0 && strings.TrimSpace(tail[0]) == "" {
		tail = tail[1:]
	}
	out := append([]string{}, head...)
	if len(head) > 0 && len(tail) > 0 {
		out = append(out, "")
	}
	out = append(out, tail...)
	return strings.Join(out, "\n") + "\n"
}

// upsertSection returns text with a freshly generated section under heading. An
// existing section is replaced where it stands. With migrateMarkers, a file with
// no section but with the retired markers has the marked region replaced instead,
// which is what lets a single catalog run migrate a pre-heading-convention file
// rather than leaving it with two tables. Any other file gains the section just
// before the section under before, when it has one, so a listing of
// subdirectories reads ahead of the entries; and otherwise at the end, since
// appending is the only placement that cannot land in the middle of someone's
// prose.
func upsertSection(text, heading string, generated []string, migrateMarkers bool, before string) string {
	d := newDoc(text)
	lines := d.lines

	start, end := d.findSection(heading)
	if start < 0 && migrateMarkers {
		start, end = d.findMarkerRegion()
	}
	if start < 0 {
		if before != "" {
			if at, _ := d.findSection(before); at >= 0 {
				out := append([]string{}, lines[:at]...)
				if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
					out = append(out, "")
				}
				out = append(out, generated...)
				out = append(out, "")
				out = append(out, lines[at:]...)
				return strings.Join(out, "\n") + "\n"
			}
		}
		out := lines
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		return strings.Join(append(out, generated...), "\n") + "\n"
	}
	out := append([]string{}, lines[:start]...)
	out = append(out, generated...)
	// Exactly one blank line separates the table from whatever follows, whatever
	// spacing was there before. Normalizing it is what makes a second run a no-op:
	// the marked region a migrated file replaces does not include the blank line
	// after it, so preserving the original spacing would grow a blank line per run.
	tail := lines[end:]
	for len(tail) > 0 && strings.TrimSpace(tail[0]) == "" {
		tail = tail[1:]
	}
	if len(tail) > 0 {
		out = append(out, "")
		out = append(out, tail...)
	}
	return strings.Join(out, "\n") + "\n"
}

// entryLines renders the whole owned entry section: its heading, a blank line,
// and the entry table. The heading is part of the generated content because the
// section is created as a unit when a directory has none.
func entryLines(rows []row) []string {
	out := []string{entriesHeading, "", "| Entry | Type | Summary |", "|---|---|---|"}
	for _, r := range rows {
		out = append(out, fmt.Sprintf("| [%s](%s) | %s | %s |", escapeText(r.title), r.file, escapeText(r.typeName), escapeText(r.description)))
	}
	return out
}

// subdirLines renders the owned subdirectory section the same way. Each link
// targets the directory, as OKF's index example does, and a table keeps it
// consistent with the entry table beside it.
func subdirLines(subdirs []subdir) []string {
	out := []string{subdirsHeading, "", "| Directory | About |", "|---|---|"}
	for _, s := range subdirs {
		out = append(out, fmt.Sprintf("| [%s](%s/) | %s |", escapeText(s.name), s.name, escapeCell(s.description)))
	}
	return out
}

// describe returns the description a directory's index.md gives itself: the
// first paragraph after its H1, joined onto one line. Nothing counts when the
// H1 is followed by a heading, a table, a fence, or a comment first, so a
// generated section or a retired marker is never read as a description.
func describe(text string) string {
	if text == "" {
		return ""
	}
	d := newDoc(text)
	i := 0
	for ; i < len(d.lines); i++ {
		if d.prose[i] && isH1(d, i) {
			break
		}
	}
	if i == len(d.lines) {
		return ""
	}
	if atxHeadingLevel(d.lines[i]) == 0 {
		i++ // a setext H1 spans its underline too
	}
	i++
	for i < len(d.lines) && strings.TrimSpace(d.lines[i]) == "" {
		i++
	}
	var para []string
	for ; i < len(d.lines); i++ {
		line := strings.TrimSpace(d.lines[i])
		if line == "" || !d.prose[i] || anyHeading(d, i) || strings.HasPrefix(line, "|") || strings.HasPrefix(line, "<!--") {
			break
		}
		para = append(para, line)
	}
	return strings.Join(para, " ")
}

// isH1 reports whether line i opens a level-1 heading in either syntax.
func isH1(d doc, i int) bool {
	if atxHeadingLevel(d.lines[i]) == 1 {
		return true
	}
	next := i + 1
	return next < len(d.lines) && d.prose[next] && strings.TrimSpace(d.lines[i]) != "" &&
		strings.HasPrefix(strings.TrimSpace(d.lines[next]), "=") && isSetextUnderline(d.lines[next])
}

// anyHeadingRe matches an ATX heading of any level.
var anyHeadingRe = regexp.MustCompile(`^ {0,3}#{1,6}([ \t]|$)`)

// anyHeading reports whether line i begins a heading of any level, so a
// description stops before a deeper heading as well as at a section boundary.
func anyHeading(d doc, i int) bool {
	return anyHeadingRe.MatchString(d.lines[i]) || d.isSectionBoundary(i)
}

// doc is one index.md split into lines, with the lines belonging to fenced code
// blocks marked. Section and marker detection share this single view, so the two
// can never disagree about which lines are real declarations and which are an
// example inside a fence.
type doc struct {
	lines []string
	// prose[i] is false for a fence delimiter and for everything between a pair,
	// the lines that only illustrate the convention rather than using it.
	prose []bool
}

func newDoc(text string) doc {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	prose := make([]bool, len(lines))
	// Fenced regions are skipped through the shared markdown helper, so what counts
	// as a code block here is what counts everywhere else in the tool. A fence
	// closes only on a run at least as long as its opener, which is what keeps a
	// four-backtick example holding a three-backtick one from leaking a `## Entries`
	// that regeneration would then treat as a real section.
	var open entry.Fence
	inFence := false
	for i, line := range lines {
		if inFence {
			if open.ClosedBy(line) {
				inFence = false
			}
			continue
		}
		if f, ok := entry.OpeningFence(line); ok {
			open, inFence = f, true
			continue
		}
		prose[i] = true
	}
	return doc{lines: lines, prose: prose}
}

// findSection locates an owned section: start is its heading, end
// the first following heading of the same or higher level (or len(lines) when the
// section runs to the end of the file). start is -1 when the file has no section.
//
// Fenced blocks are skipped, so the format-spec material the bundle templates ship
// is not read as declaring a section just because it documents one, and a heading
// inside an example does not cut a real section short.
func (d doc) findSection(heading string) (start, end int) {
	start = -1
	for i := range d.lines {
		if !d.prose[i] {
			continue
		}
		if start < 0 {
			if strings.TrimSpace(d.lines[i]) == heading {
				start = i
			}
			continue
		}
		if d.isSectionBoundary(i) {
			return start, i
		}
	}
	return start, len(d.lines)
}

// isSectionBoundary reports whether line i begins a heading of level 1 or 2, the
// levels that end the owned section. A deeper heading does not: it is content
// within the section, and so within the region generation rewrites.
//
// Both of markdown's heading syntaxes count. A setext heading keeps its level in
// the underline on the following line, so missing that form would put the heading
// and everything under it inside the owned region and delete it on the next run.
// Detection therefore errs toward recognizing a boundary: over-recognizing only
// narrows what generation owns, while under-recognizing destroys content.
func (d doc) isSectionBoundary(i int) bool {
	if atxHeadingLevel(d.lines[i]) > 0 {
		return true
	}
	next := i + 1
	return next < len(d.lines) && d.prose[next] &&
		strings.TrimSpace(d.lines[i]) != "" && isSetextUnderline(d.lines[next])
}

// atxHeadingLevel returns 1 or 2 for an ATX heading of those levels, and 0 for
// anything else, including a deeper heading.
func atxHeadingLevel(line string) int {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	if indent > 3 {
		return 0
	}
	rest := line[indent:]
	level := 0
	for level < len(rest) && rest[level] == '#' {
		level++
	}
	if level == 0 || level > 2 {
		return 0
	}
	if after := rest[level:]; after != "" && !strings.HasPrefix(after, " ") {
		return 0
	}
	return level
}

// setextUnderlineRe matches the underline of a setext heading: a run of = (level 1)
// or - (level 2), optionally indented. A table's delimiter row carries pipes and so
// never matches.
var setextUnderlineRe = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)

func isSetextUnderline(line string) bool {
	return setextUnderlineRe.MatchString(line)
}

// findMarkerRegion locates a retired marked block, as the migration fallback for a
// file that has markers but no heading. Fenced blocks are skipped for the same
// reason as in findSection: a document that shows what the retired markers looked
// like must not have its example rewritten. A start without an end is ignored
// rather than guessed at, so the file simply gains a section and the stray line
// stays visible in the diff.
func (d doc) findMarkerRegion() (start, end int) {
	start = -1
	for i, line := range d.lines {
		if !d.prose[i] {
			continue
		}
		switch {
		case start < 0 && strings.Contains(line, retiredStartMarker):
			start = i
		case start >= 0 && strings.Contains(line, retiredEndMarker):
			return start, i + 1
		}
	}
	return -1, len(d.lines)
}

// hasEntriesSection reports whether the file carries an entry catalog, in either
// the heading form or the retired marked form.
func (d doc) hasEntriesSection() bool {
	if start, _ := d.findSection(entriesHeading); start >= 0 {
		return true
	}
	start, _ := d.findMarkerRegion()
	return start >= 0
}

// hasCatalog reports whether a file already carries a catalog section of either
// kind. A directory whose index.md does keeps its catalog managed even once it
// lists nothing, so the table empties instead of going stale.
func hasCatalog(text string) bool {
	d := newDoc(text)
	if start, _ := d.findSection(subdirsHeading); start >= 0 {
		return true
	}
	return d.hasEntriesSection()
}

// walkIndexes calls visit with the path and content of every index.md below root,
// skipping dot directories. Generate and Check share it through plan, so a
// freshness check and a real regeneration always see the same files.
func walkIndexes(root string, visit func(path, text string) error) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(d.Name(), "index.md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return visit(path, string(data))
	})
}

func buildSource(sc config.Source) (source.Source, error) {
	providers, err := source.Build(&config.Config{Sources: []config.Source{sc}})
	if err != nil {
		return nil, err
	}
	if len(providers) != 1 {
		return nil, fmt.Errorf("source %q did not build exactly one provider", sc.Name)
	}
	return providers[0], nil
}

// escapeText puts frontmatter plain text into a table cell. Only the two
// characters a table loses are escaped: a backslash, which markdown would read
// as an escape and drop, and a pipe, which would end the cell. Everything else is
// left as written, because agents read and search index.md raw, and an escaped
// identifier no longer matches a search for it.
func escapeText(value string) string {
	return escapeCell(strings.ReplaceAll(value, "\\", "\\\\"))
}

// escapeCell puts markdown into a table cell, which only a pipe or a line break
// would break. A subdirectory's description is already markdown, so its
// backslashes are its own escapes and stay as they are.
func escapeCell(value string) string {
	value = strings.ReplaceAll(value, "\n", " ")
	return strings.ReplaceAll(value, "|", "\\|")
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".daim-index-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
