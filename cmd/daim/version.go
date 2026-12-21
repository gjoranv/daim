package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
)

// Build metadata, injected at link time by the Makefile:
//
//	-ldflags "-X main.version=... -X main.commit=... -X main.buildDate=..."
//
// They are deliberately the override rather than the only source. A build made
// without the flags (a plain `go build`, or `go install` run straight from a
// checkout) still reports its commit, because buildMetadata falls back to the VCS
// stamp the toolchain embeds. That fallback is the point of the command: the
// question it answers is "does the binary on my PATH contain the fix", and a
// binary built the ordinary way must not answer "unknown".
var (
	version   string
	commit    string
	buildDate string
)

// buildMeta describes the running binary. Dirty records that the tree carried
// uncommitted changes at build time, which makes the commit alone an incomplete
// answer to what the binary contains.
type buildMeta struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	Dirty     bool   `json:"dirty,omitempty"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

// unknown is the placeholder for a field no source supplied. It is spelled out
// rather than left empty so the human output never shows a blank value that reads
// as a formatting bug.
const unknown = "unknown"

// buildMetadata resolves the binary's identity from the link-time variables,
// falling back per field to the toolchain's build stamp. readBuildInfo is a
// parameter so a test can supply a stamp instead of depending on how the test
// binary itself was built.
func buildMetadata(readBuildInfo func() (*debug.BuildInfo, bool)) buildMeta {
	meta := buildMeta{
		Version:   version,
		Commit:    commit,
		Date:      buildDate,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	if info, ok := readBuildInfo(); ok && info != nil {
		// A module version exists only for a binary built from a published
		// module; a checkout build reports the "(devel)" placeholder, which says
		// no more than the default does.
		if meta.Version == "" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			meta.Version = info.Main.Version
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if meta.Commit == "" {
					meta.Commit = s.Value
				}
			case "vcs.time":
				if meta.Date == "" {
					meta.Date = s.Value
				}
			case "vcs.modified":
				meta.Dirty = s.Value == "true"
			}
		}
		if meta.GoVersion == "" {
			meta.GoVersion = info.GoVersion
		}
	}
	if meta.Version == "" {
		meta.Version = "dev"
	}
	if meta.Commit == "" {
		meta.Commit = unknown
	}
	if meta.Date == "" {
		meta.Date = unknown
	}
	return meta
}

// generatorActor names this binary in the format spec's actor convention
// (`<producer>/<version>`), for the `generated.by` of content daim itself
// writes. Scaffolded content is daim's text until a deployment edits it, and
// saying so is more honest than attributing the seed to the operator.
func generatorActor() string {
	return "daim/" + buildMetadata(debug.ReadBuildInfo).Version
}

// runVersion reports the running binary's build. It loads no config and writes no
// query-log record: the command has to work when the config is missing or broken,
// since "which build am I on" is exactly the question asked while diagnosing a
// broken setup.
func runVersion(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if pos := parseInterspersed(fs, args); len(pos) > 0 {
		return fmt.Errorf("version takes no positional arguments; got %q", pos[0])
	}
	meta := buildMetadata(debug.ReadBuildInfo)
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(meta)
	}
	dirty := ""
	if meta.Dirty {
		dirty = " (dirty)"
	}
	fmt.Fprintf(out, "daim %s\n", meta.Version)
	fmt.Fprintf(out, "commit:   %s%s\n", meta.Commit, dirty)
	fmt.Fprintf(out, "built:    %s\n", meta.Date)
	fmt.Fprintf(out, "go:       %s %s\n", meta.GoVersion, meta.Platform)
	return nil
}
