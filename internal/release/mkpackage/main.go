// Command mkpackage writes the release archive and manifest for one built daim
// executable. The release workflow runs it once per platform:
//
//	go run ./internal/release/mkpackage -executable <binary> \
//	    -version v0.1.0 -commit <full sha> -out <dir>
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/gjoranv/daim/internal/release"
)

func main() {
	var opts release.Options
	flag.StringVar(&opts.Checkout, "checkout", ".", "daim checkout supplying skills and the configuration example")
	flag.StringVar(&opts.Executable, "executable", "", "built daim executable")
	flag.StringVar(&opts.Kind, "kind", "release", "build kind: release or development")
	flag.StringVar(&opts.Version, "version", "", "version passed to the linker as main.version")
	flag.StringVar(&opts.Commit, "commit", "", "full commit passed to the linker as main.commit")
	flag.StringVar(&opts.OutDir, "out", "", "directory for the archive and manifest")
	flag.Parse()
	if opts.Executable == "" || opts.Version == "" || opts.Commit == "" || opts.OutDir == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	result, err := release.Package(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkpackage:", err)
		os.Exit(1)
	}
	fmt.Printf("%s %s %s\n", result.Platform, result.Archive, result.Manifest)
}
