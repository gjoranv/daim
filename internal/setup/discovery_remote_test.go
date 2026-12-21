package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

const injectedFetchRemote = "https://github.com/contributor/product\nremote.upstream.url https://github.com/acme/product"

func TestCheckoutRemotesPreserveCompleteValues(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	value := injectedFetchRemote + "\n \t"
	f.git("-C", root, "config", "remote.origin.url", value)
	remotes, err := checkoutRemotes(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(remotes) != 1 || remotes[0].name != "origin" || remotes[0].url != value {
		t.Fatalf("remote record boundaries changed: %#v", remotes)
	}
}

func TestDiscoveryRejectsInjectedFetchRemote(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.git("-C", root, "config", "remote.origin.url", injectedFetchRemote)
	p := f.apply()
	if p.configuration.Create != nil {
		t.Fatal("a newline in a URL invented an approved fetch remote")
	}
	if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatalf("unrecognized repository created configuration: %v", err)
	}
}

func TestConfigurationRevalidatesCompleteRemoteValues(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	f.git("-C", root, "config", "remote.origin.url", injectedFetchRemote)
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "no longer matches github.com/acme/product") {
		t.Fatalf("configuration accepted an injected fetch remote: %v", err)
	}
	f.requireCommittedActivation()
	if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatalf("changed repository created configuration: %v", err)
	}
}

func TestDiscoveryUsesOnlyFirstFetchURL(t *testing.T) {
	f := newDiscoveryTester(t)
	root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.git("-C", root, "config", "remote.origin.url", "https://github.com/contributor/product")
	f.git("-C", root, "remote", "set-url", "--add", "origin", "https://github.com/acme/product")
	p := f.apply()
	if p.configuration.Create != nil {
		t.Fatal("additional push URL qualified as a fetch remote")
	}
	if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatal("push-only URL created configuration")
	}
}

func TestRemoteWarningsOmitCredentialsAndURLParameters(t *testing.T) {
	remotes := []fetchRemote{
		{name: "origin", url: "https://fixture-user:fixture-password@github.com/other/product?access_token=fixture-token#fixture-secret"},
		{name: "alias", url: "git@github-acme:acme/product.git?access_token=fixture-token#fixture-secret"},
	}
	got := describeRemotes(remotes)
	for _, secret := range []string{"fixture-user", "fixture-password", "access_token", "fixture-token", "fixture-secret"} {
		if strings.Contains(got, secret) {
			t.Fatalf("warning exposes %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "origin=https://github.com/other/product") || !strings.Contains(got, "alias=git@github-acme:acme/product.git") {
		t.Fatalf("warning lost remote identities: %s", got)
	}
}

func TestExplicitOverrideWarningAppearsOnce(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	root := f.repositoryCheckout(filepath.Join(f.base, "product"), "https://github.com/acme/product")
	f.git("-C", root, "config", "remote.origin.url", "git@github-acme:acme/product.git")
	f.opts.Bindings = map[string]string{"product": root}
	p := f.plan()
	var output bytes.Buffer
	p.Print(&output)
	f.applyPlan(p)
	p.PrintCompletion(&output)
	if got := strings.Count(output.String(), "explicit binding overrides"); got != 1 {
		t.Fatalf("override warning count = %d\n%s", got, output.String())
	}
}

func TestExplicitOverrideWarningWithMalformedRemoteHidesCredentials(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	root := f.repositoryCheckout(filepath.Join(f.base, "product"), "https://github.com/acme/product")
	f.git("-C", root, "config", "remote.origin.url", "https://fixture-user:fixture-password@github.com/other/product/%ZZ?access_token=fixture-token")
	f.opts.Bindings = map[string]string{"product": root}
	p := f.plan()
	var output bytes.Buffer
	p.Print(&output)
	f.applyPlan(p)
	p.PrintCompletion(&output)
	for _, secret := range []string{"fixture-user", "fixture-password", "fixture-token", "access_token"} {
		if strings.Contains(output.String(), secret) {
			t.Fatalf("warning exposes %q", secret)
		}
	}
	if !strings.Contains(output.String(), "origin=[unparseable URL]") {
		t.Fatalf("missing redacted remote diagnostic: %s", output.String())
	}
}

func TestExplicitBindingReportsMissingGit(t *testing.T) {
	f := newDiscoveryTester(t)
	f.opts.Bindings = map[string]string{"product": filepath.Join(f.base, "product")}
	t.Setenv("PATH", filepath.Dir(f.opts.Executable))
	err := f.plan().Apply()
	if err == nil || !strings.Contains(err.Error(), "Git is unavailable") || strings.Contains(err.Error(), "not a readable Git checkout") {
		t.Fatalf("missing Git diagnostic = %v", err)
	}
	f.requireCommittedActivation()
	if strings.Count(err.Error(), "run daim setup again") != 1 || strings.Contains(err.Error(), "correct the binding;") {
		t.Fatalf("repeated retry advice: %v", err)
	}
}

func TestSelectedCheckoutRequiresApprovedRepository(t *testing.T) {
	sc := config.Source{Name: "unknown", CheckoutRoot: "/unread/checkout"}
	if _, err := validateSelectedCheckout(sc, "", false); err == nil || !strings.Contains(err.Error(), "invalid approved repository") {
		t.Fatalf("missing approved identity = %v", err)
	}
	if matchesRepository([]fetchRemote{{url: "git@unrecognized:owner/repo"}}, "") {
		t.Fatal("unrecognized remote matched an empty approved identity")
	}
}

func TestProposalCarriesApprovedRepository(t *testing.T) {
	f := newDiscoveryTester(t)
	f.withoutAgents()
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	if selected := plannedSource(p, "product-docs"); selected == nil || selected.Repository != "github.com/acme/product" {
		t.Fatal("proposal lacks the approved repository identity")
	}
	p.configuration.Create.Sources[0].Source.Name = "renamed-source"
	f.git("-C", p.configuration.Create.Sources[0].Source.CheckoutRoot, "config", "remote.origin.url", "git@unrecognized:owner/repo")
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "no longer matches github.com/acme/product") {
		t.Fatalf("proposal lost its approved identity: %v", err)
	}
}

func TestDiscoveryIgnoresGlobalAndIncludedRemotes(t *testing.T) {
	for _, origin := range []string{"global", "global-include", "local-include"} {
		t.Run(origin, func(t *testing.T) {
			f := newDiscoveryTester(t)
			root := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.git("-C", root, "config", "remote.origin.url", "https://github.com/contributor/product")
			global := filepath.Join(f.opts.Home, ".gitconfig")
			f.t.Setenv("GIT_CONFIG_GLOBAL", global)
			remote := "[remote \"upstream\"]\n  url = https://github.com/acme/product\n"
			if origin == "global" {
				f.write(global, remote)
			} else {
				included := filepath.Join(f.opts.Home, "included.gitconfig")
				f.write(included, remote)
				if origin == "global-include" {
					f.write(global, "[include]\n  path = "+included+"\n")
				} else {
					f.git("-C", root, "config", "include.path", included)
				}
			}
			p := f.apply()
			if p.configuration.Create != nil {
				t.Fatal("nonlocal remote qualified for automatic discovery")
			}
		})
	}
}
