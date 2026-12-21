// Command mkformula renders the Homebrew formula for the release archives that
// were built, so the formula never refers to an archive that does not exist:
//
//	go run ./internal/release/mkformula -repository owner/name -version v0.1.0 -out daim.rb <archive>...
//
// The download policy comes from the formula section of the distribution's
// defaults.yaml, which this command embeds when it is built.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/internal/release"
)

func main() {
	repository := flag.String("repository", "", "GitHub owner/name of the repository publishing the release")
	version := flag.String("version", "", "release tag, such as v0.1.0")
	out := flag.String("out", "", "formula file to write")
	flag.Parse()
	if *repository == "" || *version == "" || *out == "" || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	archives, err := release.ReadArchives(*version, flag.Args())
	if err == nil {
		var formula []byte
		formula, err = release.RenderFormula(*repository, distribution.Embedded().Formula, *version, archives)
		if err == nil {
			err = os.WriteFile(*out, formula, 0644)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkformula:", err)
		os.Exit(1)
	}
}
