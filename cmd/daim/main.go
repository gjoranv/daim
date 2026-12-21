// Command daim is the phase-1 retrieval CLI for the durable AI memory system.
// It mirrors plan issues, queries configured memory sources by keyword, type,
// and applies-to, returns a compact attributed hit list, fetches full entries by
// id, and logs queries with caller attribution. Agents and humans use the same
// commands; it needs no always-on service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/catalog"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/lint"
	"github.com/gjoranv/daim/internal/output"
	"github.com/gjoranv/daim/internal/plansync"
	"github.com/gjoranv/daim/internal/query"
	"github.com/gjoranv/daim/internal/querylog"
	"github.com/gjoranv/daim/internal/scaffold"
	"github.com/gjoranv/daim/internal/snapshot"
	"github.com/gjoranv/daim/internal/source"
)

const usage = `daim - durable AI memory retrieval

Usage:
  daim query [flags] <keywords...>   Search memory sources; compact hit list
  daim get [flags] <id>              Fetch one entry's full text by id
  daim recalls [flags]               Rank entries by recall frequency
  daim sync [--force]                Refresh cached repository files and issue
                                     mirrors; --force ignores freshness
  daim sources                       List configured sources and entry counts
  daim list <source>                 Enumerate a files source's entries
  daim lint [source]                 Validate entries before commit; all sources
                                     when no source is named
  daim catalog [--check] <source>    Regenerate a bundle's entry and
                                     subdirectory catalogs; --check reports
                                     stale ones and writes nothing, for every
                                     generated bundle when no source is named
  daim init [flags] <dir>            Scaffold a new bundle directory
  daim setup [flags]                Preview or apply personal skill activation
                                     and owned-link removal
  daim version                       Report this binary's build

Common flags:
  --config <path>   Config file (default $DAIM_CONFIG or ~/.config/daim/config.yaml)
  --caller <who>    agent|human for the query log (default $DAIM_CALLER or human)
  --purpose <why>   recall|diagnostic for the query log (default recall).
                    Mark a verification query diagnostic so recall-frequency
                    ranking does not count it. Declared per query, never
                    session-wide.
  --json            Machine-readable output

Query flags:
  --type <t>        Restrict to entries of this type. Naming a preference type
                    (e.g. feedback) surfaces it without --include-prefs.
  --applies-to <a>  Restrict to entries whose applies-to contains this
  --limit <n>       Cap number of hits (default 20)
  --include-prefs   Include preference/feedback entries (hidden by default)
  --ungrouped       List every matching plan chunk separately, instead of
                    collapsing an issue's chunks behind the highest-scoring one

Recalls flags:
  --source <name>   Restrict to entries belonging to this source
  --limit <n>       Cap number of rows (default 20; 0 for all)

Init flags:
  --defer-contract  Scaffold a skeleton bundle that defers to the routing
                    taxonomy and format spec of the deployment's existing
                    contract-bearing bundle, instead of seeding its own. Use it
                    for a bundle joining a deployment that already has those
                    two files.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "query":
		err = runQueryWithSetupHint(args, os.Stdout, os.Stderr)
	case "get":
		err = runGet(args, os.Stdout)
	case "recalls":
		err = runRecalls(args, os.Stdout)
	case "sync":
		err = runSync(args, os.Stdout)
	case "sources":
		err = runSources(args, os.Stdout)
	case "list":
		err = runList(args, os.Stdout)
	case "lint":
		err = runLint(args, os.Stdout)
	case "catalog":
		err = runCatalog(args, os.Stdout)
	case "init":
		err = runInit(args, os.Stdout)
	case "setup":
		err = runSetup(args, os.Stdin, os.Stdout)
	// --version is accepted as an alias because it is the first thing people
	// type, which is how the missing command was noticed in the first place.
	case "version", "--version", "-version":
		err = runVersion(args, os.Stdout)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "daim: %v\n", err)
		os.Exit(1)
	}
}

func runQuery(args []string, out io.Writer) error {
	return runQueryWithDiagnostics(args, out, os.Stderr)
}

func runQueryWithDiagnostics(args []string, out, diagnostics io.Writer) error {
	fs := flag.NewFlagSet("query", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	typ := fs.String("type", "", "restrict to type")
	appliesTo := fs.String("applies-to", "", "restrict to applies-to substring")
	caller := fs.String("caller", "", "agent|human")
	purpose := fs.String("purpose", "", "recall|diagnostic")
	asJSON := fs.Bool("json", false, "machine-readable output")
	includePrefs := fs.Bool("include-prefs", false, "include preference entries")
	ungrouped := fs.Bool("ungrouped", false, "list plan chunks separately instead of grouping per issue")
	limit := fs.Int("limit", 20, "max hits")
	keywords := splitKeywords(parseInterspersed(fs, args))

	who, err := resolveCaller(*caller)
	if err != nil {
		return err
	}
	why, err := querylog.NormalizePurpose(*purpose)
	if err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	sources, err := source.Build(cfg)
	if err != nil {
		return err
	}
	f := query.Filter{
		Keywords:     keywords,
		Type:         *typ,
		AppliesTo:    *appliesTo,
		IncludePrefs: *includePrefs,
		Ungrouped:    *ungrouped,
		Limit:        *limit,
	}
	results, err := query.Run(sources, f)
	for _, diagnostic := range results.Diagnostics {
		fmt.Fprintln(diagnostics, "daim:", diagnostic)
	}
	if err != nil {
		return err
	}

	ids := make([]string, len(results.Hits))
	for i, r := range results.Hits {
		ids[i] = r.Entry.ID
	}
	appendLog(cfg, querylog.Event{
		Caller:      who,
		Purpose:     why,
		Action:      "query",
		Query:       strings.Join(keywords, " "),
		Type:        *typ,
		AppliesTo:   *appliesTo,
		ResultCount: len(results.Hits),
		ResultIDs:   ids,
		Total:       results.Total,
		Fallback:    results.Fallback,
		ToppedUp:    results.ToppedUp,
	})

	if err := output.Hits(out, results, output.HitOptions{
		JSON:      *asJSON,
		ShortenID: idShortener(cfg),
		Color:     colorEnabled(out),
	}); err != nil {
		return err
	}
	if !*asJSON && len(results.Hits) == 0 {
		return printFilterHint(out, results, *typ, *appliesTo)
	}
	return nil
}

// printFilterHint helps a caller whose --type/--applies-to filter matched
// nothing: when the filtered value is one no entry carries, it lists the
// observed values, so an empty result reads as "no entry has that value"
// rather than a silently broken filter. The full discovery command
// is deferred; this is the inline hint.
func printFilterHint(out io.Writer, results query.Results, typ, appliesTo string) error {
	if typ == "" && appliesTo == "" {
		return nil
	}
	types, applies := results.Types, results.AppliesTo
	if typ != "" && !hasFold(types, typ) {
		if len(types) == 0 {
			fmt.Fprintf(out, "no entry declares a type; --type %q cannot match\n", typ)
		} else {
			fmt.Fprintf(out, "no entry has type %q; observed types: %s\n", typ, formatCounts(types))
		}
	}
	if appliesTo != "" && !hasSubstr(applies, appliesTo) {
		if len(applies) == 0 {
			fmt.Fprintf(out, "no entry declares applies-to; --applies-to %q cannot match\n", appliesTo)
		} else {
			fmt.Fprintf(out, "no entry's applies-to contains %q; observed applies-to: %s\n", appliesTo, formatCounts(applies))
		}
	}
	return nil
}

// hasFold reports whether any key equals want, case-insensitively (matching the
// --type filter's comparison).
func hasFold(m map[string]int, want string) bool {
	for k := range m {
		if strings.EqualFold(k, want) {
			return true
		}
	}
	return false
}

// hasSubstr reports whether any key contains want, case-insensitively (matching
// the --applies-to filter's substring comparison).
func hasSubstr(m map[string]int, want string) bool {
	want = strings.ToLower(want)
	for k := range m {
		if strings.Contains(strings.ToLower(k), want) {
			return true
		}
	}
	return false
}

// formatCounts renders a value->count map as "value (count)", ordered by
// descending count then value.
func formatCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s (%d)", k, m[k])
	}
	return strings.Join(parts, ", ")
}

func runGet(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	caller := fs.String("caller", "", "agent|human")
	purpose := fs.String("purpose", "", "recall|diagnostic")
	asJSON := fs.Bool("json", false, "machine-readable output")
	pos := parseInterspersed(fs, args)
	if len(pos) != 1 {
		return fmt.Errorf("get requires exactly one id")
	}
	who, err := resolveCaller(*caller)
	if err != nil {
		return err
	}
	why, err := querylog.NormalizePurpose(*purpose)
	if err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	sources, err := source.Build(cfg)
	if err != nil {
		return err
	}
	// Accept the canonical id, or an unambiguous short "repo#..." form as shown
	// in the human hit list.
	id := source.ExpandID(cfg, pos[0])

	for _, s := range sources {
		if !s.Owns(id) {
			continue
		}
		e, ok, err := s.Get(id)
		if err != nil {
			return err
		}
		if !ok {
			// Another source may own the same prefix (rare); keep looking.
			continue
		}
		appendLog(cfg, querylog.Event{
			Caller:  who,
			Purpose: why,
			Action:  "fetch",
			FetchID: e.ID,
		})
		return output.Entry(out, e, *asJSON)
	}
	return fmt.Errorf("no entry with id %q", id)
}

// runRecalls ranks entries by how often genuine recalls returned them, so
// candidate selection has a most-recalled list without parsing the query log
// itself. Like `list` it is mechanical analysis, not recall: it writes no
// query-log record, so reading the ranking never changes it.
func runRecalls(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("recalls", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	sourceName := fs.String("source", "", "restrict to one source's entries")
	asJSON := fs.Bool("json", false, "machine-readable output")
	limit := fs.Int("limit", 20, "max rows (0 for all)")
	if pos := parseInterspersed(fs, args); len(pos) > 0 {
		return fmt.Errorf("recalls takes no positional arguments; got %q", pos[0])
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	// The source filter uses the source's own id ownership rather than an id
	// prefix, so it works for plan chunks (repo#n/...) as well as file entries.
	var keep func(string) bool
	if *sourceName != "" {
		owner, err := namedSource(cfg, *sourceName)
		if err != nil {
			return err
		}
		keep = owner.Owns
	}
	counts, err := querylog.New(cfg.QueryLog).Recalls(keep)
	if err != nil {
		return err
	}
	if *limit > 0 && len(counts) > *limit {
		counts = counts[:*limit]
	}
	return output.Recalls(out, counts, *asJSON)
}

// namedSource resolves a source name to its built provider, for either location
// shape. It is the unrestricted counterpart to filesProvider: `recalls` filters
// by id ownership, which plan mirrors answer as well as file trees.
func namedSource(cfg *config.Config, name string) (source.Source, error) {
	providers, err := source.Build(cfg)
	if err != nil {
		return nil, err
	}
	for _, p := range providers {
		if p.Name() == name {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no configured source named %q", name)
}

func runSync(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	force := fs.Bool("force", false, "refresh every cached source regardless of freshness")
	fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	// Repository acquisition runs Git without a terminal, so an interrupt does
	// not reach it directly. Cancelling the context stops Git and gh before
	// their source is released.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Every source is attempted, so a failure in one provider, such as a
	// missing gh for issue mirrors, does not block the others.
	var failures []error
	synced := 0
	for _, sc := range cfg.Sources {
		if !sc.IsRepositoryFiles() && !sc.IsIssueMirror() {
			continue
		}
		if ctx.Err() != nil {
			return errors.Join(append(failures, errors.New("sync interrupted"))...)
		}
		synced++
		var outcome cache.Outcome
		var detail string
		var err error
		if sc.IsRepositoryFiles() {
			r := snapshot.Acquire(ctx, cfg.CacheDir, sc, *force, time.Now())
			for _, path := range r.Rejected {
				fmt.Fprintf(os.Stderr, "daim: source %q: skipped symlinked entry %q; symlinked Markdown entries are unsupported\n", r.Source, path)
			}
			outcome, err = r.Outcome, r.Err
			detail = fmt.Sprintf("%d files at %s", r.Files, shortCommit(r.Commit))
		} else {
			r := plansync.Sync(ctx, cfg.CacheDir, sc, *force, time.Now())
			outcome, err = r.Outcome, r.Err
			detail = fmt.Sprintf("%d issues", r.Issues)
		}
		switch outcome {
		case cache.Published:
			fmt.Fprintf(out, "synced %s (%s): %s\n", sc.Name, sc.Repo, detail)
		case cache.Unchanged:
			fmt.Fprintf(out, "synced %s (%s): unchanged, %s\n", sc.Name, sc.Repo, detail)
		case cache.Fresh:
			fmt.Fprintf(out, "fresh %s (%s): refreshed within the last hour; daim sync --force refreshes it\n", sc.Name, sc.Repo)
		case cache.Busy:
			fmt.Fprintf(out, "skipped %s (%s): another sync is refreshing it\n", sc.Name, sc.Repo)
		default:
			failures = append(failures, fmt.Errorf("sync %s: %w", sc.Name, err))
		}
	}
	if synced == 0 {
		fmt.Fprintln(out, "no cached sources configured")
	}
	return errors.Join(failures...)
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func runSources(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sources", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	asJSON := fs.Bool("json", false, "machine-readable output")
	fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	sources, err := source.Build(cfg)
	if err != nil {
		return err
	}
	summaries := make([]output.SourceSummary, 0, len(sources))
	anyUnavailable := false
	for i, s := range sources {
		sc := cfg.Sources[i]
		view := source.ViewOf(s)
		location := sc.Path
		if location == "" {
			location = sc.Glob
		}
		summary := output.SourceSummary{
			Name: sc.Name, Audience: sc.Audience, Role: sc.Role,
			Path: sc.Path, Glob: sc.Glob, Checkout: sc.Checkout, Subpath: sc.Subpath,
			Location: location, Repo: sc.Repo,
			Content: sc.Content, Backend: string(view.Backend), Editable: view.Editable(),
			ReadPath: view.ReadPath, Revision: view.Revision, WorkingTree: view.WorkingTree, RefreshedAt: view.RefreshedAt,
			CacheAgeSeconds: view.CacheAgeSeconds(time.Now()),
			Reviewed:        sc.EffectiveReviewed(), Catalogs: sc.Catalogs,
		}
		entries, err := s.Scan()
		if err != nil {
			summary.Status = source.AvailabilityStatus(err)
			summary.Error = err.Error()
			anyUnavailable = true
		} else {
			count := len(entries)
			summary.Status = "ready"
			summary.Count = &count
		}
		summaries = append(summaries, summary)
	}
	if err := output.Sources(out, summaries, *asJSON); err != nil {
		return err
	}
	if anyUnavailable {
		return fmt.Errorf("one or more sources are unavailable; follow the repair hint in each source's error")
	}
	return nil
}

func runList(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	asJSON := fs.Bool("json", false, "machine-readable output")
	pos := parseInterspersed(fs, args)
	if len(pos) != 1 {
		return fmt.Errorf("list requires exactly one source name")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	provider, _, err := filesProvider(cfg, pos[0])
	if err != nil {
		return err
	}
	// Mechanical enumeration, not recall: no ranking and no query-log write, so
	// listing leaves the analysis dataset untouched.
	entries, err := provider.Scan()
	if err != nil {
		return err
	}
	return output.Entries(out, entries, *asJSON)
}

// runLint validates one named source, or every configured source when no name
// is given. The no-argument sweep is the post-promotion "prove the store set is
// clean" invocation: an id moved between two bundles can dangle a reference held
// by any source, so proving the store clean means visiting all of them.
//
// A named source is accepted whatever its role or location shape. Bundles get every check;
// elsewhere id resolution is the only one that applies (see lint.Run), and that
// needs no filesystem location, so plan mirrors are in scope too.
func runLint(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("lint", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	asJSON := fs.Bool("json", false, "machine-readable output")
	pos := parseInterspersed(fs, args)
	if len(pos) > 1 {
		return fmt.Errorf("lint takes at most one source name; got %d (omit it to lint every source)", len(pos))
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	providers, err := source.Build(cfg)
	if err != nil {
		return err
	}
	targets, err := lintTargets(cfg, providers, pos)
	if err != nil {
		return err
	}
	findings, err := lint.Run(targets, providers, cfg)
	if err != nil {
		return err
	}
	if err := output.Lint(out, findings, *asJSON); err != nil {
		return err
	}
	// Findings are a write-side gate: report them on stdout, then exit non-zero
	// via a terse stderr summary so a skill can branch on the exit code.
	if len(findings) > 0 {
		if len(targets) == 1 {
			return fmt.Errorf("found %d issue(s) in source %q", len(findings), targets[0].Config.Name)
		}
		return fmt.Errorf("found %d issue(s) across %d source(s)", len(findings), len(targets))
	}
	return nil
}

// lintTargets resolves the requested source name to one target, or every
// configured source when no name was given, preserving config order.
func lintTargets(cfg *config.Config, providers []source.Source, pos []string) ([]lint.Target, error) {
	byName := map[string]source.Source{}
	for _, p := range providers {
		byName[p.Name()] = p
	}
	var targets []lint.Target
	for i := range cfg.Sources {
		sc := cfg.Sources[i]
		if len(pos) == 1 && sc.Name != pos[0] {
			continue
		}
		p, ok := byName[sc.Name]
		if !ok {
			return nil, fmt.Errorf("source %q did not build", sc.Name)
		}
		targets = append(targets, lint.Target{Provider: p, Config: sc})
	}
	if len(targets) == 0 {
		if len(pos) == 1 {
			return nil, fmt.Errorf("no configured source named %q", pos[0])
		}
		return nil, fmt.Errorf("no sources configured")
	}
	return targets, nil
}

// filesProvider resolves a source name to its built provider and config,
// restricted to file-tree sources. Plan mirrors are rejected: their chunks have no
// filesystem location, so `list` cannot enumerate them. Lint no longer goes
// through here, since its id-resolution check needs no location and so applies
// to every location shape; it still enumerates a file tree through the same provider
// Scan, so the two commands agree on which files are entries.
func filesProvider(cfg *config.Config, name string) (source.Source, config.Source, error) {
	var sc *config.Source
	for i := range cfg.Sources {
		if cfg.Sources[i].Name == name {
			sc = &cfg.Sources[i]
			break
		}
	}
	if sc == nil {
		return nil, config.Source{}, fmt.Errorf("no configured source named %q", name)
	}
	if sc.Path == "" && sc.Glob == "" && !sc.IsRepositoryFiles() {
		return nil, config.Source{}, fmt.Errorf("source %q has no filesystem location; list applies only to file-tree sources (plan chunks have no filesystem location)", name)
	}
	providers, err := source.Build(cfg)
	if err != nil {
		return nil, config.Source{}, err
	}
	for _, p := range providers {
		if p.Name() == name {
			return p, *sc, nil
		}
	}
	return nil, config.Source{}, fmt.Errorf("source %q did not build", name)
}

func runCatalog(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("catalog", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file path")
	check := fs.Bool("check", false, "report stale catalogs without writing")
	pos := parseInterspersed(fs, args)
	if len(pos) > 1 || (len(pos) == 0 && !*check) {
		return fmt.Errorf("catalog requires exactly one source name; only --check may omit it")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return checkAllCatalogs(cfg, out)
	}
	var selected *config.Source
	for i := range cfg.Sources {
		if cfg.Sources[i].Name == pos[0] {
			selected = &cfg.Sources[i]
			break
		}
	}
	if selected == nil {
		return fmt.Errorf("no configured source named %q", pos[0])
	}
	if selected.Catalogs != "generated" {
		return fmt.Errorf("source %q does not enable catalogs: generated", selected.Name)
	}
	// A check compares against the files on disk and writes nothing, so it can
	// audit a checkout whose catalogs carry uncommitted edits. Like lint, it
	// lists each stale catalog on stdout and exits non-zero through a terse
	// summary, so a caller can branch on the exit code.
	if *check {
		findings, err := catalog.Check(*selected)
		if err != nil {
			return err
		}
		for _, f := range findings {
			fmt.Fprintf(out, "%s: %s\n", f.IndexPath, f.Reason)
		}
		if len(findings) > 0 {
			return fmt.Errorf("%d catalog(s) out of date in source %q", len(findings), selected.Name)
		}
		fmt.Fprintf(out, "catalogs current in %s\n", selected.Name)
		return nil
	}
	result, err := catalog.Generate(*selected)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "cataloged %s: %d catalog(s), %d entries\n", selected.Name, result.Catalogs, result.Entries)
	// A created index.md is a new file in the bundle, which is the one outcome of a
	// run that is easy to miss when scanning a diff for changed tables.
	for _, path := range result.Created {
		fmt.Fprintf(out, "created %s\n", path)
	}
	return nil
}

// checkAllCatalogs runs the catalog check over every source with generated
// catalogs, the set a full `daim lint` checks, so one command answers whether any
// catalog in the deployment is out of date.
func checkAllCatalogs(cfg *config.Config, out io.Writer) error {
	checked, stale := 0, 0
	for _, src := range cfg.Sources {
		if src.Catalogs != "generated" {
			continue
		}
		checked++
		findings, err := catalog.Check(src)
		if err != nil {
			return fmt.Errorf("source %q: %w", src.Name, err)
		}
		for _, f := range findings {
			fmt.Fprintf(out, "%s: %s\n", f.IndexPath, f.Reason)
		}
		if len(findings) > 0 {
			stale += len(findings)
			continue
		}
		fmt.Fprintf(out, "catalogs current in %s\n", src.Name)
	}
	if checked == 0 {
		return fmt.Errorf("no configured source enables catalogs: generated")
	}
	if stale > 0 {
		return fmt.Errorf("%d catalog(s) out of date", stale)
	}
	return nil
}

// runInit scaffolds a new bundle directory from the built-in templates. It
// loads no config: the bundle being created is not a configured source yet, and
// making the command depend on a working config would put the chicken before
// the egg on a first run.
//
// One flag carries the whole shape decision. A bundle either carries the
// deployment's contract (the routing taxonomy and the format spec) at its root
// or defers to the bundle that does, and contract-bearing is the default because
// a deployment's first bundle must be one: scaffolding a skeleton there leaves
// the skills reading a contract nobody wrote, which is the gap init exists to
// close. Seeding a second copy in an established deployment is the milder
// mistake, and a visible one, since the created files are printed.
func runInit(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	deferContract := fs.Bool("defer-contract", false, "defer to the shared routing taxonomy and format spec; keep a local type vocabulary")
	pos := parseInterspersed(fs, args)
	if len(pos) != 1 {
		return fmt.Errorf("init requires exactly one bundle directory")
	}
	written, err := scaffold.Bundle(scaffold.Options{
		Dir:           config.ExpandHome(pos[0]),
		DeferContract: *deferContract,
		Generator:     generatorActor(),
		Date:          time.Now().Format(time.RFC3339),
	})
	for _, path := range written {
		fmt.Fprintf(out, "created %s\n", path)
	}
	if err != nil {
		return err
	}
	fmt.Fprint(out, "\nNext: add the bundle to your daim config as a files source with "+
		"role: bundle, then run daim lint on it. Everything written is yours to "+
		"edit; daim never syncs these files again.\n")
	return nil
}

// splitKeywords splits each positional argument on whitespace, so a quoted
// multi-word phrase (daim query "a b c") tokenizes identically to separate
// arguments (daim query a b c). Without this a quoted phrase reaches the query
// engine as one token that the AND pass can only satisfy as a contiguous
// substring, so a well-formed question silently returns zero hits. Exact-phrase
// matching, if ever wanted, gets explicit syntax rather than overloading shell
// quoting; the contiguous-phrase ranking boost is unaffected, since it rejoins
// the tokens when scoring.
func splitKeywords(args []string) []string {
	var out []string
	for _, a := range args {
		out = append(out, strings.Fields(a)...)
	}
	return out
}

// parseInterspersed parses flags that may appear before, after, or between
// positional arguments, which stdlib flag does not do on its own (it stops at
// the first positional). It returns the collected positional arguments: the
// query keywords, or the single source/id the other commands take, so a flag
// placed after the positional (e.g. `daim list <source> --json`) still binds.
func parseInterspersed(fs *flag.FlagSet, args []string) []string {
	var positional []string
	for len(args) > 0 {
		fs.Parse(args)
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	return positional
}

// resolveCaller reads the caller from the flag, then $DAIM_CALLER, defaulting
// to human. Attribution is explicit, never inferred; an unknown value is an
// error rather than a silent fallback.
func resolveCaller(flagVal string) (querylog.Caller, error) {
	v := flagVal
	if v == "" {
		v = os.Getenv("DAIM_CALLER")
	}
	return querylog.Normalize(v)
}

// appendLog writes one query-log event, warning on failure instead of silently
// dropping it (the log is the analysis dataset).
func appendLog(cfg *config.Config, e querylog.Event) {
	if err := querylog.New(cfg.QueryLog).Append(e); err != nil {
		fmt.Fprintf(os.Stderr, "daim: query log append failed: %v\n", err)
	}
}

// colorEnabled reports whether human output may carry ANSI styling. Two
// conditions, and both are about the destination rather than the content: the
// writer must be a terminal, and NO_COLOR must be unset (the convention treats
// any non-empty value as set). A redirected or piped run therefore emits the same
// plain bytes it always did, which is what keeps scripts, golden files, and the
// tests that capture a buffer unaffected. Agent callers use --json regardless,
// and that path is never styled.
//
// The terminal question is asked of the terminal driver, not inferred from the
// file mode: a mode check for a character device says yes to /dev/null and
// /dev/zero, which are character devices with no terminal behind them. Only the
// termios query golang.org/x/term wraps distinguishes them, and it is the reason
// for the dependency.
func colorEnabled(w io.Writer) bool {
	return colorAllowed() && isTerminal(w)
}

// colorAllowed reports whether the reader has asked to be spared styling. The
// NO_COLOR convention is "set and non-empty disables", so a variable exported
// empty (which is how a shell unsets one in practice) is not a request for plain
// bytes.
func colorAllowed() bool {
	v, set := os.LookupEnv("NO_COLOR")
	return !set || v == ""
}

// isTerminal reports whether the writer is a terminal. Anything that is not an
// *os.File cannot be one, and for the files the question goes to the terminal
// driver.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// idShortener returns a function that shortens an owner-qualified plan id
// (acme/notes#54/...) to its basename form (notes#54/...) when that basename is
// unambiguous among the configured plan repos. Ambiguous or non-plan ids are
// returned unchanged. Used for human display only.
func idShortener(cfg *config.Config) func(string) string {
	count := map[string]int{}
	for _, sc := range cfg.Sources {
		if sc.IsIssueMirror() {
			count[path.Base(sc.Repo)]++
		}
	}
	return func(id string) string {
		h := strings.IndexByte(id, '#')
		if h < 0 {
			return id
		}
		if strings.Contains(id[:h], ":") {
			return id
		}
		repo, rest := id[:h], id[h:]
		slash := strings.LastIndexByte(repo, '/')
		if slash < 0 {
			return id // already short
		}
		if base := repo[slash+1:]; count[base] == 1 {
			return base + rest
		}
		return id
	}
}
