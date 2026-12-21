package setup

import (
	"fmt"
	"os"
	"path/filepath"
)

// homebrewKeg returns the keg and Cellar directories when a resolved
// executable has Homebrew's layout, <prefix>/Cellar/daim/<version>/bin/daim.
func homebrewKeg(resolved string) (keg, cellar string, ok bool) {
	bin := filepath.Dir(resolved)
	keg = filepath.Dir(bin)
	formula := filepath.Dir(keg)
	cellar = filepath.Dir(formula)
	ok = filepath.Base(resolved) == "daim" && filepath.Base(bin) == "bin" && filepath.Base(formula) == "daim" && filepath.Base(cellar) == "Cellar"
	return keg, cellar, ok
}

func inferPackage(executable string) (string, error) {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return "", fmt.Errorf("resolve running executable: %w", err)
	}
	keg, cellar, ok := homebrewKeg(resolved)
	if !ok {
		return "", fmt.Errorf("cannot infer a Homebrew package from %s; supply --package <prefix> or --checkout <path>", resolved)
	}
	prefix := filepath.Join(filepath.Dir(cellar), "opt", "daim")
	actual, err := os.Stat(keg)
	if err != nil {
		return "", err
	}
	opt, err := os.Stat(prefix)
	if err != nil || !os.SameFile(actual, opt) {
		return "", fmt.Errorf("Homebrew opt %s must resolve to the running executable's keg %s; run the current packaged binary", prefix, keg)
	}
	return prefix, nil
}

func discoverAgents(home string) ([]string, []string) {
	var agents, notes []string
	for _, item := range []struct{ agent, dir, variable string }{
		{"codex", ".codex", "CODEX_HOME"},
		{"claude", ".claude", "CLAUDE_CONFIG_DIR"},
	} {
		root := filepath.Join(home, item.dir)
		if custom := os.Getenv(item.variable); custom != "" && !equivalentDirs(custom, root) {
			notes = append(notes, fmt.Sprintf("%s=%s selects a nondefault %s root; custom-root activation is unsupported; default root left untouched", item.variable, custom, item.agent))
			continue
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			notes = append(notes, fmt.Sprintf("%s not discovered at %s; initialize its default configuration before setup", item.agent, root))
			continue
		}
		agents = append(agents, item.agent)
	}
	return normalized(agents), notes
}
