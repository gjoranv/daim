package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/distribution"
)

// newZeroDefaultsTester sets up a distribution without organization defaults
// and without recall configuration.
func newZeroDefaultsTester(t *testing.T) *tester {
	t.Helper()
	f := newDiscoveryTester(t)
	f.opts.Profile = distribution.Setup{}
	return f
}

func printed(p *Plan, print func(*Plan, *bytes.Buffer)) string {
	var out bytes.Buffer
	print(p, &out)
	return out.String()
}

func previewOutput(p *Plan, out *bytes.Buffer)    { p.Print(out) }
func completionOutput(p *Plan, out *bytes.Buffer) { p.PrintCompletion(out) }

func TestZeroDefaultsActivateSkillsAndExplainPersonalBundle(t *testing.T) {
	f := newZeroDefaultsTester(t)
	// A matching checkout would be configured if the distribution had
	// defaults; without them setup must not look for it.
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	before := homeTree(t, f.opts.Home)
	p := f.plan()
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("preview wrote personal files")
	}
	if p.configuration.discovery != nil || len(p.MissingCheckoutSources()) != 0 || p.CheckoutSearchSummary() != "" {
		t.Fatalf("setup searched for checkouts without defaults: %+v", p.configuration)
	}
	preview := printed(p, previewOutput)
	for _, want := range []string{
		"Recall configuration: " + f.opts.ConfigPath + " (absent; this distribution has no default sources)",
		"daim init ~/git/daim-personal",
		"Then create " + f.opts.ConfigPath + " with a source for it",
		"role: bundle",
		"Guide: " + personalBundleGuide,
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview lacks %q:\n%s", want, preview)
		}
	}
	for _, unwanted := range []string{"Acquire snapshot", "Optional recall sources", "searched roots", "no usable"} {
		if strings.Contains(preview, unwanted) {
			t.Errorf("preview mentions %q:\n%s", unwanted, preview)
		}
	}

	f.applyPlan(p)
	if _, err := os.Stat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatalf("setup created configuration without defaults: %v", err)
	}
	f.requireCommittedActivation()
	completion := printed(p, completionOutput)
	if !strings.Contains(completion, "Recall configuration not created: this distribution has no default sources") ||
		!strings.Contains(completion, "Setup complete.") {
		t.Errorf("completion = %s", completion)
	}
}

func TestZeroDefaultsUseTheDistributionGuide(t *testing.T) {
	f := newZeroDefaultsTester(t)
	f.opts.Profile.Guides.PersonalBundle = "https://example.com/daim/personal-bundle"
	if preview := printed(f.plan(), previewOutput); !strings.Contains(preview, "Guide: https://example.com/daim/personal-bundle") {
		t.Errorf("preview = %s", preview)
	}
}

// Existing configuration, removal, and recovery are not first-time setup, so
// they get no starter guidance.
func TestZeroDefaultsLeaveOtherOperationsAlone(t *testing.T) {
	f := newZeroDefaultsTester(t)
	f.write(f.opts.ConfigPath, "sources: []\n")
	if preview := printed(f.plan(), previewOutput); strings.Contains(preview, "daim init") || !strings.Contains(preview, "(unchanged)") {
		t.Errorf("existing configuration preview = %s", preview)
	}
	if err := os.Remove(f.opts.ConfigPath); err != nil {
		t.Fatal(err)
	}
	f.applyPlan(f.plan())
	f.removeOptions()
	removal := f.plan()
	if out := printed(removal, previewOutput) + printed(f.applyPlan(removal), completionOutput); strings.Contains(out, "daim init") || strings.Contains(out, "Recall configuration not created") {
		t.Errorf("removal output = %s", out)
	}
}

func TestZeroDefaultsRejectCheckoutBindings(t *testing.T) {
	f := newZeroDefaultsTester(t)
	f.opts.Bindings = map[string]string{"product": f.opts.Home}
	if _, err := Preview(f.opts); err == nil || !strings.Contains(err.Error(), "no default sources to bind") {
		t.Fatalf("binding without defaults: %v", err)
	}
}
