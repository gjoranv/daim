package setup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/gjoranv/daim/internal/config"
)

// MissingCheckoutSources reports initial sources proposed as caches. Existing
// configuration, activation recovery, and blocked selections have no questions.
func (p *Plan) MissingCheckoutSources() []config.Source {
	var sources []config.Source
	if p.configuration.Create != nil && p.configuration.Err == nil && p.configuration.discovery != nil && p.configuration.discovery.gitAvailable {
		for _, selected := range p.configuration.Create.Sources {
			if selected.Source.IsRepositoryFiles() {
				sources = append(sources, selected.Source)
			}
		}
	}
	return sources
}

// CheckoutSearchSummary describes completed discovery before requesting input.
func (p *Plan) CheckoutSearchSummary() string { return p.configuration.SearchSummary }

// SearchCheckoutLocation searches an additional location without repeating prior
// searches. A rejected answer leaves the original proposal unchanged.
func (p *Plan) SearchCheckoutLocation(sourceName, root string) (*Plan, error) {
	if !slices.ContainsFunc(p.MissingCheckoutSources(), func(sc config.Source) bool { return sc.Name == sourceName }) {
		return nil, fmt.Errorf("source %q does not need an initial checkout location", sourceName)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("cannot use checkout search root %s: %w; supply an existing checkout or search directory", root, err)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("checkout search root %s must be a readable directory", root)
	}
	d := p.configuration.discovery.clone()
	if d.excludes(info) {
		return nil, fmt.Errorf("home and its ancestors cannot be checkout search roots; supply a checkout or a narrower search directory")
	}
	if checkout, err := checkoutRoot(resolved); err == nil {
		if checkoutInfo, err := os.Stat(checkout); err == nil && !d.excludes(checkoutInfo) {
			resolved = checkout
		}
	}
	d.searchRoot(resolved, 2)
	next := *p
	next.configuration = p.configuration
	next.configuration.discovery = d
	data, selected, err := next.selectInitialSources(d)
	if err != nil {
		return nil, err
	}
	next.configuration.Create = &initialConfiguration{Data: data, Sources: selected, Destination: p.configuration.Create.Destination}
	if slices.ContainsFunc(next.MissingCheckoutSources(), func(sc config.Source) bool { return sc.Name == sourceName }) {
		return nil, fmt.Errorf("no usable %s checkout found under %s; %s", sourceName, resolved, next.CheckoutSearchSummary())
	}
	next.opts.SearchRoots = append(slices.Clone(p.opts.SearchRoots), resolved)
	return &next, nil
}

// cachedSharedBundles lists the cached bundles that a team or the world reads.
// They are read-only, so setup explains how to make each one editable.
func cachedSharedBundles(sources []config.Source) []config.Source {
	var bundles []config.Source
	for _, sc := range sources {
		if sc.IsRepositoryFiles() && sc.Role == "bundle" && sc.Audience != "operator" {
			bundles = append(bundles, sc)
		}
	}
	return bundles
}

func (p *Plan) printCachedBundleGuidance(out io.Writer) {
	if p.opts.Remove || p.pending != nil || p.finished != nil || len(p.configuration.CachedBundles) == 0 {
		return
	}
	for _, sc := range p.configuration.CachedBundles {
		repository := sc.Repo
		if identity, err := config.ParseRepository(sc.Repo); err == nil {
			repository = identity.Slug()
		}
		scope := ""
		if sc.Subpath != "" {
			scope = fmt.Sprintf(" and its subpath %s", sc.Subpath)
		}
		fmt.Fprintf(out, "\nTo edit %s, clone %s and replace its cached declaration in %s with a local checkout declaration, keeping its source name%s and filters.\n", sc.Name, repository, p.configuration.Path, scope)
	}
	guide := p.opts.Profile.Guides.EditableBundle
	if guide == "" {
		guide = editableBundleGuide
	}
	fmt.Fprintln(out, "Instructions:", guide)
}

// editableBundleGuide documents replacing a cached bundle with a checkout when
// the distribution supplies no guide of its own.
const editableBundleGuide = sourcesGuide + "#make-a-cached-bundle-editable"

// personalBundleGuide documents creating a personal bundle when the
// distribution supplies no guide of its own.
const personalBundleGuide = "https://github.com/gjoranv/daim/blob/main/docs/bundles.md#create-and-configure-a-bundle"

// printPersonalBundleGuidance explains the first configuration step when the
// distribution has no default sources. Setup only prints it; the paths are
// examples for the user to adjust.
func (p *Plan) printPersonalBundleGuidance(out io.Writer) {
	if p.opts.Remove || p.pending != nil || p.finished != nil || !p.configuration.Unconfigured {
		return
	}
	guide := p.opts.Profile.Guides.PersonalBundle
	if guide == "" {
		guide = personalBundleGuide
	}
	fmt.Fprintln(out, "\nRecall configuration stays absent: this distribution has no default sources.")
	fmt.Fprintln(out, "To recall and capture knowledge, create a personal bundle, for example:")
	fmt.Fprintln(out, "  daim init ~/git/daim-personal")
	fmt.Fprintf(out, "Then create %s with a source for it, using your bundle's path:\n", p.configuration.Path)
	fmt.Fprint(out, `  checkouts:
    personal-bundle: ~/git/daim-personal
  sources:
    - name: personal
      audience: operator
      role: bundle
      checkout: personal-bundle
      catalogs: generated
`)
	fmt.Fprintln(out, "Guide:", guide)
}
