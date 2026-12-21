package source

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func BenchmarkConfinedSources(b *testing.B) {
	for _, subpath := range []string{".", "guides/runtime"} {
		b.Run(subpath, func(b *testing.B) {
			var providers []*filesSource
			for i := 0; i < 2; i++ {
				root := b.TempDir()
				dir := filepath.Join(root, subpath)
				if err := os.MkdirAll(dir, 0755); err != nil {
					b.Fatal(err)
				}
				for j := 0; j < 123; j++ {
					if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("entry-%03d.md", j)), []byte("# Scoped documentation\n\nBenchmark content.\n"), 0644); err != nil {
						b.Fatal(err)
					}
				}
				providers = append(providers, newFilesSource(config.Source{Name: fmt.Sprintf("docs-%d", i), Role: "docs", Path: root}))
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for _, provider := range providers {
					if entries, err := provider.Scan(); err != nil || len(entries) != 123 {
						b.Fatalf("scan = %d entries, %v", len(entries), err)
					}
				}
			}
		})
	}
}
