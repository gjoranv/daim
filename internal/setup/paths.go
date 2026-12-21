package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func resolvedLocation(name string) (string, error) {
	var missing []string
	ancestor := trimDirectorySeparators(name)
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent, component := filepath.Split(ancestor)
		if component == "" || component == ".." {
			return "", fmt.Errorf("cannot resolve location %s through a missing parent: %w", name, os.ErrNotExist)
		}
		if component != "." {
			missing = append(missing, component)
		}
		if parent == "" {
			parent = "."
		}
		ancestor = trimDirectorySeparators(parent)
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", err
	}
	for i := len(missing) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, missing[i])
	}
	return resolved, nil
}

func trimDirectorySeparators(name string) string {
	for len(name) > len(filepath.VolumeName(name))+1 && os.IsPathSeparator(name[len(name)-1]) {
		name = name[:len(name)-1]
	}
	return name
}

func resolvedConfigurationParent(name string) (string, error) {
	parent, filename := filepath.Split(name)
	if filename == "" || filename == "." || filename == ".." {
		return "", fmt.Errorf("recall configuration path must name a file: %s", name)
	}
	return resolvedLocation(parent)
}

func equivalentDirs(a, b string) bool {
	first, firstErr := os.Stat(a)
	second, secondErr := os.Stat(b)
	if firstErr == nil && secondErr == nil && os.SameFile(first, second) {
		return true
	}
	x, err := resolvedLocation(a)
	if err != nil {
		return false
	}
	y, err := resolvedLocation(b)
	return err == nil && x == y
}

func insideLocation(name, root string) bool {
	if within(name, root) {
		return true
	}
	// Filesystem aliases can spell the same ancestor differently on macOS.
	parent, err := os.Stat(root)
	if err != nil {
		return false
	}
	for {
		if info, err := os.Stat(name); err == nil && os.SameFile(info, parent) {
			return true
		}
		if filepath.Dir(name) == name {
			return false
		}
		name = filepath.Dir(name)
	}
}

func directoryWithoutSymlinks(name, home string) error {
	for name != home {
		info, err := os.Lstat(name)
		if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			return fmt.Errorf("setup state directory %s must be a directory without symlinks", name)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(name)
		if parent == name {
			return fmt.Errorf("setup state path is outside the home directory")
		}
		name = parent
	}
	return nil
}

func (p *Plan) checkStorage() error {
	if err := directoryWithoutSymlinks(p.paths.backups, p.opts.Home); err != nil {
		return err
	}
	state, err := resolvedLocation(p.paths.state)
	if err != nil {
		return err
	}
	for _, agent := range []string{"codex", "claude"} {
		root := agentRoot(p.opts.Home, agent)
		if info, err := os.Stat(root); err == nil && !info.IsDir() {
			if slices.Contains(p.agents, agent) {
				return fmt.Errorf("agent skill root %s is not a directory", root)
			}
			continue
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			if slices.Contains(p.agents, agent) {
				return err
			}
			continue
		}
		resolved, err := resolvedLocation(root)
		if err != nil {
			if slices.Contains(p.agents, agent) {
				return err
			}
			continue
		}
		if insideLocation(state, resolved) || insideLocation(resolved, state) {
			return fmt.Errorf("setup state and backups must be outside agent discovery directories: %s", root)
		}
	}
	legacy := filepath.Join(p.opts.Home, ".codex", "skills")
	resolved, err := resolvedLocation(legacy)
	if err != nil {
		if slices.Contains(p.agents, "codex") {
			return err
		}
		resolved = legacy
	}
	if insideLocation(state, resolved) || insideLocation(resolved, state) {
		return fmt.Errorf("setup state and backups overlap legacy Codex skills")
	}
	if equivalentDirs(agentRoot(p.opts.Home, "codex"), agentRoot(p.opts.Home, "claude")) {
		return fmt.Errorf("Codex and Claude skill roots resolve to the same directory; separate them before setup")
	}
	if !p.opts.Remove && slices.Contains(p.agents, "codex") && equivalentDirs(legacy, agentRoot(p.opts.Home, "claude")) {
		return fmt.Errorf("legacy Codex and Claude skill roots resolve to the same directory; separate them before setup")
	}
	return nil
}

func (p *Plan) checkBackupSource(source string, original *identity) error {
	wouldMove := func(target string, requireResolved bool) (bool, error) {
		resolved, err := filepath.EvalSymlinks(target)
		if err != nil && requireResolved {
			return false, fmt.Errorf("resolve activation target %s: %w", target, err)
		}
		names := []string{target}
		if err == nil {
			names = append(names, resolved)
		}
		// Compare both namespaces so moving an ancestor or alias cannot hide data.
		for _, name := range normalized(names) {
			for {
				entry, err := snapshot(name)
				if err != nil {
					return false, err
				}
				if entry != nil && entry.Device == original.Device && entry.Inode == original.Inode {
					return true, nil
				}
				if filepath.Dir(name) == name {
					break
				}
				name = filepath.Dir(name)
			}
		}
		return false, nil
	}
	for _, skill := range p.progress.Skills {
		target := p.source.target(skill)
		moves, err := wouldMove(target, true)
		if err != nil {
			return err
		}
		if moves {
			return fmt.Errorf("backup of %s would relocate the activation source for %s; separate the skill roots before setup", source, target)
		}
	}
	if config := p.configuration.Path; config != "" {
		if _, err := os.Lstat(config); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect recall configuration before backup of %s: %w", source, err)
		} else if err == nil {
			names, err := configurationDependencies(config)
			if err != nil {
				return err
			}
			for _, name := range names {
				moves, err := wouldMove(name, false)
				if err != nil {
					return err
				}
				if moves {
					return fmt.Errorf("%w: backup of %s would relocate recall configuration %s; move the configuration outside the skill directory before setup", errConfigurationOverlap, source, config)
				}
			}
		}
	}
	return nil
}

// Keep every symlink dependency, not just the resolved endpoint: moving an
// intermediate link can break configuration whose endpoints are both outside.
func configurationDependencies(name string) ([]string, error) {
	names := []string{name}
	pending := strings.Split(name, string(filepath.Separator))
	current := string(filepath.Separator)
	links := 0
	for len(pending) != 0 {
		component := pending[0]
		pending = pending[1:]
		if component == "" || component == "." {
			continue
		}
		if component == ".." {
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, component)
		info, err := os.Lstat(next)
		if errors.Is(err, os.ErrNotExist) {
			return names, nil
		}
		if err != nil {
			return nil, fmt.Errorf("inspect recall configuration dependency %s: %w", next, err)
		}
		names = append(names, next)
		if info.Mode()&os.ModeSymlink == 0 {
			current = next
			continue
		}
		links++
		if links > 255 {
			return nil, fmt.Errorf("too many symlinks in recall configuration path %s", name)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return nil, err
		}
		if filepath.IsAbs(target) {
			current = string(filepath.Separator)
		}
		pending = append(strings.Split(target, string(filepath.Separator)), pending...)
	}
	return normalized(names), nil
}

func (p *Plan) checkProjectDuplicates(agent, skill string) {
	for _, root := range p.visibleProjectRoots(agent) {
		name := filepath.Join(root, skill)
		info, err := os.Lstat(name)
		if err == nil && info != nil {
			message := "project skill duplicates the selected user skill: " + name + "; disable or migrate it manually"
			if !slices.Contains(p.Problems, message) {
				p.Problems = append(p.Problems, message)
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			p.Problems = append(p.Problems, err.Error())
		}
	}
}

func (p *Plan) visibleProjectRoots(agent string) []string {
	if p.projectRoots == nil {
		p.projectRoots = map[string][]string{}
	}
	if roots, ok := p.projectRoots[agent]; ok {
		return roots
	}
	var result []string
	if filepath.IsAbs(p.opts.WorkingDir) {
		for dir := p.opts.WorkingDir; ; dir = filepath.Dir(dir) {
			roots := []string{filepath.Join(dir, ".claude", "skills")}
			if agent == "codex" {
				roots = []string{filepath.Join(dir, ".agents", "skills"), filepath.Join(dir, ".codex", "skills")}
			}
			for _, root := range roots {
				if equivalentDirs(root, agentRoot(p.opts.Home, agent)) || agent == "codex" && equivalentDirs(root, filepath.Join(p.opts.Home, ".codex", "skills")) {
					continue
				}
				result = append(result, root)
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	p.projectRoots[agent] = result
	return result
}
