// Package lint mechanically validates the entries of a bundle source before
// they are committed. It is a write-side gate, not a read-side filter: the
// tolerant parser still reads legacy and external content unchanged. Every
// check here is deterministic and mechanical; anything requiring judgment
// (whether a log.md line is warranted, whether a type name is apt) stays out.
package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/gjoranv/daim/internal/catalog"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
	"github.com/gjoranv/daim/internal/source"
)

// Severity classifies a finding. Errors are hard defects; warnings flag
// something a bundle should not carry but that a tolerant reader survives.
// Both count as findings for the exit code; the distinction guides the fixer.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Finding is one mechanical defect in an entry or a catalog. ID is the entry id
// (empty for catalog-level findings, which carry only a Location).
type Finding struct {
	ID       string `json:"id,omitempty"`
	Location string `json:"location"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// knownFields is the frontmatter vocabulary a bundle entry may declare. It is
// the OKF schema daim reads (see internal/entry) plus the provenance keys the
// format spec uses on both ends of a supersede link. Unlike the entry-type
// vocabulary, these field names are the adopted format itself, not a
// per-deployment convention, so they live in code. `metadata` is allowed as the
// externally owned staging shape the tolerant parser reads: any of these names
// found under it is read as a fallback, and one declared at both levels is
// reported by nestedConflicts.
var knownFields = map[string]bool{
	"type": true, "title": true, "name": true, "description": true,
	"applies-to": true, "resource": true, "sources": true,
	"superseded-by": true, "supersedes": true, "stale_after": true,
	"generated": true, "verified": true, "promotion": true, "metadata": true,
}

// legacyFields maps each retired frontmatter name to what replaced it. The
// tolerant parser still reads all of them, so an entry carrying one is not
// broken and nothing a reader sees is lost; it is a bundle daim itself authors
// still writing a name the format retired, which ages badly. That is exactly
// the warning severity: a defect the fixer should clear, not one that stops a
// reader.
var legacyFields = map[string]string{
	"timestamp":   "generated",
	"source":      "sources",
	"origin":      "sources[].author",
	"valid-until": "stale_after",
	"reviewed":    "verified",
}

// rootIndexFields is the complete frontmatter vocabulary OKF permits on a
// bundle-root index.md. daim-specific metadata belongs in daim.yaml, leaving
// the index structurally conformant.
var rootIndexFields = map[string]bool{"okf_version": true}

// supportedOKFVersions is the complete set of versions daim can author in a
// managed bundle. Readers deliberately do not consult it: an outside bundle
// using a newer version remains searchable under OKF's consumer rule.
var supportedOKFVersions = map[string]bool{"0.2": true}

var (
	// logSectionRe matches a log.md date section heading. The date opens the
	// heading; anything after it is a note the section may carry.
	logSectionRe = regexp.MustCompile(`^##\s+(\d{4}-\d{2}-\d{2})\b`)
	// isoDateRe matches an ISO date anywhere in a line.
	isoDateRe    = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	okfVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	wikilinkRe   = regexp.MustCompile(`\[\[([^\[\]]+)\]\]`)
	// mdLinkRe captures the target of a markdown inline link. Image links
	// (![alt](path)) match too, by design: a broken or root-escaping relative
	// image path is as much a defect as a broken text link. An optional "title"
	// after the URL is ignored.
	mdLinkRe = regexp.MustCompile(`\[[^\]]*\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)`)
	// splitLinkRe matches an inline link permissively enough to see one whose
	// label, bracket-to-parenthesis boundary, or target span a line break; the
	// caller narrows the matches to plausible links. Group 1 is the label, group
	// 2 the parenthesised part.
	splitLinkRe = regexp.MustCompile(`\[([^\[\]]*)\]\r?\n?\(([^()]*)\)`)
	// linkTargetRe accepts what an inline link target looks like once trimmed: a
	// path, URL, or anchor (something with a slash, dot, colon, or hash and no
	// spaces), optionally followed by a quoted title. An ordinary word in
	// parentheses fails it.
	linkTargetRe = regexp.MustCompile(`^[^\s"]*[./:#][^\s"]*(?:\s+"[^"]*")?$`)
)

// Target is one source to validate: its provider paired with its config.
type Target struct {
	Provider source.Source
	Config   config.Source
}

// Run validates the given target sources. The entry set per target is exactly
// what `daim list` enumerates (the same provider Scan), so the two commands
// never disagree on which files are entries.
//
// Two check depths exist, following the strict-config / tolerant-content split.
// A files bundle is content daim's own flows author, so it gets every check:
// frontmatter, type, promotion, applies-to, body, links, catalogs. Every other
// source (docs, records, staging, plan mirrors) holds externally owned content
// that the reader parses tolerantly, so imposing daim's authoring rules on it
// would report defects nobody can fix; there, id resolution is the only check.
//
// Id resolution is cross-source by nature, so `all` is the full configured
// source set, not just the targets: an entry's outbound lifecycle ids may point
// anywhere in the store, and a promotion that moves an entry between two bundles
// can dangle a reference held by a third source entirely.
func Run(targets []Target, all []source.Source, cfg *config.Config) ([]Finding, error) {
	if err := source.CheckAll(all); err != nil {
		return nil, err
	}
	// Every configured source is scanned once: the resolvable id set needs the
	// whole store, and a target's own entries come from the same scan.
	scanned := map[string][]entry.Entry{}
	ids := map[string]bool{}
	for _, s := range all {
		entries, err := s.Scan()
		if err != nil {
			return nil, err
		}
		scanned[s.Name()] = entries
		for _, e := range entries {
			ids[e.ID] = true
		}
	}
	resolves := func(id string) bool {
		// The short plan form a human copies out of a hit list names a real
		// entry, so it resolves through the same expansion `daim get` applies.
		return ids[id] || ids[source.ExpandID(cfg, id)]
	}

	// Source names are id prefixes, so the detector needs the configured set to
	// recognize ids minted from a name its grammar does not describe.
	sourceNames := make([]string, 0, len(cfg.Sources))
	for _, sc := range cfg.Sources {
		sourceNames = append(sourceNames, sc.Name)
	}

	var findings []Finding
	for _, t := range targets {
		entries, ok := scanned[t.Config.Name]
		if !ok {
			// A target outside the configured set (tests construct these).
			es, err := t.Provider.Scan()
			if err != nil {
				return nil, err
			}
			entries = es
		}
		// Role decides the check depth: config requires a single root for a
		// bundle, so a bundle is always a file tree. A cached bundle is read-only
		// here and its content can only be fixed in its repository, so it gets
		// the reference checks that apply to every source.
		full := t.Config.Role == "bundle" && !t.Config.IsRepositoryFiles()
		// The bundle's root, which the escapes-the-bundle link check and the
		// structural-file checks both need. A bundle has exactly one: config
		// rejects a glob-pathed bundle, so its single root is the whole tree. The
		// length test keeps a hand-constructed target (tests build these) from
		// reaching past what its config describes.
		root := ""
		if full {
			roots, err := source.Roots(t.Config)
			if err != nil {
				return nil, err
			}
			if len(roots) == 1 {
				root = roots[0]
			}
		}
		allowed := map[string]bool(nil)
		if full {
			var vocabularyFindings []Finding
			allowed, vocabularyFindings = bundleVocabulary(root)
			findings = append(findings, vocabularyFindings...)
		}
		for _, e := range entries {
			if full {
				findings = append(findings, lintEntry(e, allowed, root, cfg.EphemeralLinks)...)
			}
			findings = append(findings, lifecycleFindings(e, sourceNames, resolves)...)
		}
		if root != "" {
			idx, err := indexFindings(root)
			if err != nil {
				return nil, err
			}
			findings = append(findings, idx...)
			lg, err := logFindings(root)
			if err != nil {
				return nil, err
			}
			findings = append(findings, lg...)
		}
		if full && t.Config.Catalogs == "generated" {
			cat, err := catalog.Check(t.Config)
			if err != nil {
				return nil, err
			}
			for _, c := range cat {
				findings = append(findings, Finding{
					Location: c.IndexPath,
					Rule:     "catalog",
					Severity: SeverityError,
					Message:  c.Reason,
				})
			}
		}
	}
	return findings, nil
}

// indexFindings validates the frontmatter blocks of the index.md files under one
// scanned root. The format permits a block in the root's own index.md, where a
// bundle declares the format version it targets, and in no other index.md. daim
// never reads an index.md as an entry, so a block is harmless on every read
// path; this check only keeps the permitted one from accumulating fields nothing
// reads, and reports a block in a subdirectory index.md, where the format allows
// none.
func indexFindings(root string) ([]Finding, error) {
	var findings []Finding
	rootIndexSeen := false
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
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
		isRoot := filepath.Dir(path) == root
		if isRoot {
			rootIndexSeen = true
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		add := func(severity, msg string) {
			findings = append(findings, Finding{Location: path, Rule: "index-frontmatter", Severity: severity, Message: msg})
		}
		fm, _ := entry.SplitFrontmatter(data)
		if fm == nil {
			if isRoot {
				add(SeverityError, `bundle-root index.md must declare okf_version: "0.2"`)
			}
			return nil
		}
		if !isRoot {
			add(SeverityWarning, "only a bundle-root index.md may carry frontmatter")
			return nil
		}
		var probe map[string]any
		if err := yaml.Unmarshal(fm, &probe); err != nil {
			add(SeverityError, fmt.Sprintf("frontmatter does not parse: %v", err))
			return nil
		}
		var unexpected []string
		for k := range probe {
			if !rootIndexFields[k] {
				unexpected = append(unexpected, k)
			}
		}
		sort.Strings(unexpected)
		for _, k := range unexpected {
			add(SeverityError, fmt.Sprintf("unexpected field %q; a bundle-root index.md declares only okf_version", k))
		}
		rawVersion, declared := probe["okf_version"]
		version, ok := rawVersion.(string)
		switch {
		case !declared || rawVersion == nil:
			add(SeverityError, `bundle-root index.md must declare okf_version: "0.2"`)
		case !ok || !okfVersionRe.MatchString(version):
			add(SeverityError, `okf_version must be a quoted major.minor version such as "0.2"`)
		case !supportedOKFVersions[version]:
			add(SeverityError, fmt.Sprintf("okf_version %q is unsupported for managed-bundle authoring; upgrade daim before migrating and declaring that version", version))
		}
		return nil
	})
	if !rootIndexSeen {
		findings = append(findings, Finding{
			Location: filepath.Join(root, "index.md"),
			Rule:     "index-frontmatter",
			Severity: SeverityError,
			Message:  `bundle-root index.md must declare okf_version: "0.2"`,
		})
	}
	return findings, err
}

// logFindings checks the milestone lines of a bundle's log.md against the date
// sections they sit in. The log is reverse-chronological by date heading, so a
// line appended into an older section dates its event wrong for every later
// reader; the incidents behind this check were capture sessions writing today's
// milestone under a months-old heading.
//
// Only the loud variant is mechanically detectable: a line carrying an ISO date
// its own heading contradicts. A dateless line under the wrong heading reads as
// correct here, so this is a tripwire, not a guarantee; the placement rule itself
// belongs to the capture flow, where it fires.
//
// A warning rather than an error: no read path parses log.md, and the line's own
// date still tells a reader when the event happened, so this is a defect for the
// fixer to clear, not one that breaks anything.
func logFindings(root string) ([]Finding, error) {
	path := filepath.Join(root, "log.md")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var findings []Finding
	// A heading that is not a date closes the section it followed, so prose under
	// it is not checked against a date that no longer applies.
	section := ""
	var open entry.Fence
	inFence := false
	for i, ln := range strings.Split(string(data), "\n") {
		if inFence {
			if open.ClosedBy(ln) {
				inFence = false
			}
			continue
		}
		if f, ok := entry.OpeningFence(ln); ok {
			open, inFence = f, true
			continue
		}
		if strings.HasPrefix(ln, "#") {
			section = ""
			if m := logSectionRe.FindStringSubmatch(ln); m != nil {
				section = m[1]
			}
			continue
		}
		if section == "" {
			continue
		}
		for _, d := range isoDateRe.FindAllString(ln, -1) {
			if d == section {
				continue
			}
			findings = append(findings, Finding{
				Location: path,
				Rule:     "log-date",
				Severity: SeverityWarning,
				Message:  fmt.Sprintf("line %d dates %s but sits under the %s section; a milestone line goes under a section for its own date", i+1, d, section),
			})
			break // one finding per line: the first mismatch names the defect
		}
	}
	return findings, nil
}

// idShapes are the id forms daim mints, as a grammar: a files id
// (`<source>:<relpath>`) and a plan chunk id
// (`<owner>/<repo>#<number>/<chunk>`, or the short `<repo>#...` display form).
// The files shape covers ordinary source names; names outside it are matched
// from the configured set instead, see looksLikeID.
var idShapes = []*regexp.Regexp{
	regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*:[^\s]+$`),
	regexp.MustCompile(`^[^\s]+#[0-9]+/[^\s]+$`),
}

// looksLikeID reports whether a lifecycle value addresses a daim entry, as
// opposed to being an external reference or a human note. Only such values are
// resolved: these fields legitimately carry URLs and prose, and reporting those
// as dangling would make the check unusable. URL and mail/tel forms are excluded
// first, since a URL also carries a colon and may carry a #.
//
// Recognition is the union of two tests, because neither alone covers every id.
// A configured source name is an id prefix whatever characters it uses: config
// constrains a name only to be non-empty and unique, and a files id is that name
// verbatim, so a legal name like "team/docs" mints ids no general grammar admits.
// The grammar is still needed after that, because a reference whose source prefix
// is no longer configured is precisely a dangling reference: a renamed or removed
// source is when stored ids break, and prefix matching alone would skip it.
func looksLikeID(v string, sourceNames []string) bool {
	if strings.Contains(v, "://") || strings.HasPrefix(v, "mailto:") || strings.HasPrefix(v, "tel:") {
		return false
	}
	for _, name := range sourceNames {
		rest, ok := strings.CutPrefix(v, name+":")
		// The remainder must be a path, not prose: a note that merely opens with
		// the source name ("docs: see the rewrite") is not an id reference.
		if ok && rest != "" && !strings.ContainsAny(rest, " \t") {
			return true
		}
	}
	for _, re := range idShapes {
		if re.MatchString(v) {
			return true
		}
	}
	return false
}

// lifecycleFindings resolves an entry's outbound supersede-link ids against the
// whole configured store. A promotion changes an entry's id, so a reference held
// anywhere else keeps pointing at an id that no longer exists; nothing else
// detects that. Reporting only: healing the reference stays with the skills.
func lifecycleFindings(e entry.Entry, sourceNames []string, resolves func(string) bool) []Finding {
	var findings []Finding
	for _, ref := range e.LifecycleRefs() {
		if !looksLikeID(ref.Value, sourceNames) || resolves(ref.Value) {
			continue
		}
		findings = append(findings, Finding{
			ID:       e.ID,
			Location: e.Location,
			Rule:     "lifecycle-id",
			Severity: SeverityError,
			Message:  fmt.Sprintf("%s %q does not resolve to an entry in any configured source", ref.Field, ref.Value),
		})
	}
	return findings
}

// nestedConflicts returns the fields an entry declares both at top level and
// under `metadata:`, sorted. The parser reads a nested field only as a fallback,
// so a field present at both levels resolves to the top-level value and silently
// drops the nested one: no reader is broken, but the entry states two things and
// only one is heard, which is the defect worth naming.
//
// Legacy names count, since the parser reads those too and a nested one is
// dropped just as quietly. `metadata` itself does not: a `metadata.metadata` is
// never read as a second nesting level, so reporting it as a conflict would name a
// resolution that never happens.
func nestedConflicts(probe map[string]any, declared map[string]bool) []string {
	nested, ok := probe["metadata"].(map[string]any)
	if !ok {
		return nil
	}
	var conflicts []string
	for k := range nested {
		if k == "metadata" || !declared[k] {
			continue
		}
		if knownFields[k] || legacyFields[k] != "" {
			conflicts = append(conflicts, k)
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

// typeSet builds a lookup of one bundle's declared entry-type vocabulary.
func typeSet(types []string) map[string]bool {
	set := make(map[string]bool, len(types))
	for _, t := range types {
		set[t] = true
	}
	return set
}

// bundleVocabulary reads the complete, machine-readable type vocabulary from a
// managed bundle's daim-specific metadata file. It is intentionally separate
// from the OKF root index structure.
func bundleVocabulary(root string) (map[string]bool, []Finding) {
	path := filepath.Join(root, "daim.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		message := "managed bundle needs daim.yaml declaring entry_types"
		if !os.IsNotExist(err) {
			message = fmt.Sprintf("read daim.yaml entry_types: %v", err)
		}
		return nil, []Finding{{Location: path, Rule: "entry-types", Severity: SeverityError, Message: message}}
	}
	var contract struct {
		EntryTypes []string `yaml:"entry_types"`
	}
	if err := yaml.Unmarshal(data, &contract); err != nil {
		return nil, []Finding{{Location: path, Rule: "entry-types", Severity: SeverityError, Message: fmt.Sprintf("parse daim.yaml entry_types: %v", err)}}
	}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(data, &fields); err != nil {
		return nil, []Finding{{Location: path, Rule: "entry-types", Severity: SeverityError, Message: fmt.Sprintf("parse daim.yaml: %v", err)}}
	}
	for name := range fields {
		if name != "entry_types" {
			return nil, []Finding{{Location: path, Rule: "bundle-metadata", Severity: SeverityError, Message: fmt.Sprintf("unknown daim.yaml field %q; only entry_types is supported", name)}}
		}
	}
	if len(contract.EntryTypes) == 0 {
		return nil, []Finding{{Location: path, Rule: "entry-types", Severity: SeverityError, Message: "managed bundle daim.yaml must declare a non-empty entry_types vocabulary"}}
	}
	seen := make(map[string]bool, len(contract.EntryTypes))
	for i, entryType := range contract.EntryTypes {
		entryType = strings.TrimSpace(entryType)
		if entryType == "" {
			return nil, []Finding{{Location: path, Rule: "entry-types", Severity: SeverityError, Message: fmt.Sprintf("daim.yaml entry_types[%d] is empty", i)}}
		}
		if seen[entryType] {
			return nil, []Finding{{Location: path, Rule: "entry-types", Severity: SeverityError, Message: fmt.Sprintf("daim.yaml entry_types repeats %q", entryType)}}
		}
		seen[entryType] = true
	}
	return seen, nil
}

// timestampFindings reports values that a tolerant reader can still consume but
// that a managed bundle should no longer write. The source text is inspected so
// a date-only value cannot silently become midnight UTC through ParseTime.
func timestampFindings(fm []byte, add func(rule, severity, message string)) {
	var raw struct {
		Generated struct {
			At string `yaml:"at"`
		} `yaml:"generated"`
		Verified   yaml.Node `yaml:"verified"`
		StaleAfter string    `yaml:"stale_after"`
	}
	if err := yaml.Unmarshal(fm, &raw); err != nil {
		return
	}
	check := func(field, value string) {
		if value == "" {
			return
		}
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			add("timestamp-format", SeverityWarning,
				fmt.Sprintf("%s %q is noncanonical; write an RFC 3339 datetime with an explicit offset", field, value))
		}
	}
	check("generated.at", raw.Generated.At)
	check("stale_after", raw.StaleAfter)
	type event struct{ by, at string }
	var humans []event
	checkVerification := func(node *yaml.Node) {
		var ev event
		for i := 0; i+1 < len(node.Content); i += 2 {
			switch node.Content[i].Value {
			case "by":
				ev.by = node.Content[i+1].Value
			case "at":
				ev.at = node.Content[i+1].Value
			}
		}
		// An event without an instant cannot be ordered against anything, so its
		// absence is the degenerate malformed timestamp and is reported by the
		// same rule, rather than slipping past both checks.
		if ev.by != "" && ev.at == "" {
			add("timestamp-format", SeverityWarning,
				fmt.Sprintf("verified.at is missing for the event by %q; write an RFC 3339 datetime with an explicit offset", ev.by))
		}
		check("verified.at", ev.at)
		if strings.HasPrefix(ev.by, "human:") {
			humans = append(humans, ev)
		}
	}
	switch raw.Verified.Kind {
	case yaml.MappingNode:
		checkVerification(&raw.Verified)
	case yaml.SequenceNode:
		for _, ev := range raw.Verified.Content {
			if ev.Kind == yaml.MappingNode {
				checkVerification(ev)
			}
		}
	}

	// A human verification vouches for the content as it was at that instant, so
	// a later generated.at means the content changed meaningfully after the last
	// person checked it and the verification no longer covers what the entry
	// says. Only human events count: a process event is provenance, not review,
	// and an entry with no human verification is making no claim to be checked.
	// The comparison runs only when every timestamp it needs parses canonically;
	// a malformed or missing one is already reported by the format check, and comparing
	// around it could produce a second, possibly false, finding.
	if len(humans) == 0 {
		return
	}
	generated, err := time.Parse(time.RFC3339, raw.Generated.At)
	if err != nil {
		return
	}
	var newest event
	var newestAt time.Time
	for _, ev := range humans {
		at, err := time.Parse(time.RFC3339, ev.at)
		if err != nil {
			return
		}
		if newest.by == "" || at.After(newestAt) {
			newest, newestAt = ev, at
		}
	}
	if newestAt.Before(generated) {
		add("verified-stale", SeverityError, fmt.Sprintf(
			"generated.at %s is later than the newest human verification, %s by %s; a meaningful content change needs a fresh human verified event, and an editorial, title, cross-link-only, catalog, or metadata-only change must leave generated.at unchanged",
			raw.Generated.At, newest.at, newest.by))
	}
}

func lintEntry(e entry.Entry, allowed map[string]bool, root string, ephemeral []string) []Finding {
	var findings []Finding
	add := func(rule, severity, msg string) {
		findings = append(findings, Finding{ID: e.ID, Location: e.Location, Rule: rule, Severity: severity, Message: msg})
	}

	data, err := os.ReadFile(e.Location)
	if err != nil {
		add("read", SeverityError, fmt.Sprintf("cannot read entry file: %v", err))
		return findings
	}
	fm, body := entry.SplitFrontmatter(data)

	// Frontmatter: present, parses, and carries only known fields. declared is the
	// raw key set, which says whether a field appears at all, independently of
	// what it parsed to.
	declared := map[string]bool{}
	if fm == nil {
		add("frontmatter", SeverityError, "no YAML frontmatter block")
	} else {
		var probe map[string]any
		if err := yaml.Unmarshal(fm, &probe); err != nil {
			add("frontmatter", SeverityError, fmt.Sprintf("frontmatter does not parse: %v", err))
		} else {
			var unknown, legacy []string
			for k := range probe {
				declared[k] = true
				switch {
				case knownFields[k]:
				case legacyFields[k] != "":
					legacy = append(legacy, k)
				default:
					unknown = append(unknown, k)
				}
			}
			sort.Strings(unknown)
			sort.Strings(legacy)
			for _, k := range unknown {
				add("unknown-field", SeverityWarning, fmt.Sprintf("unknown frontmatter field %q", k))
			}
			for _, k := range legacy {
				add("legacy-field", SeverityWarning, fmt.Sprintf("frontmatter field %q is retired; write %s instead", k, legacyFields[k]))
			}
			if _, declared := probe["metadata"]; declared {
				add("metadata", SeverityError, "managed bundle entries must declare fields at the top level; metadata is reserved for externally owned input")
			}
			for _, k := range nestedConflicts(probe, declared) {
				add("metadata-conflict", SeverityWarning, fmt.Sprintf("field %q is declared both at top level and under metadata; the top-level value is used and the nested one ignored", k))
			}
			timestampFindings(fm, add)
		}
	}

	// Type present, and in this managed bundle's complete vocabulary.
	if e.Type == "" {
		add("type", SeverityError, "missing type")
	} else if allowed != nil && !allowed[e.Type] {
		add("type", SeverityError, fmt.Sprintf("type %q is not in this bundle's entry_types vocabulary", e.Type))
	}

	// A declared promotion disposition must be in the vocabulary. This is an
	// error, not a warning: a later session acts on the value, and one it does
	// not recognize reads as no disposition at all, silently making a held entry
	// eligible again. A blank value is the same defect, so declaration is read
	// from the raw key set rather than the parsed value: a bare `promotion:` key
	// parses to the same empty string as an absent field, and only the key set
	// tells an unfinished edit from a deliberately eligible entry.
	if declared["promotion"] && !entry.IsValidPromotion(e.Promotion) {
		if e.Promotion == "" {
			add("promotion", SeverityError, fmt.Sprintf("promotion is declared but empty; omit the field to mean eligible, or set one of: %s", strings.Join(entry.ValidPromotions, ", ")))
		} else {
			add("promotion", SeverityError, fmt.Sprintf("promotion %q is not a valid disposition; valid: %s", e.Promotion, strings.Join(entry.ValidPromotions, ", ")))
		}
	}

	// `resource` names the external source of truth a pointer entry defers to, so
	// on any other type it states an aboutness the entry does not have. What a
	// derived entry's knowledge came from is `sources`, and a documentation link a
	// reader may want belongs in the body. The pointer type name is the format's
	// own, like the field names it governs, so it lives here rather than in the
	// bundle's entry_types vocabulary.
	//
	// The rule is biconditional, so the converse is checked too: deferring to a
	// source of truth is the whole content of the pointer type, and a pointer
	// naming none points at nothing. Declaration and value both count there: a
	// bare `resource:` key names nothing either.
	//
	// The parser also reads fields nested under `metadata:`, an externally owned
	// staging shape tolerated on read. Those are not author-declared frontmatter,
	// so both checks read only the top-level keys: a pointer whose resource is
	// nested still owes the bundle a declared one. A declared-but-empty top level
	// wins over that nested value on every read path, so it hides the source of
	// truth rather than inheriting it.
	if declared["resource"] && e.Type != "pointer" {
		add("resource", SeverityError, "resource is valid only on a pointer entry; a derived entry names its provenance in sources, and a documentation link belongs in the body")
	}
	if e.Type == "pointer" && (!declared["resource"] || e.Resource == "") {
		add("resource", SeverityError, "a pointer entry needs a non-empty top-level resource naming the source of truth it defers to; an entry deferring to nothing is another type")
	}

	// Provenance has to stay readable longer than the entry lives, and the
	// durability of an arbitrary URL is not decidable: nothing in a link says how
	// long it will answer. What is decidable is whether it names a surface this
	// deployment knows to expire, which is why the patterns are configured rather
	// than built in. So this is a tripwire for the loud case, not a guarantee, and
	// a deployment that declares no patterns gets no check. The norm itself lives
	// in the capture flow, at the moment the link is chosen.
	//
	// The finding names the link rather than its index: the provenance list is also
	// read from the retired `source:` and `origin:` keys and from a nested
	// `metadata.sources`, so an index into `sources` can point at a key the file
	// does not have.
	for _, src := range e.Sources {
		if pattern, ok := matchEphemeral(src.Resource, ephemeral); ok {
			add("ephemeral-link", SeverityWarning, fmt.Sprintf("provenance link %q matches the ephemeral-link pattern %q; cite the durable artifact that produced the evidence, or capture the conclusion into an issue or record and cite that, and keep the transient detail in the body", src.Resource, pattern))
		}
	}

	// The actor convention spells a producer with its version, and an agent knows
	// its own model, so a bare producer costs the one axis that lets entry quality
	// be calibrated by producer later. Human and process actors carry no version by
	// construction and are exempt. A warning, not an error: the entry is readable
	// and attributed, only less precisely than the convention allows, and a corpus
	// written before the rule cannot be healed by guessing versions.
	if by := e.GeneratedBy; by != "" && !strings.HasPrefix(by, "human:") && !strings.HasPrefix(by, "process:") {
		// Both halves must be there: a trailing slash is the half-finished edit the
		// rule is aimed at, not a version.
		if producer, version, ok := strings.Cut(by, "/"); !ok || producer == "" || version == "" {
			add("actor-version", SeverityWarning, fmt.Sprintf("generated.by %q does not follow the actor convention <producer>/<version> (or human:<id>, process:<id>); a session knows its own model", by))
		}
	}

	// applies-to entries must be owner-qualified (owner/repo, optionally :path).
	for _, a := range e.AppliesTo {
		if !ownerQualified(a) {
			add("applies-to", SeverityError, fmt.Sprintf("applies-to %q is not owner-qualified (expected owner/repo)", a))
		}
	}

	prose, hasH1, h1Line := scanProse(body)
	if hasH1 {
		add("body-h1", SeverityError, fmt.Sprintf("body has a level-1 heading (line %d); the title belongs in frontmatter, not a body H1", h1Line))
	}
	for _, w := range uniqueSorted(wikilinkRe.FindAllStringSubmatch(prose, -1)) {
		add("wikilink", SeverityError, fmt.Sprintf("wikilink [[%s]]; bundle entries use plain markdown links", w))
	}
	for _, f := range relativeLinkFindings(e, prose, root) {
		findings = append(findings, f)
	}
	for _, f := range splitLinkFindings(e, prose, bodyStartLine(data, body)) {
		findings = append(findings, f)
	}
	return findings
}

// bodyStartLine returns the 1-based file line on which the body begins. The
// tolerant split trims the blank lines between the frontmatter and the body, so
// the offset is measured on the bytes the split consumed rather than counted
// from the frontmatter alone. The body is always a suffix of the file; should
// that ever stop holding, line 1 is reported rather than a wrong line.
func bodyStartLine(data []byte, body string) int {
	consumed := len(data) - len(body)
	if consumed < 0 || string(data[consumed:]) != body {
		return 1
	}
	return strings.Count(string(data[:consumed]), "\n") + 1
}

// splitLinkFindings reports an inline link whose `[label](target)` is broken by
// a line break. CommonMark tolerates a break inside the label, but Obsidian and
// IntelliJ, the viewers a bundle is read in, render neither that nor a break
// between `]` and `(` as a link, so the rule is portability, not syntax. The
// match is deliberately narrow: exactly one physical line break, and a target
// that looks like a path, URL, or anchor, so a bracketed word followed on the
// next line by an ordinary parenthetical is not mistaken for a link.
// Reference-style links have no `](` and are never matched.
func splitLinkFindings(e entry.Entry, prose string, bodyStart int) []Finding {
	var findings []Finding
	for _, m := range splitLinkRe.FindAllStringSubmatchIndex(prose, -1) {
		whole := prose[m[0]:m[1]]
		if strings.Count(whole, "\n") != 1 {
			continue
		}
		// The one break may sit anywhere in the parentheses, including the middle
		// of the target, so it is removed before the target's shape is judged.
		target := strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(prose[m[4]:m[5]]))
		if !linkTargetRe.MatchString(target) {
			continue
		}
		line := bodyStart + strings.Count(prose[:m[0]], "\n")
		shown := strings.ReplaceAll(whole, "\n", "\\n")
		findings = append(findings, Finding{ID: e.ID, Location: e.Location, Rule: "split-link", Severity: SeverityError,
			Message: fmt.Sprintf("inline link %q is split across lines %d-%d; keep [label](target) on one line, since Obsidian and IntelliJ do not render a split link", shown, line, line+1)})
	}
	return findings
}

// matchEphemeral returns the first configured pattern the link contains. Matching
// is case-insensitive, since a host written in mixed case is the same surface and
// would otherwise slip the check. A wildcard matches zero or more characters;
// other glob and regular-expression syntax is literal.
func matchEphemeral(link string, patterns []string) (string, bool) {
	if link == "" {
		return "", false
	}
	lower := strings.ToLower(link)
	for _, pattern := range patterns {
		if ephemeralPatternMatches(lower, strings.ToLower(pattern)) {
			return pattern, true
		}
	}
	return "", false
}

func ephemeralPatternMatches(link, pattern string) bool {
	if !strings.Contains(pattern, "*") {
		return strings.Contains(link, pattern)
	}

	position := 0
	for _, part := range strings.Split(pattern, "*") {
		if part == "" {
			continue
		}
		index := strings.Index(link[position:], part)
		if index == -1 {
			return false
		}
		position += index + len(part)
	}
	return true
}

// ownerQualified reports whether an applies-to value names owner/repo (with an
// optional :path suffix), i.e. carries an owner segment before the repo.
func ownerQualified(a string) bool {
	repo := a
	if i := strings.IndexByte(repo, ':'); i >= 0 {
		repo = repo[:i]
	}
	slash := strings.IndexByte(repo, '/')
	return slash > 0 && slash < len(repo)-1
}

// scanProse returns the body with fenced code blocks removed (so links and
// wikilinks inside code samples do not trip checks) and reports the first
// level-1 heading found outside code, with its 1-based line number. Indented
// (four-space) code blocks are not stripped; links inside them are still
// checked. That is rare in these entries and accepted for now.
func scanProse(body string) (prose string, hasH1 bool, h1Line int) {
	var b strings.Builder
	// Fence tracking goes through the shared markdown helper, which closes a fence
	// only on a run at least as long as its opener. An entry documenting the format
	// quotes markdown inside markdown, so the outer fence is the longer one; ending
	// it at the inner fence would expose the example and report the wikilinks and
	// links it deliberately shows as defects in the entry itself.
	//
	// A stripped line is replaced by an empty one rather than dropped, so an
	// offset into the prose still maps to the same body line: the findings that
	// name a line count newlines in the prose to find it.
	var open entry.Fence
	inFence := false
	for i, ln := range strings.Split(body, "\n") {
		if inFence {
			if open.ClosedBy(ln) {
				inFence = false
			}
			b.WriteByte('\n')
			continue
		}
		if f, ok := entry.OpeningFence(ln); ok {
			open, inFence = f, true
			b.WriteByte('\n')
			continue
		}
		if !hasH1 && isH1(ln) {
			hasH1, h1Line = true, i+1
		}
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	return b.String(), hasH1, h1Line
}

// isH1 reports whether a line is a level-1 ATX heading. CommonMark allows up to
// three leading spaces and requires a space (or end of line) after the single #.
// Setext H1s (a title underlined with ===) are intentionally out of scope: the
// title-duplication incidents behind #40 were all ATX.
func isH1(line string) bool {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	if n > 3 {
		return false
	}
	rest := line[n:]
	return rest == "#" || strings.HasPrefix(rest, "# ")
}

// relativeLinkFindings flags markdown links whose relative file target does not
// resolve, or (for single-path bundles) escapes the bundle root. External
// links, absolute paths, and pure anchors are left alone.
func relativeLinkFindings(e entry.Entry, prose, root string) []Finding {
	var findings []Finding
	dir := filepath.Dir(e.Location)
	for _, m := range mdLinkRe.FindAllStringSubmatch(prose, -1) {
		target := m[1]
		if target == "" || strings.HasPrefix(target, "#") {
			continue // pure in-page anchor
		}
		if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "tel:") {
			continue // external
		}
		if strings.HasPrefix(target, "/") {
			continue // absolute path, not a relative link
		}
		// Drop any fragment/query so the filesystem lookup sees only the path.
		path := target
		if i := strings.IndexAny(path, "#?"); i >= 0 {
			path = path[:i]
		}
		if path == "" {
			continue
		}
		abs := filepath.Join(dir, filepath.FromSlash(path))
		if _, err := os.Stat(abs); err != nil {
			findings = append(findings, Finding{ID: e.ID, Location: e.Location, Rule: "relative-link", Severity: SeverityError, Message: fmt.Sprintf("relative link %q does not resolve to a file", target)})
			continue
		}
		if root != "" {
			rel, err := filepath.Rel(root, abs)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				findings = append(findings, Finding{ID: e.ID, Location: e.Location, Rule: "relative-link", Severity: SeverityError, Message: fmt.Sprintf("relative link %q escapes the bundle root", target)})
			}
		}
	}
	return findings
}

// uniqueSorted collapses regex submatches (index 1 is the captured group) to a
// sorted set of distinct values, for deterministic finding order.
func uniqueSorted(matches [][]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		v := m[1]
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
