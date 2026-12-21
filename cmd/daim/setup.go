package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/payload"
	"github.com/gjoranv/daim/internal/setup"
)

// setupProfile supplies the organization defaults that setup offers. It is the
// profile built into the binary; tests replace it with fictional profiles.
var setupProfile = func() distribution.Setup { return distribution.Embedded().Setup }

func runSetup(args []string, in io.Reader, out io.Writer) error {
	file, ok := in.(*os.File)
	return runSetupWithTerminal(args, in, out, ok && isTerminal(file))
}

func runSetupWithTerminal(args []string, in io.Reader, out io.Writer, terminal bool) error {
	input := bufio.NewReader(in)
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintln(out, "Usage: daim setup [flags]")
		fmt.Fprintln(out, "Discovery checks common development directories and non-hidden home children whose names contain git, ignoring case.")
		fmt.Fprintln(out, "Initial terminal setup can ask for missing checkout locations; Enter uses a cache.")
		fmt.Fprintln(out, "Location questions are skipped for --preview, --yes, piped input, removal, recovery, existing configuration, and missing Git.")
		fs.PrintDefaults()
	}
	prefix := fs.String("package", "", "package prefix; use Homebrew's stable opt path")
	checkout := fs.String("checkout", "", "development checkout with live skills; alternative to --package")
	remove := fs.Bool("remove", false, "remove only recorded links with matching targets")
	preview := fs.Bool("preview", false, "show changes without writing personal files or prompting")
	yes := fs.Bool("yes", false, "skip checkout questions and confirm removal, cleanup, or authorized migration")
	migrate := fs.Bool("migrate", false, "back up selected conflicting user skills before activation")
	configPath := fs.String("config", "", "recall config path; create only when absent, preserve on removal")
	var searchRoots []string
	bindings := map[string]string{}
	profile := setupProfile()
	checkoutNames := profile.CheckoutNames()
	bindingExamples := make([]string, len(checkoutNames))
	for i, name := range checkoutNames {
		bindingExamples[i] = name + "=PATH"
	}
	bindingSyntax := strings.Join(bindingExamples, " or ")
	bindingHelp := "bind " + bindingSyntax + " for absent configuration; repeatable"
	if len(checkoutNames) == 0 {
		bindingSyntax = "no binding; this distribution has no default sources"
		bindingHelp = "bind a default source's checkout; this distribution has no default sources"
	}
	fs.Func("search-root", "search PATH two directory levels, at most 512 directories; home and its ancestors are excluded; repeatable", func(value string) error {
		if value == "" {
			return fmt.Errorf("search root must not be empty")
		}
		searchRoots = append(searchRoots, value)
		return nil
	})
	fs.Func("bind-checkout", bindingHelp, func(value string) error {
		name, path, ok := strings.Cut(value, "=")
		if !ok || path == "" || !slices.Contains(checkoutNames, name) {
			return fmt.Errorf("use %s", bindingSyntax)
		}
		if _, exists := bindings[name]; exists {
			return fmt.Errorf("checkout %q was bound more than once", name)
		}
		bindings[name] = path
		return nil
	})
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("setup takes flags only, not positional arguments")
	}
	if *preview && *yes {
		return fmt.Errorf("--preview and --yes cannot be combined")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return err
	}
	if *prefix != "" {
		*prefix, err = filepath.Abs(config.ExpandHome(*prefix))
		if err != nil {
			return err
		}
	}
	if *checkout != "" {
		*checkout, err = filepath.Abs(config.ExpandHome(*checkout))
		if err != nil {
			return err
		}
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if *configPath == "" {
		*configPath = os.Getenv("DAIM_CONFIG")
	}
	if *configPath == "" {
		*configPath = config.DefaultPath
	}
	// Keep home expansion identical to config.Load.
	*configPath = absoluteSetupPath(config.ExpandHome(*configPath), home, cwd)
	for i, root := range searchRoots {
		searchRoots[i] = absoluteSetupPath(root, home, cwd)
	}
	for name, root := range bindings {
		bindings[name] = absoluteSetupPath(root, home, cwd)
	}
	meta := buildMetadata(debug.ReadBuildInfo)
	plan, err := setup.Preview(setup.Options{Home: home, Prefix: *prefix, Checkout: *checkout, Executable: executable, WorkingDir: cwd,
		ConfigPath: *configPath, SearchRoots: searchRoots, Bindings: bindings,
		Identity: payload.Identity{Version: meta.Version, Commit: meta.Commit, Dirty: meta.Dirty},
		Remove:   *remove, Migrate: *migrate, Profile: profile})
	if err != nil {
		return err
	}
	if terminal && !*preview && !*yes && len(plan.Problems) == 0 {
		plan, err = askCheckoutLocations(plan, input, out, home, cwd)
		if err != nil {
			return err
		}
	}
	plan.Print(out)
	if len(plan.Problems) != 0 {
		return fmt.Errorf("setup blocked by conflicts; no changes applied")
	}
	if *preview {
		return nil
	}
	if plan.RequiresConfirmation() && !*yes {
		if !terminal {
			return fmt.Errorf("this operation requires confirmation or --yes; use --preview to inspect it")
		}
		confirmed, err := confirmSetup(input, out)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(out, "Setup cancelled; no changes applied.")
			return nil
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := plan.ApplyContext(ctx, out); err != nil {
		plan.PrintCompletion(out)
		return err
	}
	plan.PrintCompletion(out)
	return nil
}

func askCheckoutLocations(plan *setup.Plan, input *bufio.Reader, out io.Writer, home, cwd string) (*setup.Plan, error) {
	if len(plan.MissingCheckoutSources()) != 0 {
		fmt.Fprintln(out, plan.CheckoutSearchSummary())
	}
	for _, sc := range plan.MissingCheckoutSources() {
		for slices.ContainsFunc(plan.MissingCheckoutSources(), func(current config.Source) bool { return current.Name == sc.Name }) {
			fmt.Fprintf(out, "No local checkout for %s (%s). Checkout or search directory [Enter uses a cache]: ", sc.Name, sc.Repo)
			answer, err := input.ReadString('\n')
			if err != nil {
				return nil, fmt.Errorf("checkout location input ended or was interrupted: %w; no changes applied; run setup again or use --yes to keep cached proposals", err)
			}
			location, err := checkoutLocationPath(answer)
			if err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			if location == "" {
				break
			}
			next, err := plan.SearchCheckoutLocation(sc.Name, absoluteSetupPath(location, home, cwd))
			if err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			plan = next
		}
	}
	return plan, nil
}

// checkoutLocationPath accepts terminal-pasted quoting and backslash escapes
// without executing shell substitutions or expanding environment variables.
func checkoutLocationPath(answer string) (string, error) {
	answer = strings.TrimSuffix(strings.TrimSuffix(answer, "\n"), "\r")
	var path strings.Builder
	var quote rune
	escaped := false
	end := 0
	for _, char := range answer {
		literal := escaped || quote != 0
		switch {
		case escaped:
			escaped = false
		case quote == '\'':
			if char == quote {
				quote = 0
				continue
			}
		case char == '\\':
			escaped = true
			continue
		case char == '\'' || char == '"':
			if quote == 0 {
				quote = char
				continue
			} else if quote == char {
				quote = 0
				continue
			}
		}
		if !literal && unicode.IsSpace(char) && path.Len() == 0 {
			continue
		}
		path.WriteRune(char)
		// Preserve trailing whitespace only when it was quoted or escaped.
		if literal || !unicode.IsSpace(char) {
			end = path.Len()
		}
	}
	if quote != 0 || escaped {
		return "", fmt.Errorf("unfinished quoted or escaped checkout path; finish the path or press Enter to use a cache")
	}
	return path.String()[:end], nil
}

// Expand relative paths without removing parent components before the
// filesystem resolves symlinks. Join and Abs would clean those components.
func absoluteSetupPath(path, home, cwd string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		path = home + path[1:]
	}
	if !filepath.IsAbs(path) {
		path = cwd + string(filepath.Separator) + path
	}
	return path
}

func confirmSetup(in io.Reader, out io.Writer) (bool, error) {
	fmt.Fprint(out, "Apply these changes? [y/N] ")
	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes", nil
}
