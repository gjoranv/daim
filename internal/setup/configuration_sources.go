package setup

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/config"
	reposnapshot "github.com/gjoranv/daim/internal/snapshot"
	"gopkg.in/yaml.v3"
)

type acquireFunc func(context.Context, string, config.Source, bool, time.Time) reposnapshot.Result

func initialConfigurationData(selected []selectedCheckout) (string, []selectedCheckout, error) {
	draft := initialConfig{Checkouts: map[string]string{}}
	for _, selection := range selected {
		sc := selection.Source
		if sc.Checkout != "" {
			draft.Checkouts[sc.Checkout] = sc.CheckoutRoot
		}
		draft.Sources = append(draft.Sources, initialSourceFor(sc))
	}
	data, err := yaml.Marshal(draft)
	if err != nil {
		return "", nil, err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return "", nil, err
	}
	result := append([]selectedCheckout(nil), selected...)
	for i, sc := range cfg.Sources {
		result[i].Source = sc
	}
	return configurationMarker + string(data), result, nil
}

func initialSourceFor(sc config.Source) initialSource {
	return initialSource{Name: sc.Name, Audience: sc.Audience, Role: sc.Role,
		Checkout: sc.Checkout, Repo: sc.Repo, Content: sc.Content,
		Subpath: sc.Subpath, Include: sc.Include, Exclude: sc.Exclude}
}

func (p *Plan) printSourceRecovery(out io.Writer) {
	c := &p.configuration
	if !c.Published || len(c.Skipped) == 0 {
		return
	}
	var ready, skipped []string
	for _, selected := range c.Create.Sources {
		ready = append(ready, selected.Source.Name)
	}
	for _, sc := range c.Skipped {
		skipped = append(skipped, sc.Name)
	}
	fmt.Fprintln(out, "Partial setup. Recall sources ready:", strings.Join(ready, ", "))
	fmt.Fprintln(out, "Recall sources skipped:", strings.Join(skipped, ", "))
	fmt.Fprintln(out, "Rerunning setup preserves this configuration and cannot add omitted sources.")
	for _, sc := range c.Skipped {
		// The same declaration encoder serves initial configuration and repairs.
		data, err := yaml.Marshal([]initialSource{initialSourceFor(sc)})
		if err != nil {
			fmt.Fprintf(out, "Cannot format the %s repair declaration: %v\n", sc.Name, err)
			continue
		}
		fmt.Fprintf(out, "Add this declaration under sources: in %s:\n```yaml\n", c.Path)
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			fmt.Fprintln(out, "    "+line)
		}
		fmt.Fprintf(out, "```\nThen run: daim sync --config %s\n", shellQuote(c.Path))
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func (p *Plan) acquireConfigurationSource(ctx context.Context, progress io.Writer, sc config.Source) bool {
	acquire := p.hooks.acquire
	if acquire == nil {
		acquire = reposnapshot.Acquire
	}
	fmt.Fprintf(progress, "Acquiring %s from %s (subpath %q)...\n", sc.Name, sc.Repo, sc.Subpath)
	result := acquire(ctx, config.DefaultCacheDir, sc, false, time.Now())
	for _, name := range result.Rejected {
		p.configuration.Notes = append(p.configuration.Notes, fmt.Sprintf("%s: skipped unsupported symlinked entry %q", sc.Name, name))
	}
	if !result.Usable() {
		p.configuration.Notes = append(p.configuration.Notes, fmt.Sprintf("%s: snapshot unavailable (%s): %v", sc.Name, result.Outcome, result.Err))
		return false
	}
	if err := usableSource(sc, config.DefaultCacheDir); err != nil {
		p.configuration.Notes = append(p.configuration.Notes, fmt.Sprintf("%s: acquired snapshot is unreadable: %v", sc.Name, err))
		return false
	}
	p.configuration.Notes = append(p.configuration.Notes, fmt.Sprintf("%s: snapshot %s", sc.Name, result.Outcome))
	return true
}
