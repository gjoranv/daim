package scaffold

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// scaffoldInto scaffolds one bundle into a fresh temp directory named dirName
// and returns the root plus the file contents keyed by base name.
func scaffoldInto(t *testing.T, dirName string, deferContract bool) (string, map[string]string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), dirName)
	written, err := Bundle(Options{
		Dir:           root,
		DeferContract: deferContract,
		Generator:     "daim/v1.2.3",
		Date:          "2026-08-02T03:04:05Z",
	})
	if err != nil {
		t.Fatalf("Bundle: %v", err)
	}
	files := map[string]string{}
	for _, p := range written {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(p)] = string(data)
	}
	return root, files
}

// TestBundleShapes pins the one axis: a contract-bearing bundle seeds the shared
// routing taxonomy and format spec, while a contract-deferring one omits those
// documents but retains its own machine-readable type vocabulary.
func TestBundleShapes(t *testing.T) {
	_, bearing := scaffoldInto(t, "team-bundle", false)
	if len(bearing) != 4 {
		t.Errorf("contract-bearing files = %v, want daim.yaml, index.md, log.md, routing-taxonomy.md", keys(bearing))
	}
	if _, ok := bearing[TaxonomyFile]; !ok {
		t.Error("contract-bearing bundle must seed the routing taxonomy")
	}
	if !strings.Contains(bearing[IndexFile], "### Entry types") {
		t.Error("contract-bearing root index must carry the format spec")
	}
	// The format spec owns the common-bundle publishing rules, and the
	// taxonomy's direct-capture rule points there instead of restating them.
	if !strings.Contains(bearing[IndexFile], "### Publishing to a common bundle") {
		t.Error("contract-bearing root index must carry the common-bundle publishing rules")
	}
	if !strings.Contains(bearing[TaxonomyFile], "**Direct common capture.**") ||
		!strings.Contains(bearing[TaxonomyFile], "(index.md#publishing-to-a-common-bundle)") {
		t.Error("seeded routing taxonomy must keep its direct-capture rule and point to the publishing rules")
	}

	_, deferring := scaffoldInto(t, "my-bundle", true)
	if len(deferring) != 3 {
		t.Errorf("contract-deferring files = %v, want daim.yaml, index.md, and log.md only", keys(deferring))
	}
	if _, ok := deferring[TaxonomyFile]; ok {
		t.Error("a contract-deferring bundle must not seed a second taxonomy copy")
	}
	if strings.Contains(deferring[IndexFile], "### Entry types") {
		t.Error("a contract-deferring bundle must not seed a second format spec")
	}
	if !strings.Contains(deferring[IndexFile], "contract-deferring") {
		t.Error("the skeleton index should say it defers, so a reader knows where to look")
	}
}

// TestBundleSubstitutions checks that every placeholder is filled: the H1 takes
// the directory name (as a daim-created index.md would), and the seeded entry
// records who generated it and when.
func TestBundleSubstitutions(t *testing.T) {
	for _, deferContract := range []bool{false, true} {
		_, files := scaffoldInto(t, "widget-memory", deferContract)
		for name, body := range files {
			if strings.Contains(body, "{{") {
				t.Errorf("%s has an unrendered placeholder:\n%s", name, body)
			}
		}
		if !strings.HasPrefix(files[IndexFile], "---\nokf_version: \"0.2\"\n---\n") || !strings.Contains(files[IndexFile], "---\n\n# widget-memory\n") {
			t.Errorf("index.md head = %q, want strict OKF frontmatter and a directory-named H1", head(files[IndexFile]))
		}
		if !strings.Contains(files[MetadataFile], "entry_types:\n") {
			t.Errorf("daim.yaml = %q, want the local type vocabulary", files[MetadataFile])
		}
	}
	_, files := scaffoldInto(t, "widget-memory", false)
	taxonomy := files[TaxonomyFile]
	if !strings.Contains(taxonomy, "by: daim/v1.2.3") || !strings.Contains(taxonomy, "at: 2026-08-02T03:04:05Z") {
		t.Errorf("seeded entry provenance missing:\n%s", head(taxonomy))
	}
}

// TestBundleRefusesToOverwrite pins the safety rule: an existing bundle file
// stops the whole run, so init can never half-write over someone's content.
func TestBundleRefusesToOverwrite(t *testing.T) {
	root := filepath.Join(t.TempDir(), "bundle")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, LogFile)
	if err := os.WriteFile(existing, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	written, err := Bundle(Options{Dir: root, Generator: "daim/dev", Date: "2026-08-02T03:04:05Z"})
	if err == nil {
		t.Fatal("scaffolding over an existing bundle file should fail")
	}
	if !strings.Contains(err.Error(), existing) {
		t.Errorf("error = %q, want it to name the conflicting file", err)
	}
	if len(written) != 0 {
		t.Errorf("wrote %v; a refused run must write nothing", written)
	}
	// The index.md listed before the conflicting log.md must not have landed.
	if _, err := os.Stat(filepath.Join(root, IndexFile)); !os.IsNotExist(err) {
		t.Error("a refused run left a half-scaffolded bundle behind")
	}
	if data, _ := os.ReadFile(existing); string(data) != "mine\n" {
		t.Errorf("existing file was modified: %q", data)
	}
}

// TestBundleRefusesSymlinkedTarget pins the write path against a name in the
// bundle that is a symlink pointing elsewhere. Following it would write the
// bundle's content outside the bundle, and a dangling one looks absent to any
// check that resolves the link, so refusal has to come from the open itself.
func TestBundleRefusesSymlinkedTarget(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "bundle")
	outside := filepath.Join(base, "outside", "victim.md")
	if err := os.MkdirAll(filepath.Join(base, "outside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, IndexFile)
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	written, err := Bundle(Options{Dir: root, Generator: "daim/dev", Date: "2026-08-02T03:04:05Z"})
	if err == nil {
		t.Fatal("a symlinked bundle file should stop the run, not be followed")
	}
	if len(written) != 0 {
		t.Errorf("wrote %v; the run should have refused before writing", written)
	}
	if _, err := os.Lstat(outside); !os.IsNotExist(err) {
		t.Errorf("%s was created outside the bundle", outside)
	}
}

// deploymentSpecifics are strings that would mean a template leaked something
// from the deployment it was generalized from. The templates are read by
// adopters with no connection to it, so a name, repo, or path from someone
// else's deployment is a defect, not a cosmetic issue.
// `CLAUDE.md` and `AGENTS.md` are deliberately absent from the list: they name a
// convention any deployment meets, not one deployment's files.
var deploymentSpecifics = []string{
	"gjoranv", "vespa", "daim-common", "ai-memory", "design-ai-memory",
	"human:gv", "~/git/", "/users/",
}

func TestTemplatesCarryNoDeploymentSpecifics(t *testing.T) {
	for _, deferContract := range []bool{false, true} {
		_, files := scaffoldInto(t, "bundle", deferContract)
		for name, body := range files {
			lower := strings.ToLower(body)
			for _, bad := range deploymentSpecifics {
				if strings.Contains(lower, bad) {
					t.Errorf("%s mentions %q, which belongs to one deployment, not the template", name, bad)
				}
			}
		}
	}
}

func TestSeededBundlesDeclareEntryTypes(t *testing.T) {
	for _, deferContract := range []bool{false, true} {
		_, files := scaffoldInto(t, "bundle", deferContract)
		for _, entryType := range []string{"decision", "gotcha", "module-behavior", "failed-approach", "pointer", "process", "reference"} {
			if !strings.Contains(files[MetadataFile], "  - "+entryType+"\n") {
				t.Errorf("seeded metadata is missing type %q:\n%s", entryType, files[MetadataFile])
			}
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func head(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
