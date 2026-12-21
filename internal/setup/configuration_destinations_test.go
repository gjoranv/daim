package setup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/payload"
)

func TestConfigurationRejectsReservedFilenames(t *testing.T) {
	for _, name := range []string{".daim-config.lock", ".DAIM-CONFIG.LOCK", ".daim-config-123.tmp", ".DAIM-CONFIG-123.TMP"} {
		t.Run(name, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.withoutAgents()
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.opts.ConfigPath = filepath.Join(f.opts.Home, "settings", name)
			before := homeTree(t, f.opts.Home)
			p := f.plan()
			if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "reserved for setup") {
				t.Fatalf("reserved filename accepted: %v", err)
			}
			if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("rejected filename created configuration or setup artifacts")
			}
			f.opts.ConfigPath = filepath.Join(f.opts.Home, "settings", "config.yaml")
			f.apply()
			f.configured()
		})
	}
}

func TestReservedConfigurationFilenameDoesNotBlockActivation(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.opts.ConfigPath = filepath.Join(f.opts.Home, "settings", ".daim-config.lock")
	if err := f.plan().Apply(); err == nil || !strings.Contains(err.Error(), "reserved for setup") {
		t.Fatalf("reserved filename error = %v", err)
	}
	f.requireCommittedActivation()
	if _, err := os.Lstat(filepath.Dir(f.opts.ConfigPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reserved filename created configuration artifacts: %v", err)
	}
}

func TestExistingConfigurationWithReservedFilenameIsPreserved(t *testing.T) {
	for _, name := range []string{".daim-config.lock", ".daim-config-123.tmp"} {
		t.Run(name, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.withoutAgents()
			f.opts.ConfigPath = filepath.Join(f.opts.Home, "settings", name)
			f.write(f.opts.ConfigPath, configurationMarker+"sources: []\n")
			if err := os.Chmod(f.opts.ConfigPath, 0600); err != nil {
				t.Fatal(err)
			}
			before := homeTree(t, f.opts.Home)
			p := f.apply()
			if p.configuration.Create != nil || !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
				t.Fatal("existing configuration was replaced or cleaned")
			}
		})
	}
}

func TestConfigurationRejectsPackagePayloadDestinations(t *testing.T) {
	for _, location := range []string{"prefix", "alias", "case-alias", "explicit-no-agents", "inferred", "inferred-no-agents"} {
		t.Run(location, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			prefix := f.opts.Prefix
			if strings.HasPrefix(location, "inferred") {
				prefix, _ = f.homebrew()
				t.Setenv("PATH", filepath.Dir(f.opts.Executable)+string(os.PathListSeparator)+f.systemPath)
			}
			if strings.HasSuffix(location, "no-agents") {
				f.withoutAgents()
			}
			root := filepath.Join(prefix, "share", "daim")
			switch location {
			case "alias":
				alias := filepath.Join(f.base, "payload-alias")
				if err := os.Symlink(root, alias); err != nil {
					t.Fatal(err)
				}
				root = alias
			case "case-alias":
				alias := filepath.Join(prefix, "SHARE", "DAIM")
				info, err := os.Stat(alias)
				if errors.Is(err, os.ErrNotExist) {
					t.Skip("filesystem distinguishes case aliases")
				}
				want, statErr := os.Stat(root)
				if err != nil || statErr != nil || !os.SameFile(info, want) {
					t.Fatalf("case-alias fixture = %v, %v", err, statErr)
				}
				root = alias
			}
			f.opts.ConfigPath = filepath.Join(root, "config.yaml")
			beforeHome, beforePackage := homeTree(t, f.opts.Home), homeTree(t, prefix)
			if _, err := Preview(f.opts); !errors.Is(err, errConfigurationOverlap) || !strings.Contains(err.Error(), "outside the package payload") {
				t.Fatalf("package payload destination accepted: %v", err)
			}
			if !reflect.DeepEqual(beforeHome, homeTree(t, f.opts.Home)) || !reflect.DeepEqual(beforePackage, homeTree(t, prefix)) {
				t.Fatal("rejected destination changed personal files or package payload")
			}
			if _, err := payload.Verify(prefix, f.opts.Executable, f.opts.Identity); err != nil {
				t.Fatalf("rejected destination damaged package inventory: %v", err)
			}
		})
	}
}

func TestConfigurationRechecksPackageOverlapAfterPreview(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	allowed := filepath.Join(f.opts.Home, "allowed")
	if err := os.Mkdir(allowed, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(f.opts.Home, "config-parent")
	if err := os.Symlink(allowed, alias); err != nil {
		t.Fatal(err)
	}
	f.opts.ConfigPath = filepath.Join(alias, "config.yaml")
	p := f.plan()
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.opts.Prefix, "share", "daim"), alias); err != nil {
		t.Fatal(err)
	}
	before := homeTree(t, f.opts.Home)
	if err := p.Apply(); !errors.Is(err, errConfigurationOverlap) || !strings.Contains(err.Error(), "outside the package payload") {
		t.Fatalf("redirected configuration damaged the payload: %v", err)
	}
	if !reflect.DeepEqual(before, homeTree(t, f.opts.Home)) {
		t.Fatal("payload overlap allowed activation writes")
	}
	if _, err := payload.Verify(f.opts.Prefix, f.opts.Executable, f.opts.Identity); err != nil {
		t.Fatalf("payload overlap damaged package inventory: %v", err)
	}
}

func TestConfigurationAllowsUninventoriedPackageDirectory(t *testing.T) {
	f := newDiscoveryTester(t)
	f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
	f.opts.ConfigPath = filepath.Join(f.opts.Prefix, "etc", "daim", "config.yaml")
	f.apply()
	f.configured()
	if _, err := payload.Verify(f.opts.Prefix, f.opts.Executable, f.opts.Identity); err != nil {
		t.Fatalf("uninventoried configuration location damaged the package: %v", err)
	}
}

func TestConfigurationKeepsDevelopmentSkillsSeparate(t *testing.T) {
	for _, location := range []string{"skill", "skills-root", "alias", "checkout-alias", "no-agents", "existing", "checkout-config"} {
		t.Run(location, func(t *testing.T) {
			f := newDiscoveryTester(t)
			root := f.checkout()
			f.opts.Prefix, f.opts.Checkout = "", root
			f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			f.opts.ConfigPath = filepath.Join(root, "skills", "daim-recall", "config.yaml")
			const existing = "# Preserve existing configuration.\nsources: []\n"
			switch location {
			case "skills-root":
				f.opts.ConfigPath = filepath.Join(root, "skills", "config.yaml")
			case "alias":
				alias := filepath.Join(f.base, "skill-assets-link")
				if err := os.Symlink(filepath.Join(root, "skills"), alias); err != nil {
					t.Fatal(err)
				}
				f.opts.ConfigPath = filepath.Join(alias, "daim-recall", "config.yaml")
			case "checkout-alias":
				alias := filepath.Join(f.base, "selected-checkout-link")
				if err := os.Symlink(root, alias); err != nil {
					t.Fatal(err)
				}
				f.opts.Checkout = alias
				f.opts.ConfigPath = filepath.Join(alias, "skills", "daim-recall", "config.yaml")
			case "no-agents":
				f.withoutAgents()
			case "existing":
				f.write(f.opts.ConfigPath, existing)
			case "checkout-config":
				f.opts.ConfigPath = filepath.Join(root, "recall.yaml")
			}
			if location == "existing" || location == "checkout-config" {
				f.apply()
				f.configured()
				if location == "existing" {
					if data, err := os.ReadFile(f.opts.ConfigPath); err != nil || string(data) != existing {
						t.Fatal("existing configuration inside the checkout changed")
					}
				}
				return
			}
			beforeHome, beforeCheckout := homeTree(t, f.opts.Home), homeTree(t, root)
			if _, err := Preview(f.opts); !errors.Is(err, errConfigurationOverlap) || !strings.Contains(err.Error(), "outside the development checkout skill directory") {
				t.Fatalf("checkout skill destination accepted: %v", err)
			}
			if !reflect.DeepEqual(beforeHome, homeTree(t, f.opts.Home)) || !reflect.DeepEqual(beforeCheckout, homeTree(t, root)) {
				t.Fatal("rejected destination changed personal files or the development checkout")
			}
		})
	}
}
