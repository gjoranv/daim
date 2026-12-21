package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/distribution/distributiontest"
	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
	reposnapshot "github.com/gjoranv/daim/internal/snapshot"
	"github.com/gjoranv/daim/internal/source"
)

func fixtureUnavailableSnapshot(_ context.Context, _ string, sc config.Source, _ bool, _ time.Time) reposnapshot.Result {
	return reposnapshot.Result{Source: sc.Name, Outcome: cache.Failed, Err: errors.New("snapshot unavailable in this fixture")}
}

func plannedSource(p *Plan, name string) *selectedCheckout {
	if p.configuration.Create != nil {
		for i := range p.configuration.Create.Sources {
			if p.configuration.Create.Sources[i].Source.Name == name {
				return &p.configuration.Create.Sources[i]
			}
		}
	}
	return nil
}

func cachedFixtureFiles(sc config.Source) map[string]string {
	if sc.Name == "common" {
		return map[string]string{"index.md": "# Bundle contract\n", "daim.yaml": "entry_types: [gotcha]\n",
			"routing-taxonomy.md": "# Routing\n", "knowledge.md": "---\ntitle: Shared knowledge\n---\nRecall from a cached bundle.\n"}
	}
	return map[string]string{"guide.md": "---\ntitle: Product guide\n---\nRecall from cached documentation.\n"}
}

func TestSetupAcquiresAndReadsBothCachedDefaults(t *testing.T) {
	for _, outcome := range []cache.Outcome{cache.Fresh, cache.Unchanged, cache.Published} {
		t.Run(string(outcome), func(t *testing.T) {
			f := newDiscoveryTester(t)
			before := homeTree(t, f.opts.Home)
			p := f.plan()
			var preview, progress bytes.Buffer
			p.Print(&preview)
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) || strings.Count(preview.String(), "Acquire snapshot when applied:") != 2 {
				t.Fatalf("preview wrote files or hid acquisition: %s", preview.String())
			}
			var calls []string
			p.hooks.acquire = func(ctx context.Context, dir string, sc config.Source, force bool, now time.Time) reposnapshot.Result {
				f.requireCommittedActivation()
				if dir != config.DefaultCacheDir || force || now.IsZero() || ctx.Err() != nil || !strings.Contains(progress.String(), "Acquiring "+sc.Name) {
					t.Fatalf("incorrect acquisition interface or progress: dir=%q force=%t now=%v progress=%s", dir, force, now, progress.String())
				}
				calls = append(calls, sc.Name)
				cachetest.Publish(t, dir, sc, cachedFixtureFiles(sc))
				return reposnapshot.Result{Source: sc.Name, Outcome: outcome}
			}
			if err := p.ApplyContext(context.Background(), &progress); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(calls, []string{"product-docs", "common"}) {
				t.Fatalf("default acquisition calls = %v", calls)
			}
			cfg := f.configured()
			data, _ := os.ReadFile(f.opts.ConfigPath)
			if len(cfg.Checkouts) != 0 || len(cfg.Sources) != 2 || strings.Contains(string(data), "generations") || strings.Contains(string(data), "read_path") {
				t.Fatalf("configuration persisted a materialized location: %s", data)
			}
			providers, err := source.Build(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, provider := range providers {
				entries, err := provider.Scan()
				if err != nil || len(entries) == 0 || source.ViewOf(provider).Editable() {
					t.Fatalf("cached default is unreadable or editable: %s, %v", provider.Name(), err)
				}
			}
			f.apply()
			again, _ := os.ReadFile(f.opts.ConfigPath)
			if !bytes.Equal(data, again) {
				t.Fatal("rerun changed cached declarations")
			}
		})
	}
}

func TestSetupCachedFailuresKeepOtherDefaultUsable(t *testing.T) {
	for _, mode := range []string{"mixed", "failed", "busy", "unreadable", "all-failed"} {
		t.Run(mode, func(t *testing.T) {
			f := newDiscoveryTester(t)
			if mode == "mixed" {
				f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			}
			p := f.plan()
			p.hooks.acquire = func(_ context.Context, dir string, sc config.Source, _ bool, _ time.Time) reposnapshot.Result {
				if sc.Name == "product-docs" || mode == "all-failed" {
					outcome, err := cache.Failed, errors.New("fixture HTTPS and SSH access failed")
					if mode == "busy" {
						outcome, err = cache.Busy, cache.ErrBusy
					}
					return reposnapshot.Result{Outcome: outcome, Err: err}
				}
				if mode != "unreadable" {
					cachetest.Publish(t, dir, sc, cachedFixtureFiles(sc))
				}
				return reposnapshot.Result{Outcome: cache.Published}
			}
			err := p.Apply()
			if mode == "mixed" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, errDefaultSourceUnavailable) || strings.Contains(err.Error(), "correct the configuration problem and run daim setup again") {
				t.Fatalf("unavailable default did not produce a precise failure: %v", err)
			}
			f.requireCommittedActivation()
			if mode == "all-failed" || mode == "unreadable" {
				if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
					t.Fatal("unusable snapshots produced configuration")
				}
				if !strings.Contains(strings.Join(p.configuration.Notes, "\n"), "run daim setup again") {
					t.Fatal("no-source outcome omitted retry guidance")
				}
				for _, sc := range distributiontest.Defaults() {
					cachetest.Publish(t, config.DefaultCacheDir, sc, cachedFixtureFiles(sc))
				}
				retry := f.plan()
				retry.hooks.acquire = nil
				if err := retry.Apply(); err != nil || len(f.configured().Sources) != 2 {
					t.Fatalf("repair and setup retry failed: %v", err)
				}
				return
			}
			cfg := f.configured()
			if mode == "mixed" {
				if len(cfg.Sources) != 2 || cfg.Sources[0].Checkout != "product" || !cfg.Sources[1].IsRepositoryFiles() {
					t.Fatalf("mixed declarations = %+v", cfg.Sources)
				}
			} else if len(cfg.Sources) != 1 || cfg.Sources[0].Name != "common" {
				t.Fatalf("failed default blocked or replaced the healthy one: %+v", cfg.Sources)
			}
			var completed bytes.Buffer
			p.PrintCompletion(&completed)
			if mode != "mixed" {
				for _, text := range []string{"Partial setup", "Recall sources ready: common", "Recall sources skipped: product-docs", "subpath: docs", "content: files", "Then run: daim sync --config " + shellQuote(f.opts.ConfigPath)} {
					if !strings.Contains(completed.String(), text) {
						t.Errorf("partial result omits %q:\n%s", text, completed.String())
					}
				}
				if strings.Contains(completed.String(), "Setup complete") {
					t.Fatal("partial result claimed setup completed")
				}
			}
		})
	}
}

func TestSetupPreservesConfigurationCreatedDuringAcquisition(t *testing.T) {
	f := newDiscoveryTester(t)
	p := f.plan()
	p.hooks.acquire = func(_ context.Context, dir string, sc config.Source, _ bool, _ time.Time) reposnapshot.Result {
		f.write(f.opts.ConfigPath, "user-created concurrent configuration\n")
		cachetest.Publish(t, dir, sc, cachedFixtureFiles(sc))
		return reposnapshot.Result{Outcome: cache.Published}
	}
	if err := p.Apply(); err != nil {
		t.Fatalf("late configuration creation failed setup: %v", err)
	}
	data, err := os.ReadFile(f.opts.ConfigPath)
	if err != nil || string(data) != "user-created concurrent configuration\n" || p.configuration.Published {
		t.Fatal("acquisition replaced a concurrently created configuration")
	}
	if !strings.Contains(strings.Join(p.configuration.Notes, "\n"), "preserve concurrently created") {
		t.Fatal("concurrent preservation was not reported")
	}
}

func TestPartialConfigurationSyncFailureKeepsRepairAdvice(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	syncFailure := errors.New("fixture configuration directory sync failed")
	p.hooks.syncDirectory = func(dir string) error {
		if dir == filepath.Dir(f.opts.ConfigPath) {
			return syncFailure
		}
		return nil
	}
	err := p.Apply()
	if !errors.Is(err, syncFailure) || !errors.Is(err, errDefaultSourceUnavailable) || strings.Contains(err.Error(), "run daim setup again") {
		t.Fatalf("published partial configuration lost its failure or repair advice: %v", err)
	}
	if !p.configuration.Published || len(f.configured().Sources) != 1 {
		t.Fatal("configuration publication did not precede the sync failure")
	}
	var completed bytes.Buffer
	p.PrintCompletion(&completed)
	if !strings.Contains(completed.String(), "name: common") || !strings.Contains(completed.String(), "Then run: daim sync --config") {
		t.Fatalf("published configuration omitted source repair instructions: %s", completed.String())
	}
	f.requireCommittedActivation()
}

func TestSetupCancellationWithOnlyLocalSources(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "common"), "https://github.com/acme/team-bundle")
	p := f.plan()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := p.ApplyContext(ctx, &bytes.Buffer{})
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "acquisition interrupted") {
		t.Fatalf("local-only cancellation misreported its phase: %v", err)
	}
	f.requireCommittedActivation()
	if _, err := os.Stat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatal("cancelled configuration was published")
	}
}

func TestSetupAcquisitionCancellationKeepsActivation(t *testing.T) {
	f := newDiscoveryTester(t)
	p := f.plan()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	p.hooks.acquire = func(context.Context, string, config.Source, bool, time.Time) reposnapshot.Result {
		calls++
		cancel()
		return reposnapshot.Result{Outcome: cache.Failed, Err: context.Canceled}
	}
	if err := p.ApplyContext(ctx, &bytes.Buffer{}); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "skill activation committed") {
		t.Fatalf("interruption lost independent activation: %v", err)
	}
	f.requireCommittedActivation()
	if calls != 1 {
		t.Fatalf("interruption continued acquisition: %d calls", calls)
	}
	if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
		t.Fatal("interrupted setup published configuration")
	}
	for _, sc := range distributiontest.Defaults() {
		cachetest.Publish(t, config.DefaultCacheDir, sc, cachedFixtureFiles(sc))
	}
	retry := f.plan()
	retry.hooks.acquire = nil
	if err := retry.Apply(); err != nil || len(f.configured().Sources) != 2 {
		t.Fatalf("cancelled setup could not retry with available snapshots: %v", err)
	}
}

func TestSetupRevalidatesLocalCheckoutAfterAcquisition(t *testing.T) {
	f := newDiscoveryTester(t)
	product := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	p := f.plan()
	p.hooks.acquire = func(_ context.Context, dir string, sc config.Source, _ bool, _ time.Time) reposnapshot.Result {
		if err := os.Rename(product, product+"-moved"); err != nil {
			t.Fatal(err)
		}
		cachetest.Publish(t, dir, sc, cachedFixtureFiles(sc))
		return reposnapshot.Result{Outcome: cache.Published}
	}
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "skill activation committed; recall configuration failed") {
		t.Fatalf("moved checkout was published: %v", err)
	}
	f.requireCommittedActivation()
}

func TestSetupDoesNotAcquireAmbiguousOrInvalidBindings(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		t.Run(fmt.Sprint(invalid), func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "one"), "https://github.com/acme/product")
			if invalid {
				f.opts.Bindings = map[string]string{"common": filepath.Join(f.base, "missing")}
			} else {
				f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "two"), "https://github.com/acme/product")
			}
			p := f.plan()
			var calls []string
			p.hooks.acquire = func(_ context.Context, dir string, sc config.Source, _ bool, _ time.Time) reposnapshot.Result {
				calls = append(calls, sc.Name)
				cachetest.Publish(t, dir, sc, cachedFixtureFiles(sc))
				return reposnapshot.Result{Outcome: cache.Published}
			}
			err := p.Apply()
			f.requireCommittedActivation()
			if invalid {
				if err == nil || !strings.Contains(err.Error(), "invalid explicit binding") || len(calls) != 0 {
					t.Fatalf("invalid binding fetched: calls=%v err=%v", calls, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "ambiguous checkouts") || len(calls) != 0 {
				t.Fatalf("ambiguous product default fetched: calls=%v err=%v", calls, err)
			}
			if _, err := os.Stat(f.opts.ConfigPath); !os.IsNotExist(err) {
				t.Fatal("ambiguous or invalid bindings produced configuration")
			}
		})
	}
}

func TestSetupAcquiresDefaultsFromFilteredGitRemotes(t *testing.T) {
	f := newDiscoveryTester(t)
	remotes := filepath.Join(f.base, "remotes")
	for _, sc := range distributiontest.Defaults() {
		name := strings.TrimPrefix(sc.Repo, "github.com/acme/")
		work := filepath.Join(f.base, "fixture-"+name)
		f.git("init", "-q", "--initial-branch=main", work)
		for path, content := range cachedFixtureFiles(sc) {
			f.write(filepath.Join(work, sc.Subpath, path), content)
		}
		if sc.Subpath != "" {
			f.write(filepath.Join(work, "private.md"), "# Outside the approved source\n")
		}
		f.git("-C", work, "add", ".")
		f.git("-C", work, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "Fixture documentation")
		remote := filepath.Join(remotes, name+".git")
		f.git("clone", "-q", "--bare", work, remote)
		f.git("-C", remote, "config", "uploadpack.allowFilter", "true")
		f.git("-C", remote, "config", "uploadpack.allowAnySHA1InWant", "true")
	}
	// URL rewriting exercises the public acquisition entry point without a
	// network connection or a replacement acquisition hook.
	f.write(filepath.Join(f.opts.Home, ".gitconfig"), "[url \"file://"+remotes+"/\"]\n  insteadOf = https://github.com/acme/\n  insteadOf = git@github.com:acme/\n")
	p := f.plan()
	p.hooks.acquire = nil
	var progress bytes.Buffer
	if err := p.ApplyContext(context.Background(), &progress); err != nil {
		t.Fatalf("setup acquisition failed: %v\n%s", err, progress.String())
	}
	cfg := f.configured()
	if len(cfg.Sources) != 2 || len(cfg.Checkouts) != 0 {
		t.Fatalf("filtered acquisition did not publish both defaults: %+v", cfg)
	}
	providers, err := source.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range providers {
		entries, err := provider.Scan()
		want := 1
		if provider.Name() == "common" {
			want = 2 // The routing taxonomy is also a searchable bundle entry.
		}
		if err != nil || len(entries) != want {
			t.Fatalf("acquired source %s: %d entries, %v", provider.Name(), len(entries), err)
		}
		if provider.Name() == "product-docs" {
			if _, err := os.Stat(filepath.Join(source.ViewOf(provider).ReadPath, "private.md")); !os.IsNotExist(err) {
				t.Fatal("acquisition materialized a file outside the approved subpath")
			}
		}
	}
	f.requireCommittedActivation()
}
