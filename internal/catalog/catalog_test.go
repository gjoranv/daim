package catalog

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func writeFile(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func bundleSource(root string, exclude ...string) config.Source {
	return config.Source{Name: "bundle", Audience: "team", Role: "bundle", Path: root, Exclude: exclude}
}

// generate runs Generate and fails on error, since most tests care about the file
// contents rather than the call.
func generate(t *testing.T, source config.Source) Result {
	t.Helper()
	result, err := Generate(source)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestGeneratePreservesProseAndReplacesEntryTable(t *testing.T) {
	root := t.TempDir()
	rootIndex := "# Bundle\n\n## Contents\n\n| Project | About |\n|---|---|\n| [x](x/) | Hand-written. |\n"
	writeFile(t, root, "index.md", rootIndex)
	writeFile(t, root, "x/index.md", "# x\n\nIntro prose.\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [stale.md](stale.md) | gotcha | stale |\n\n## Notes\n\nClosing prose.\n")
	writeFile(t, root, "x/b.md", "---\ntype: gotcha\ntitle: Beta title\ndescription: Has a | separator.\n---\nbody\n")
	writeFile(t, root, "x/a.md", "---\ntype: decision\ntitle: Alpha title\ndescription: First.\n---\nbody\n")
	writeFile(t, root, "x/README.md", "not an entry\n")

	source := bundleSource(root, "README.md")
	result := generate(t, source)
	if result.Catalogs != 2 || result.Entries != 2 {
		t.Errorf("result = %+v, want 2 catalogs (x and its root) / 2 entries", result)
	}
	got := read(t, root, "x/index.md")
	for _, want := range []string{"Intro prose.", "## Notes", "Closing prose.", "[Alpha title](a.md)", "[Beta title](b.md)", `Has a \| separator.`} {
		if !strings.Contains(got, want) {
			t.Errorf("generated index missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "stale.md") || strings.Contains(got, "README.md") {
		t.Errorf("generated index retained excluded/stale rows:\n%s", got)
	}
	if strings.Index(got, "a.md") > strings.Index(got, "b.md") {
		t.Errorf("rows are not sorted by filename:\n%s", got)
	}
	// The root has no entries of its own, so it gains only the subdirectory
	// listing, appended after its hand-written prose, which stays as it was.
	wantRoot := rootIndex + "\n## Subdirectories\n\n| Directory | About |\n|---|---|\n| [x](x/) | Intro prose. |\n"
	if rootAfter := read(t, root, "index.md"); rootAfter != wantRoot {
		t.Errorf("root index =\n%q\nwant\n%q", rootAfter, wantRoot)
	}

	before := got
	generate(t, source)
	if after := read(t, root, "x/index.md"); after != before {
		t.Errorf("second generation is not idempotent:\n%s", after)
	}
}

// Marker comments are retired. They are still recognized on the way in, so one run
// over a pre-heading-convention file cleans them out, and never written back.
func TestGenerateRemovesRetiredMarkers(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# x\n\n## Entries\n\nFraming prose.\n\n"+
		retiredStartMarker+"\n| Entry | Type | Summary |\n|---|---|---|\n| [gone.md](gone.md) | gotcha | gone |\n"+
		retiredEndMarker+"\n\n## Format\n\nSpec prose.\n")
	writeFile(t, root, "a.md", "---\ntype: decision\ntitle: Alpha\ndescription: First.\n---\nbody\n")

	source := bundleSource(root)
	generate(t, source)
	got := read(t, root, "index.md")
	for _, unwanted := range []string{retiredStartMarker, retiredEndMarker, "gone.md"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("one run should have cleaned %q:\n%s", unwanted, got)
		}
	}
	if !strings.Contains(got, "[Alpha](a.md)") {
		t.Errorf("fresh row missing:\n%s", got)
	}
	// Content outside the section survives; content inside it does not, which is
	// the accepted cost of the section being machine-owned.
	if !strings.Contains(got, "## Format") || !strings.Contains(got, "Spec prose.") {
		t.Errorf("content under another heading was clobbered:\n%s", got)
	}
	if strings.Contains(got, "Framing prose.") {
		t.Errorf("prose inside the owned section should be rewritten:\n%s", got)
	}
	if _, err := Check(source); err != nil {
		t.Fatal(err)
	}
	if findings, _ := Check(source); len(findings) != 0 {
		t.Errorf("a freshly generated bundle should be clean, got %+v", findings)
	}
}

// A marked block in a file that never had the heading is migrated in place, rather
// than leaving the old table behind and appending a second one.
func TestGenerateMigratesMarkersWithoutHeading(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# x\n\n## Listing\n\n"+
		retiredStartMarker+"\n| Entry | Type | Summary |\n|---|---|---|\n"+retiredEndMarker+"\n\n## After\n\nprose\n")
	writeFile(t, root, "a.md", "---\ntype: decision\ntitle: Alpha\ndescription: First.\n---\nbody\n")

	source := bundleSource(root)
	generate(t, source)
	got := read(t, root, "index.md")
	if strings.Count(got, "| Entry | Type | Summary |") != 1 {
		t.Errorf("want exactly one table, got:\n%s", got)
	}
	if strings.Contains(got, retiredStartMarker) {
		t.Errorf("markers should be gone:\n%s", got)
	}
	// The section replaced the marked region, so it sits where the table was.
	if strings.Index(got, "## Listing") > strings.Index(got, entriesHeading) {
		t.Errorf("section was not placed at the marked region:\n%s", got)
	}
	if !strings.Contains(got, "## After") {
		t.Errorf("trailing content lost:\n%s", got)
	}
	generate(t, source)
	if second := read(t, root, "index.md"); second != got {
		t.Errorf("migration is not idempotent:\n%s", second)
	}
}

// The section is created in an existing index.md that has none. This is the
// self-healing half of the decision: a directory added after the bundle adopted
// catalogs enters them on the next run with no hand editing.
func TestGenerateCreatesMissingSection(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\n## Contents\n\nprose\n")
	writeFile(t, root, "a.md", "---\ntype: gotcha\ntitle: Alpha\ndescription: First.\n---\nbody\n")

	source := bundleSource(root)
	result := generate(t, source)
	if result.Catalogs != 1 || result.Entries != 1 {
		t.Errorf("result = %+v, want the root counted as a catalog", result)
	}
	if len(result.Created) != 0 {
		t.Errorf("no file was created, got %v", result.Created)
	}
	got := read(t, root, "index.md")
	if !strings.Contains(got, entriesHeading) || !strings.Contains(got, "[Alpha](a.md)") {
		t.Errorf("section was not created:\n%s", got)
	}
	// Appended, so it cannot land in the middle of existing prose.
	if strings.Index(got, "## Contents") > strings.Index(got, entriesHeading) {
		t.Errorf("section should be appended after existing content:\n%s", got)
	}
	generate(t, source)
	if second := read(t, root, "index.md"); second != got {
		t.Errorf("creation is not idempotent:\n%s", second)
	}
}

// A directory holding entries and no index.md gets the file, with an H1 from the
// directory name.
func TestGenerateCreatesMissingIndexFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\n## Entries\n")
	writeFile(t, root, "gh-actions/a.md", "---\ntype: gotcha\ntitle: Alpha\ndescription: First.\n---\nbody\n")

	source := bundleSource(root)
	result := generate(t, source)
	created := filepath.Join(root, "gh-actions", "index.md")
	if len(result.Created) != 1 || !strings.HasSuffix(result.Created[0], filepath.Join("gh-actions", "index.md")) {
		t.Fatalf("Created = %v, want the new index.md reported", result.Created)
	}
	if _, err := os.Stat(created); err != nil {
		t.Fatalf("index.md was not created: %v", err)
	}
	got := read(t, root, "gh-actions/index.md")
	want := "# gh-actions\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [Alpha](a.md) | gotcha | First. |\n"
	if got != want {
		t.Errorf("created index.md =\n%q\nwant\n%q", got, want)
	}
	result = generate(t, source)
	if len(result.Created) != 0 {
		t.Errorf("second run should create nothing, got %v", result.Created)
	}
	if second := read(t, root, "gh-actions/index.md"); second != want {
		t.Errorf("creation is not idempotent:\n%s", second)
	}
}

// A directory that loses its last entry keeps its section, emptied. Without this
// the table would go on listing an entry that moved away.
func TestGenerateEmptiesCatalogOfEntrylessDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\n## Entries\n")
	writeFile(t, root, "x/index.md", "# x\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [moved.md](moved.md) | gotcha | moved away |\n")

	generate(t, bundleSource(root))
	got := read(t, root, "x/index.md")
	if strings.Contains(got, "moved.md") {
		t.Errorf("a stale row survived in an entry-less directory:\n%s", got)
	}
	if !strings.Contains(got, entriesHeading) {
		t.Errorf("the section itself should remain:\n%s", got)
	}
}

// A directory with neither entries nor a section is not a catalog and is left
// alone: generation does not seed catalogs into prose-only directories.
func TestGenerateIgnoresDirectoriesWithNoEntriesAndNoSection(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\n## Entries\n")
	prose := "# Prose only\n\nNo entries here.\n"
	writeFile(t, root, "prose/index.md", prose)
	writeFile(t, root, "prose/log.md", "structural, not an entry\n")

	result := generate(t, bundleSource(root))
	if result.Catalogs != 1 {
		t.Errorf("only the root is a catalog, got %+v", result)
	}
	if after := read(t, root, "prose/index.md"); after != prose {
		t.Errorf("prose-only directory was touched:\n%s", after)
	}
}

// Only headings of the same or higher level end the section; a deeper heading is
// inside it, and so inside what generation rewrites.
func TestSectionBoundaryIsHeadingLevel(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# x\n\n## Entries\n\n### Sub-heading inside the section\n\nclobbered\n\n# Top level\n\nkept\n")
	writeFile(t, root, "a.md", "---\ntype: gotcha\ntitle: Alpha\ndescription: First.\n---\nbody\n")

	generate(t, bundleSource(root))
	got := read(t, root, "index.md")
	if strings.Contains(got, "Sub-heading inside the section") || strings.Contains(got, "clobbered") {
		t.Errorf("a level-3 heading is inside the owned section:\n%s", got)
	}
	if !strings.Contains(got, "# Top level") || !strings.Contains(got, "kept") {
		t.Errorf("a level-1 heading ends the section:\n%s", got)
	}
}

// A fenced example that shows the convention must not be read as declaring a
// section, which is what the format-spec material the templates ship looks like.
func TestFencedExampleIsNotASection(t *testing.T) {
	root := t.TempDir()
	spec := "# Format spec\n\n## How catalogs work\n\n```markdown\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n```\n\nProse after the fence.\n"
	writeFile(t, root, "index.md", "# Bundle\n\n## Entries\n")
	writeFile(t, root, "spec/index.md", spec)

	result := generate(t, bundleSource(root))
	if after := read(t, root, "spec/index.md"); after != spec {
		t.Errorf("a fenced example was treated as a section:\n%s", after)
	}
	if result.Catalogs != 1 {
		t.Errorf("the fenced example is not a catalog, got %+v", result)
	}
}

// Check is lint's gate, so every state Generate would change has to surface as a
// finding; otherwise a clean lint would not mean index is a no-op.
func TestCheckReportsEveryStateGenerateWouldChange(t *testing.T) {
	root := t.TempDir()
	// Already in generated form, so the root is not itself one of the findings.
	writeFile(t, root, "index.md", "# Bundle\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n"+
		"| [nofile](nofile/) |  |\n| [nosection](nosection/) | prose |\n| [stale](stale/) |  |\n\n"+
		"## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n")
	writeFile(t, root, "stale/index.md", "# stale\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [gone.md](gone.md) | gotcha | gone |\n")
	writeFile(t, root, "stale/a.md", "---\ntype: gotcha\ntitle: Alpha\ndescription: d\n---\nbody\n")
	writeFile(t, root, "nosection/index.md", "# nosection\n\nprose\n")
	writeFile(t, root, "nosection/b.md", "---\ntype: gotcha\ntitle: Beta\ndescription: d\n---\nbody\n")
	writeFile(t, root, "nofile/c.md", "---\ntype: gotcha\ntitle: Gamma\ndescription: d\n---\nbody\n")

	source := bundleSource(root)
	findings, err := Check(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 3 {
		t.Fatalf("want a finding per changed state, got %+v", findings)
	}
	byDir := map[string]string{}
	for _, f := range findings {
		byDir[filepath.Base(filepath.Dir(f.IndexPath))] = f.Reason
	}
	for _, dir := range []string{"stale", "nosection", "nofile"} {
		if byDir[dir] == "" {
			t.Errorf("no finding for %s: %+v", dir, findings)
		}
	}
	if !strings.Contains(byDir["nofile"], "does not exist") {
		t.Errorf("a missing file should say so, got %q", byDir["nofile"])
	}

	// Generating clears every finding: Check and Generate share one plan, so a
	// clean lint means catalog would change nothing.
	generate(t, source)
	findings, err = Check(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Errorf("after generation Check should be clean, got %+v", findings)
	}
}

// Frontmatter in a bundle-root index.md is content outside the section, so it
// survives regeneration untouched.
func TestGeneratePreservesRootFrontmatter(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n\n## Entries\n")
	writeFile(t, root, "a.md", "---\ntype: gotcha\ntitle: Alpha\ndescription: d\n---\nbody\n")

	generate(t, bundleSource(root))
	got := read(t, root, "index.md")
	if !strings.HasPrefix(got, "---\nokf_version: \"0.2\"\n---\n") {
		t.Errorf("root frontmatter was disturbed:\n%s", got)
	}
	if !strings.Contains(got, "[Alpha](a.md)") {
		t.Errorf("table not generated:\n%s", got)
	}
}

// A setext heading ends the section as an ATX one does. Missing that form would put
// the heading and all its prose inside the owned region and delete them, which is
// content loss outside the section generation is allowed to touch.
func TestSetextHeadingEndsTheSection(t *testing.T) {
	for _, underline := range []string{"=====", "-----"} {
		t.Run(underline, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, "index.md", "# x\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n\nAfter\n"+underline+"\n\nImportant prose.\n")
			writeFile(t, root, "a.md", "---\ntype: gotcha\ntitle: A\ndescription: d\n---\nbody\n")

			source := bundleSource(root)
			generate(t, source)
			got := read(t, root, "index.md")
			for _, want := range []string{"After", underline, "Important prose."} {
				if !strings.Contains(got, want) {
					t.Errorf("setext heading section lost %q:\n%s", want, got)
				}
			}
			if !strings.Contains(got, "[A](a.md)") {
				t.Errorf("table not generated:\n%s", got)
			}
			generate(t, source)
			if second := read(t, root, "index.md"); second != got {
				t.Errorf("not idempotent:\n%s", second)
			}
		})
	}
}

// A table delimiter row is not a setext underline, so the generated table does not
// end its own section.
func TestTableDelimiterIsNotASetextUnderline(t *testing.T) {
	for _, line := range []string{"|---|---|---|", "| a |", "not a heading"} {
		if isSetextUnderline(line) {
			t.Errorf("isSetextUnderline(%q) = true", line)
		}
	}
	for _, line := range []string{"===", "---", "   ---  "} {
		if !isSetextUnderline(line) {
			t.Errorf("isSetextUnderline(%q) = false", line)
		}
	}
}

// The retired markers are skipped inside a fence for the same reason the heading is:
// a document that shows what the old format looked like must keep its example. Left
// unskipped, the section would be written inside the fence and a later run would
// append a second one.
func TestFencedMarkerExampleIsNotACatalog(t *testing.T) {
	root := t.TempDir()
	spec := "# spec\n\n## How catalogs used to be marked\n\n```markdown\n" + retiredStartMarker +
		"\n| Entry | Type | Summary |\n|---|---|---|\n" + retiredEndMarker + "\n```\n\nTrailing prose.\n"
	writeFile(t, root, "index.md", "# Bundle\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n")
	writeFile(t, root, "spec/index.md", spec)

	source := bundleSource(root)
	result := generate(t, source)
	if after := read(t, root, "spec/index.md"); after != spec {
		t.Errorf("a fenced marker example was rewritten:\n%s", after)
	}
	if result.Catalogs != 1 {
		t.Errorf("the fenced example is not a catalog, got %+v", result)
	}
}

// The same file with an entry in its directory: the section is appended outside the
// fence, the example survives, and a second run changes nothing.
func TestFencedMarkerExampleWithEntriesGainsRealSection(t *testing.T) {
	root := t.TempDir()
	spec := "# spec\n\n```markdown\n" + retiredStartMarker + "\n" + retiredEndMarker + "\n```\n\nTrailing prose.\n"
	writeFile(t, root, "index.md", spec)
	writeFile(t, root, "a.md", "---\ntype: gotcha\ntitle: A\ndescription: d\n---\nbody\n")

	source := bundleSource(root)
	generate(t, source)
	first := read(t, root, "index.md")
	if !strings.Contains(first, retiredStartMarker) {
		t.Errorf("the fenced example should survive:\n%s", first)
	}
	if strings.Count(first, entriesHeading) != 1 || !strings.Contains(first, "[A](a.md)") {
		t.Errorf("want exactly one real section appended:\n%s", first)
	}
	generate(t, source)
	if second := read(t, root, "index.md"); second != first {
		t.Errorf("not idempotent:\n%s", second)
	}
}

// A fence is closed only by a run at least as long as its opener, so a
// four-backtick fence holds a three-backtick example. That is how a whole index.md
// gets documented inside an index.md, which is the shape the bundle templates take.
// Matching on the delimiter character alone ended the outer fence at the inner one,
// exposing the example's `## Entries` as a live section: generation then wrote a row
// into the example and deleted the closing fences and everything after them.
func TestNestedFenceOfDifferentLengthStaysFenced(t *testing.T) {
	root := t.TempDir()
	example := "````markdown\nHere is a whole index.md:\n\n```markdown\n# dirname\n\n## Entries\n\n" +
		"| Entry | Type | Summary |\n|---|---|---|\n```\n````"
	writeFile(t, root, "index.md", "# spec\n\n## How to write an index\n\n"+example+"\n\nTrailing prose.\n")
	writeFile(t, root, "a.md", "---\ntype: gotcha\ntitle: A\ndescription: d\n---\nbody\n")

	source := bundleSource(root)
	generate(t, source)
	got := read(t, root, "index.md")
	if !strings.Contains(got, example) {
		t.Fatalf("the fenced example was altered:\n%s", got)
	}
	if !strings.Contains(got, "Trailing prose.") {
		t.Errorf("content after the fence was deleted:\n%s", got)
	}
	// The directory does hold an entry, so a real section is appended after the
	// example rather than written into it.
	if strings.Count(got, "[A](a.md)") != 1 {
		t.Errorf("want exactly one real row, outside the example:\n%s", got)
	}
	if strings.Index(got, "Trailing prose.") > strings.LastIndex(got, entriesHeading) {
		t.Errorf("the real section should follow the example:\n%s", got)
	}
	generate(t, source)
	if second := read(t, root, "index.md"); second != got {
		t.Errorf("not idempotent:\n%s", second)
	}
}

// Every level from the root down to an entry gets an index that lists the next
// level, so the root reaches every entry. An intermediate directory with no
// entries of its own gets only the listing, not an empty entry table.
func TestGenerateListsSubdirectoriesDownToEveryEntry(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\n## Entries\n")
	writeFile(t, root, "a/b/x.md", "---\ntype: gotcha\ntitle: X\ndescription: d\n---\nbody\n")
	writeFile(t, root, "prose/index.md", "# prose\n\nNo entries below.\n")

	source := bundleSource(root)
	result := generate(t, source)
	if len(result.Created) != 2 {
		t.Errorf("want a/index.md and a/b/index.md created, got %v", result.Created)
	}
	wantRoot := "# Bundle\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n| [a](a/) |  |\n\n" +
		"## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n"
	if got := read(t, root, "index.md"); got != wantRoot {
		t.Errorf("root index =\n%q\nwant\n%q", got, wantRoot)
	}
	wantA := "# a\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n| [b](b/) |  |\n"
	if got := read(t, root, "a/index.md"); got != wantA {
		t.Errorf("a/index.md =\n%q\nwant\n%q", got, wantA)
	}
	if got := read(t, root, "a/b/index.md"); strings.Contains(got, subdirsHeading) || !strings.Contains(got, "[X](x.md)") {
		t.Errorf("a leaf directory lists its entries and no subdirectories:\n%s", got)
	}
	assertNoOpAndClean(t, source)
}

// A listing created in a file that has an entry table goes before it, and its
// descriptions come from each child's own index.md.
func TestGenerateInsertsListingBeforeEntries(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\nIntro.\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n\n## Format\n\nSpec.\n")
	writeFile(t, root, "x/index.md", "# x\n\nWhat x holds,\nacross two lines | with a pipe.\n\nSecond paragraph.\n")
	writeFile(t, root, "x/a.md", "---\ntype: gotcha\ntitle: A\ndescription: d\n---\nbody\n")

	source := bundleSource(root)
	generate(t, source)
	want := "# Bundle\n\nIntro.\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n" +
		"| [x](x/) | What x holds, across two lines \\| with a pipe. |\n\n" +
		"## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n\n## Format\n\nSpec.\n"
	if got := read(t, root, "index.md"); got != want {
		t.Errorf("root index =\n%q\nwant\n%q", got, want)
	}
	assertNoOpAndClean(t, source)
}

// A listing whose last subdirectory moves away is removed rather than left empty,
// and the text around it closes up.
func TestGenerateRemovesListingWithoutSubdirectories(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n\nIntro.\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n| [gone](gone/) | Moved. |\n\n## Notes\n\nKept.\n")

	source := bundleSource(root)
	generate(t, source)
	want := "# Bundle\n\nIntro.\n\n## Notes\n\nKept.\n"
	if got := read(t, root, "index.md"); got != want {
		t.Errorf("root index =\n%q\nwant\n%q", got, want)
	}
	assertNoOpAndClean(t, source)
}

// Titles and descriptions are plain text, so the two characters a table would
// lose are escaped and every other character stays as written, for agents that
// read and search index.md raw. A subdirectory's description is markdown already,
// so only a pipe is escaped there.
func TestGenerateEscapesOnlyWhatATableLoses(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.md", "# Bundle\n")
	writeFile(t, root, "x/index.md", "# x\n\nUses `a\\_b` | c.\n")
	writeFile(t, root, "x/a.md", "---\ntype: gotcha\ntitle: 'Omitting <test/> keeps acme-* and tofu_wrapper'\n"+
		"description: 'Matches C:\\path and a | b.'\n---\nbody\n")

	source := bundleSource(root)
	generate(t, source)
	row := "| [Omitting <test/> keeps acme-* and tofu_wrapper](a.md) | gotcha | Matches C:\\\\path and a \\| b. |"
	if got := read(t, root, "x/index.md"); !strings.Contains(got, row) {
		t.Errorf("x/index.md lacks %q:\n%s", row, got)
	}
	listing := "| [x](x/) | Uses `a\\_b` \\| c. |"
	if got := read(t, root, "index.md"); !strings.Contains(got, listing) {
		t.Errorf("root index lacks %q:\n%s", listing, got)
	}
	assertNoOpAndClean(t, source)
}

func TestDescribeReadsTheFirstParagraphUnderTheTitle(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"atx title", "# x\n\nAbout x.\n\n## Entries\n", "About x."},
		{"setext title", "x\n=\n\nAbout x.\n", "About x."},
		{"joined lines", "# x\nFirst line,\nsecond line.\n", "First line, second line."},
		{"heading first", "# x\n\n## Entries\n\n| Entry |\n", ""},
		{"deeper heading first", "# x\n\n### Notes\n\nNot it.\n", ""},
		{"table first", "# x\n\n| a | b |\n", ""},
		{"fence first", "# x\n\n```\ncode\n```\n", ""},
		{"retired marker first", "# x\n\n<!-- daim:catalog:start -->\n", ""},
		{"no title", "About x.\n", ""},
		{"no file", "", ""},
	} {
		if got := describe(tc.text); got != tc.want {
			t.Errorf("%s: describe = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// assertNoOpAndClean checks that a second run changes nothing and that Check
// agrees, the two properties lint's catalog gate rests on.
func assertNoOpAndClean(t *testing.T, source config.Source) {
	t.Helper()
	findings, err := Check(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Errorf("Check after generation should be clean, got %+v", findings)
	}
	before := snapshot(t, source.Path)
	generate(t, source)
	if after := snapshot(t, source.Path); !maps.Equal(before, after) {
		t.Errorf("second generation is not a no-op:\nbefore %v\nafter  %v", before, after)
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
