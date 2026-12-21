package source

import "testing"

func TestScopeOnlyPrunesWholeSubtreeExclusions(t *testing.T) {
	for _, test := range []struct {
		pattern, directory string
		excluded           bool
	}{
		{"runbooks/**", "runbooks", true},
		{"runbooks/**", "runbooks/nested", true},
		{"**/runbooks/**", "nested/runbooks", true},
		{"private/*/**", "private/runbooks", true},
		{"*", "nested", true},
		{"**", "nested", true},
		{"runbooks/**", "public/runbooks", false},
		{"runbooks/*", "runbooks", false},
		{"runbooks", "runbooks", false},
		{"README.md", "README.md", false},
	} {
		t.Run(test.pattern+"/"+test.directory, func(t *testing.T) {
			scope := FileScope{Include: []string{"*.md"}, Exclude: []string{test.pattern}}
			if got := scope.excludesTree(test.directory); got != test.excluded {
				t.Fatalf("directory pruning = %v, want %v", got, test.excluded)
			}
		})
	}
}
