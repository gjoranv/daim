package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	typ := fs.String("type", "", "")
	incl := fs.Bool("include-prefs", false, "")
	got := parseInterspersed(fs, []string{"foo", "--type", "decision", "bar", "--include-prefs"})
	if !*incl {
		t.Error("--include-prefs after keywords was not parsed")
	}
	if *typ != "decision" {
		t.Errorf("--type = %q, want decision", *typ)
	}
	if !reflect.DeepEqual(got, []string{"foo", "bar"}) {
		t.Errorf("keywords = %v, want [foo bar]", got)
	}
}

func TestRemovedIndexCommandIsUnknown(t *testing.T) {
	cmd := exec.Command("go", "run", ".", "index")
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("daim index should be unknown")
	}
	if !strings.Contains(string(output), `unknown command "index"`) {
		t.Errorf("old command output = %q", output)
	}
}

func TestSplitKeywords(t *testing.T) {
	// A quoted multi-word phrase tokenizes identically to separate arguments, so
	// `daim query "a b c"` equals `daim query a b c`. Extra internal whitespace
	// collapses (strings.Fields), and already-split args pass through unchanged.
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"quoted phrase splits", []string{"a b c"}, []string{"a", "b", "c"}},
		{"already separate", []string{"a", "b", "c"}, []string{"a", "b", "c"}},
		{"mixed and extra spaces", []string{"a b", "c"}, []string{"a", "b", "c"}},
		{"tabs and runs collapse", []string{"a  b\tc"}, []string{"a", "b", "c"}},
		{"empty stays empty", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := splitKeywords(c.in); !reflect.DeepEqual(got, c.want) {
				t.Errorf("splitKeywords(%v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestSplitKeywordsWithInterspersedFlags(t *testing.T) {
	// The flag-parsing quirk: stdlib flag stops at the first positional, so
	// parseInterspersed re-parses to collect flags after keywords. A quoted phrase
	// must still split into separate tokens, and a flag placed after it must still
	// bind, so `daim query "a b c" --type decision` works.
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	typ := fs.String("type", "", "")
	incl := fs.Bool("include-prefs", false, "")
	got := splitKeywords(parseInterspersed(fs, []string{"a b c", "--type", "decision", "d e", "--include-prefs"}))
	if !*incl {
		t.Error("--include-prefs after a quoted phrase was not parsed")
	}
	if *typ != "decision" {
		t.Errorf("--type = %q, want decision", *typ)
	}
	if want := []string{"a", "b", "c", "d", "e"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keywords = %v, want %v", got, want)
	}
}

func planCfg(repos ...string) *config.Config {
	c := &config.Config{}
	for i, r := range repos {
		c.Sources = append(c.Sources, config.Source{
			Name: fmt.Sprintf("p%d", i), Repo: r,
		})
	}
	return c
}

func TestIDShortener(t *testing.T) {
	// Unambiguous basename -> shortened.
	if got := idShortener(planCfg("acme/notes"))("acme/notes#54/body"); got != "notes#54/body" {
		t.Errorf("unambiguous shorten = %q, want notes#54/body", got)
	}
	// Ambiguous basename -> left canonical.
	if got := idShortener(planCfg("acme/notes", "other/notes"))("acme/notes#54/body"); got != "acme/notes#54/body" {
		t.Errorf("ambiguous shorten = %q, want unchanged", got)
	}
	// Non-plan / already-short id -> unchanged.
	if got := idShortener(planCfg("acme/notes"))("inbox:widget/x.md"); got != "inbox:widget/x.md" {
		t.Errorf("non-plan id changed: %q", got)
	}
}

// Styling is a property of the destination: it needs a terminal and an unset
// NO_COLOR. The character devices are the cases a file-mode check gets wrong, so
// they are the ones pinned here; /dev/null and /dev/zero are character devices with
// no terminal behind them, and must not be styled.
func TestColorEnabledNeedsATerminal(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	for _, path := range []string{os.DevNull, "/dev/zero"} {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Logf("%s unavailable: %v", path, err)
			continue
		}
		if colorEnabled(f) {
			t.Errorf("%s is a character device but not a terminal; it must not be styled", path)
		}
		f.Close()
	}

	// An in-memory writer stands for a pipe: not a file at all.
	if colorEnabled(&bytes.Buffer{}) {
		t.Error("a non-file writer is not a terminal")
	}
	// A redirected run writes to a regular file.
	reg, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if colorEnabled(reg) {
		t.Error("a regular file is not a terminal")
	}

	// The positive case needs a real terminal, which a test process only has when it
	// was started from one. Where there is none this is silent, and the styled
	// rendering itself is covered in the output package via HitOptions{Color: true}.
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		t.Logf("no controlling terminal; skipping the styled case: %v", err)
		return
	}
	defer tty.Close()
	if !colorEnabled(tty) {
		t.Error("a controlling terminal with NO_COLOR unset should be styled")
	}
	t.Setenv("NO_COLOR", "1")
	if colorEnabled(tty) {
		t.Error("NO_COLOR must disable styling even on a terminal")
	}
}

// The NO_COLOR convention turns on the value, not just the key: set and non-empty
// disables, and a variable exported empty (how a shell unsets one in practice) is
// not a request for plain bytes. Tested apart from the terminal check so the rule
// is pinned without needing a terminal.
func TestColorAllowedFollowsTheNoColorConvention(t *testing.T) {
	// Arms t.Setenv's cleanup once, so the unset case below can call os.Unsetenv
	// without leaking a missing variable into the rest of the package's tests.
	t.Setenv("NO_COLOR", "")
	cases := []struct {
		value string
		set   bool
		want  bool
	}{
		{set: false, want: true},
		{value: "", set: true, want: true},
		{value: "1", set: true, want: false},
		{value: "0", set: true, want: false},
		{value: "false", set: true, want: false},
		{value: " ", set: true, want: false},
	}
	for _, c := range cases {
		if c.set {
			t.Setenv("NO_COLOR", c.value)
		} else {
			os.Unsetenv("NO_COLOR")
		}
		if got := colorAllowed(); got != c.want {
			t.Errorf("NO_COLOR set=%v value=%q: colorAllowed = %v, want %v", c.set, c.value, got, c.want)
		}
	}
}
