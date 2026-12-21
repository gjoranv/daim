package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckoutRootPreservesPathWhitespace(t *testing.T) {
	for _, test := range []struct{ name, suffix string }{
		{"space", " "}, {"tab", "\t"}, {"newline", "\n"},
		{"carriage-return", "\r"}, {"unicode-space", "\u00a0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newDiscoveryTester(t)
			clean := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			want := f.repositoryCheckout(clean+test.suffix, "https://github.com/acme/product")
			for _, dir := range []string{want, filepath.Join(want, "docs")} {
				got, err := checkoutRoot(dir)
				if err != nil || got != want {
					t.Fatalf("checkoutRoot(%q) = %q, %v; want %q", dir, got, err, want)
				}
			}
		})
	}
}

func TestDiscoveryPreservesWhitespaceCheckoutIdentity(t *testing.T) {
	for _, mode := range []string{"automatic", "explicit", "ambiguous"} {
		t.Run(mode, func(t *testing.T) {
			f := newDiscoveryTester(t)
			f.withoutAgents()
			want := f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product "), "https://github.com/acme/product")
			if mode != "automatic" {
				f.repositoryCheckout(filepath.Join(f.opts.Home, "git", "product"), "https://github.com/acme/product")
			}
			if mode == "explicit" {
				f.opts.Bindings = map[string]string{"product": want}
			}
			p := f.plan()
			if mode == "ambiguous" {
				if plannedSource(p, "product-docs") != nil || !strings.Contains(strings.Join(p.Warnings, "\n"), "ambiguous checkouts") {
					t.Fatalf("distinct checkouts were collapsed: %+v, %v", p.configuration, p.Warnings)
				}
				if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "ambiguous checkouts") {
					t.Fatalf("ambiguous checkouts did not block configuration: %v", err)
				}
				if _, err := os.Lstat(f.opts.ConfigPath); !os.IsNotExist(err) {
					t.Fatalf("ambiguous checkouts created configuration: %v", err)
				}
				return
			}
			if selected := plannedSource(p, "product-docs"); selected == nil || selected.Source.CheckoutRoot != want {
				t.Fatalf("preview lost checkout whitespace: %+v, %v", p.configuration, p.Warnings)
			}
			f.applyPlan(p)
			if got := f.configured().Checkouts["product"]; got != want {
				t.Fatalf("configuration bound %q; want %q", got, want)
			}
		})
	}
}
