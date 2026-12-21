// Package scaffold writes a new bundle directory from daim's built-in
// templates. The templates are seeds, not a synced dependency: `daim init`
// copies them once and never looks at them again, so a deployment edits its own
// copies freely.
//
// They carry no deployment specifics by construction. A cold reader gets a
// complete, self-standing contract to edit into their own, with no names, repos,
// or links belonging to anyone else's deployment.
package scaffold

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"text/template"
)

//go:embed templates
var templates embed.FS

// File names the scaffolding writes. IndexFile and LogFile are the OKF
// structural files. MetadataFile is daim-specific, so it keeps the local type
// vocabulary out of the strictly constrained root index frontmatter.
const (
	IndexFile    = "index.md"
	LogFile      = "log.md"
	MetadataFile = "daim.yaml"
	TaxonomyFile = "routing-taxonomy.md"
)

// Options describes one bundle to scaffold.
type Options struct {
	// Dir is the bundle root, created if it does not exist.
	Dir string
	// DeferContract selects the contract-deferring shape: it omits the shared
	// routing taxonomy and universal format spec, while retaining this bundle's
	// complete local type vocabulary. The default contract-bearing shape seeds
	// the shared documents too, which is what a deployment's first bundle needs.
	DeferContract bool
	// Generator is the actor recorded in `generated.by` on the seeded entry, in
	// the format spec's actor convention (`<producer>/<version>`).
	Generator string
	// Date is the RFC 3339 timestamp recorded in `generated.at`.
	Date string
}

// fields are the substitutions the templates take.
type fields struct {
	Name      string
	Generator string
	Date      string
}

// Bundle scaffolds the bundle described by opts and returns the files it wrote,
// in write order. It never writes over content that is already there, and it
// never writes outside the bundle directory. Both guarantees come from the open
// itself (O_CREATE|O_EXCL), not from the pre-flight check: a stat says what was
// true a moment ago, and it says it about a symlink's target rather than about
// the name in the bundle, so a dangling index.md symlink would otherwise pass
// the check and land the file wherever it pointed.
//
// The pre-flight check remains as the ordinary path, so the common refusal
// happens before anything is written rather than partway through.
func Bundle(opts Options) ([]string, error) {
	if opts.Dir == "" {
		return nil, fmt.Errorf("no bundle directory given")
	}
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("%s exists and is not a directory", dir)
	}

	// The H1 is the directory name, matching what `daim catalog` writes when it
	// creates an index.md itself, so a hand-made and a scaffolded bundle read the
	// same way.
	data := fields{Name: filepath.Base(dir), Generator: opts.Generator, Date: opts.Date}

	type target struct{ name, source string }
	targets := []target{
		{IndexFile, "templates/index-contract.md"},
		{MetadataFile, "templates/daim.yaml"},
		{LogFile, "templates/log.md"},
		{TaxonomyFile, "templates/routing-taxonomy.md"},
	}
	if opts.DeferContract {
		targets = []target{
			{IndexFile, "templates/index-skeleton.md"},
			{MetadataFile, "templates/daim.yaml"},
			{LogFile, "templates/log.md"},
		}
	}

	rendered := make([][]byte, len(targets))
	for i, t := range targets {
		path := filepath.Join(dir, t.name)
		// Lstat, not Stat: a symlink occupying the name is itself something the
		// bundle already has, whether or not it resolves to anything.
		if _, err := os.Lstat(path); err == nil {
			return nil, fmt.Errorf("%s already exists; init never overwrites bundle content", path)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		body, err := render(t.source, data)
		if err != nil {
			return nil, err
		}
		rendered[i] = body
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var written []string
	for i, t := range targets {
		path := filepath.Join(dir, t.name)
		if err := writeNew(path, rendered[i]); err != nil {
			return written, err
		}
		written = append(written, path)
	}
	return written, nil
}

// writeNew creates path and writes data to it, failing if anything already holds
// that name. O_EXCL is what makes the failure trustworthy: the kernel checks and
// creates in one step, so nothing can appear in the gap, and it refuses a symlink
// outright instead of following it somewhere else.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s already exists; init never overwrites bundle content", path)
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func render(source string, data fields) ([]byte, error) {
	raw, err := templates.ReadFile(source)
	if err != nil {
		return nil, err
	}
	// Missing substitutions are an error rather than an empty string: a template
	// silently rendering "generated by  on " would be committed before anyone
	// noticed.
	t, err := template.New(filepath.Base(source)).Option("missingkey=error").Parse(string(raw))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
