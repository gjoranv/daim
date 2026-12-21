package procgroup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// Command is one tool invocation. Label names it in errors, for example
// "git fetch".
type Command struct {
	Label   string
	Name    string
	Args    []string
	Env     []string
	Stdin   io.Reader
	Timeout time.Duration
}

// Run starts the command without a terminal, waits at most its timeout, and
// returns its standard output. Cancelling ctx or reaching the timeout kills
// the whole process group, and so does the tool's exit, so no descendant
// outlives Run, whether it still holds the tool's output or detached from it.
// A missing executable is
// reported as exec.ErrNotFound so callers can say how to install it; other
// failures name the label and the first diagnostic line the tool printed.
func Run(ctx context.Context, c Command) ([]byte, error) {
	deadline, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(deadline, c.Name, c.Args...)
	detach(cmd)
	cmd.WaitDelay = time.Second
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	// The group exists only for this command, so anything left in it is an
	// orphaned descendant of the tool.
	killGroup(cmd)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return nil, err
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s: interrupted", c.Label)
	case deadline.Err() == context.DeadlineExceeded:
		return nil, fmt.Errorf("%s: timed out after %s", c.Label, c.Timeout)
	case err != nil:
		return nil, fmt.Errorf("%s: %s", c.Label, firstLine(stderr.String(), err))
	}
	return out, nil
}

// firstLine keeps the leading diagnostic, which names the actual failure;
// later lines are usually generic advice, and warnings precede the error.
func firstLine(stderr string, err error) string {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "warning:") {
			return line
		}
	}
	return err.Error()
}
