package main

import (
	"fmt"
	"io"
	"os"

	"github.com/gjoranv/daim/internal/setup"
)

func runQueryWithSetupHint(args []string, out, diagnostics io.Writer) error {
	if home, err := os.UserHomeDir(); err == nil {
		executable, _ := os.Executable()
		if hint := setup.Hint(home, executable); hint != "" {
			fmt.Fprintln(diagnostics, "daim:", hint)
		}
	}
	return runQueryWithDiagnostics(args, out, diagnostics)
}
