package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gjoranv/daim/internal/config"
)

func setupLocationEnv(t *testing.T) setupCLIFixture {
	t.Helper()
	systemPath := os.Getenv("PATH")
	f := setupCLIEnv(t)
	t.Setenv("PATH", filepath.Join(f.prefix, "bin")+string(os.PathListSeparator)+systemPath)
	if err := os.Remove(f.config); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f setupCLIFixture) sourceCheckout(t *testing.T, root, repository string) string {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "config", "remote.origin.url", repository}} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if strings.HasSuffix(repository, "/product") {
		writeCorpusFile(t, filepath.Join(root, "docs", "guide.md"), "# Product guide\n")
	} else {
		writeCorpusFile(t, filepath.Join(root, "index.md"), "# Contract\n")
		writeCorpusFile(t, filepath.Join(root, "daim.yaml"), "entry_types: [gotcha]\n")
		writeCorpusFile(t, filepath.Join(root, "routing-taxonomy.md"), "# Routing\n")
		writeCorpusFile(t, filepath.Join(root, "knowledge.md"), "# Common knowledge\n")
	}
	return root
}

func (f setupCLIFixture) requireBeforeLocationWrites(t *testing.T) {
	t.Helper()
	for _, path := range []string{f.config, filepath.Join(f.home, ".local", "state", "daim"), filepath.Join(f.home, ".daim-config.lock")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("location question created state or held a filesystem lock at %s: %v", path, err)
		}
	}
}

type locationReader struct {
	reader io.Reader
	read   func()
}

func (in locationReader) Read(data []byte) (int, error) {
	in.read()
	return in.reader.Read(data)
}

type interruptedLocationReader struct{}

func (interruptedLocationReader) Read([]byte) (int, error) { return 0, context.Canceled }

func TestSetupLocationInputFindsDefaultsBeforeMigrationConfirmation(t *testing.T) {
	f := setupLocationEnv(t)
	root := filepath.Join(f.home, "custom-sources")
	product := f.sourceCheckout(t, filepath.Join(root, "product"), "https://github.com/acme/product")
	common := f.sourceCheckout(t, filepath.Join(root, "common"), "https://github.com/acme/team-bundle")
	writeCorpusFile(t, filepath.Join(f.home, ".claude", "skills", "daim-recall"), "foreign skill\n")
	input := locationReader{strings.NewReader(root + "\ny\n"), func() { f.requireBeforeLocationWrites(t) }}
	var out bytes.Buffer
	if err := runSetupWithTerminal(append(f.args(), "--migrate"), input, &out, true); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "Checkout or search directory") != 1 || !strings.Contains(out.String(), "Apply these changes?") || !strings.Contains(out.String(), "searched roots:") {
		t.Fatalf("location selection or migration confirmation was omitted: %s", out.String())
	}
	cfg, err := config.Load(f.config)
	if err != nil || !reflect.DeepEqual(cfg.Checkouts, map[string]string{"product": product, "common": common}) {
		t.Fatalf("location input did not configure both checkouts: %+v, %v", cfg, err)
	}
}

func TestSetupLocationEnterKeepsCachesAndExistingConfiguration(t *testing.T) {
	f := setupLocationEnv(t)
	f.publishDefaultCaches(t)
	var out bytes.Buffer
	input := locationReader{strings.NewReader("\n\n"), func() { f.requireBeforeLocationWrites(t) }}
	if err := runSetupWithTerminal(f.args(), input, &out, true); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "Checkout or search directory") != 2 || strings.Count(out.String(), "clone acme/team-bundle") != 1 || !strings.Contains(out.String(), f.config) {
		t.Fatalf("Enter did not preserve cache choices and print common guidance: %s", out.String())
	}
	cfg, err := config.Load(f.config)
	if err != nil || len(cfg.Sources) != 2 || !cfg.Sources[0].IsRepositoryFiles() || !cfg.Sources[1].IsRepositoryFiles() {
		t.Fatalf("Enter changed the cached proposals: %+v, %v", cfg, err)
	}
	before, _ := os.ReadFile(f.config)
	out.Reset()
	input.read = func() { t.Fatal("existing configuration asked for a checkout") }
	if err := runSetupWithTerminal(f.args(), input, &out, true); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(f.config); !bytes.Equal(before, after) || strings.Contains(out.String(), "--bind-checkout") {
		t.Fatal("existing cached configuration changed or received ineffective binding advice")
	}
}

func TestSetupLocationInputErrorsBeforeWrites(t *testing.T) {
	for _, mode := range []string{"missing", "file", "home", "ancestor", "wrong-remote", "unusable-scope", "ambiguous", "eof", "partial-eof", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			f := setupLocationEnv(t)
			path := filepath.Join(f.home, "custom-sources")
			want := "checkout search root"
			switch mode {
			case "file":
				writeCorpusFile(t, path, "not a directory\n")
			case "home":
				path, want = f.home, "home and its ancestors cannot be checkout search roots"
			case "ancestor":
				path, want = string(filepath.Separator), "home and its ancestors cannot be checkout search roots"
			case "ambiguous":
				f.sourceCheckout(t, filepath.Join(path, "one"), "https://github.com/acme/product")
				f.sourceCheckout(t, filepath.Join(path, "two"), "https://github.com/acme/product")
				want = "ambiguous checkouts"
			case "wrong-remote", "unusable-scope":
				remote := "https://github.com/other/product"
				if mode == "unusable-scope" {
					remote = "https://github.com/acme/product"
				}
				f.sourceCheckout(t, path, remote)
				if err := os.RemoveAll(filepath.Join(path, "docs")); err != nil {
					t.Fatal(err)
				}
				want = "no usable product-docs checkout"
			}
			var input io.Reader = strings.NewReader(path + "\n")
			if mode == "eof" || mode == "partial-eof" {
				value := ""
				if mode == "partial-eof" {
					value = path
				}
				input, want = strings.NewReader(value), "input ended or was interrupted"
			}
			if mode == "interrupted" {
				input, want = interruptedLocationReader{}, "input ended or was interrupted"
			}
			var out bytes.Buffer
			err := runSetupWithTerminal(f.args(), input, &out, true)
			if err == nil || !strings.Contains(err.Error(), "input ended or was interrupted") || mode == "interrupted" && !errors.Is(err, context.Canceled) {
				t.Fatalf("input did not stop on EOF/interruption after reporting %q: %v\n%s", want, err, out.String())
			}
			if mode != "eof" && mode != "partial-eof" && mode != "interrupted" && !strings.Contains(out.String(), want) {
				t.Fatalf("invalid location was not reported before asking again: %s", out.String())
			}
			f.requireBeforeLocationWrites(t)
		})
	}
}

func TestSetupLocationInputRetriesAmbiguityBeforeWrites(t *testing.T) {
	for _, choice := range []string{"narrower", "cache"} {
		t.Run(choice, func(t *testing.T) {
			f := setupLocationEnv(t)
			f.publishDefaultCaches(t)
			root := filepath.Join(f.home, "custom-sources")
			a := f.sourceCheckout(t, filepath.Join(root, "one"), "https://github.com/acme/product")
			b := f.sourceCheckout(t, filepath.Join(root, "two"), "https://github.com/acme/product")
			answer := ""
			if choice == "narrower" {
				answer = filepath.Join(a, "docs")
			}
			input := locationReader{iotest.OneByteReader(strings.NewReader(root + "\n" + answer + "\n\n")), func() { f.requireBeforeLocationWrites(t) }}
			var out bytes.Buffer
			if err := runSetupWithTerminal(f.args(), input, &out, true); err != nil {
				t.Fatalf("could not correct an ambiguous answer: %v\n%s", err, out.String())
			}
			if !strings.Contains(out.String(), "ambiguous checkouts") || !strings.Contains(out.String(), a) || !strings.Contains(out.String(), b) || strings.Count(out.String(), "Checkout or search directory") != 3 {
				t.Fatalf("ambiguity was not reported and retried: %s", out.String())
			}
			cfg, err := config.Load(f.config)
			if err != nil || len(cfg.Sources) != 2 {
				t.Fatalf("corrected configuration: %+v, %v", cfg, err)
			}
			if choice == "narrower" && cfg.Checkouts["product"] != a || choice == "cache" && !cfg.Sources[0].IsRepositoryFiles() {
				t.Fatalf("rejected ambiguity changed the fallback proposal: %+v", cfg)
			}
		})
	}
}

func TestSetupLocationInputRetriesAndAcceptsPastedPaths(t *testing.T) {
	for _, style := range []string{"plain", "quoted", "escaped", "quoted-trailing-space", "escaped-trailing-space"} {
		t.Run(style, func(t *testing.T) {
			f := setupLocationEnv(t)
			f.publishDefaultCaches(t)
			name := "product"
			if strings.HasSuffix(style, "trailing-space") {
				name += " "
			}
			product := f.sourceCheckout(t, filepath.Join(f.home, "custom sources", name), "https://github.com/acme/product")
			answer := filepath.Join(product, "docs")
			if strings.HasSuffix(style, "trailing-space") {
				answer = product
			}
			switch style {
			case "quoted", "quoted-trailing-space":
				answer = "  '" + answer + "'  "
			case "escaped", "escaped-trailing-space":
				answer = strings.ReplaceAll(answer, " ", "\\ ") + " "
			}
			input := locationReader{iotest.OneByteReader(strings.NewReader(filepath.Join(f.home, "missing") + "\n" + answer + "\n   \n")), func() { f.requireBeforeLocationWrites(t) }}
			var out bytes.Buffer
			if err := runSetupWithTerminal(f.args(), input, &out, true); err != nil {
				t.Fatalf("pasted location could not be corrected: %v\n%s", err, out.String())
			}
			cfg, err := config.Load(f.config)
			if err != nil || cfg.Checkouts["product"] != product || !cfg.Sources[1].IsRepositoryFiles() {
				t.Fatalf("pasted location or whitespace-to-cache was lost: %+v, %v", cfg, err)
			}
			if strings.Count(out.String(), "Checkout or search directory") != 3 {
				t.Fatalf("invalid input was not retried: %s", out.String())
			}
		})
	}
}

func TestCheckoutLocationPathDecodesWithoutShellExpansion(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"   ", ""}, {"  /tmp/My Repos  ", "/tmp/My Repos"},
		{`'/tmp/My Repos'`, "/tmp/My Repos"}, {`"/tmp/My Repos"`, "/tmp/My Repos"},
		{`/tmp/My\ Repos `, "/tmp/My Repos"}, {`'/tmp/ends '`, "/tmp/ends "},
		{`/tmp/ends\ `, "/tmp/ends "}, {"  /tmp/ends\\  \n", "/tmp/ends "},
		{"/tmp/ends\\ \r\n", "/tmp/ends "}, {`/tmp/ends\ \ `, "/tmp/ends  "},
		{`\ /tmp/ends\ `, " /tmp/ends "}, {`"/tmp/ends "  `, "/tmp/ends "},
		{`/tmp/ends  ""`, "/tmp/ends"},
		{`'/tmp/$(echo literal)'`, "/tmp/$(echo literal)"},
	} {
		got, err := checkoutLocationPath(test.input)
		if err != nil || got != test.want {
			t.Errorf("location %q = %q, %v; want %q", test.input, got, err, test.want)
		}
	}
	for _, input := range []string{`'unfinished`, `"unfinished`, `/tmp/unfinished\`} {
		if _, err := checkoutLocationPath(input); err == nil {
			t.Errorf("unfinished quoting was accepted: %q", input)
		}
	}
}

func TestSetupLocationQuestionSuppression(t *testing.T) {
	for _, mode := range []string{"preview", "yes", "non-terminal", "remove", "no-git"} {
		t.Run(mode, func(t *testing.T) {
			f := setupLocationEnv(t)
			f.publishDefaultCaches(t)
			args := f.args()
			switch mode {
			case "preview":
				args = append(args, "--preview")
			case "yes":
				args = append(args, "--yes")
			case "remove":
				args = []string{"--remove"}
			case "no-git":
				t.Setenv("PATH", filepath.Join(f.prefix, "bin"))
			}
			input := locationReader{strings.NewReader(""), func() { t.Fatal("suppressed checkout question read input") }}
			var out bytes.Buffer
			var err error
			if mode == "non-terminal" {
				err = runSetup(args, input, &out)
			} else {
				err = runSetupWithTerminal(args, input, &out, true)
			}
			if err != nil || strings.Contains(out.String(), "Checkout or search directory") {
				t.Fatalf("checkout question was not suppressed: %v\n%s", err, out.String())
			}
		})
	}
}

func TestSetupRecoverySkipsLocationInput(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to be enforced")
	}
	f := setupLocationEnv(t)
	f.publishDefaultCaches(t)
	blocked := filepath.Join(f.home, ".agents", "skills")
	if err := os.MkdirAll(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0700) })
	if err := runSetup(append(f.args(), "--yes"), strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Fatal("partial activation did not fail")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".local", "state", "daim", "setup.pending.json")); err != nil {
		t.Fatal("partial activation did not retain recovery evidence:", err)
	}
	if err := os.Chmod(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	input := locationReader{strings.NewReader(""), func() { t.Fatal("activation recovery asked for a recall checkout") }}
	if err := runSetupWithTerminal(f.args(), input, &bytes.Buffer{}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.config); !os.IsNotExist(err) {
		t.Fatal("activation recovery created recall configuration")
	}
}
