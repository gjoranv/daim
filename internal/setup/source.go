package setup

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gjoranv/daim/internal/payload"
	"github.com/gjoranv/daim/internal/rootfs"
)

type activationSource struct {
	Kind string `json:"kind"`
	Root string `json:"root"`
}

func (s activationSource) valid() bool {
	return (s.Kind == "package" || s.Kind == "checkout") && filepath.IsAbs(s.Root) && filepath.Clean(s.Root) == s.Root
}

func (s activationSource) target(skill string) string {
	if s.Kind == "checkout" {
		return filepath.Join(s.Root, "skills", skill)
	}
	return filepath.Join(s.Root, payload.SkillsPath, skill)
}

func selectedSource(opts Options) (activationSource, error) {
	if opts.Remove {
		return activationSource{}, nil
	}
	if opts.Prefix == "" && opts.Checkout == "" {
		prefix, err := inferPackage(opts.Executable)
		return activationSource{Kind: "package", Root: prefix}, err
	}
	if opts.Checkout == "" {
		s := activationSource{Kind: "package", Root: opts.Prefix}
		if !s.valid() {
			return s, fmt.Errorf("activation requires an absolute, clean package prefix")
		}
		return s, nil
	}
	if !filepath.IsAbs(opts.Checkout) || filepath.Clean(opts.Checkout) != opts.Checkout {
		return activationSource{}, fmt.Errorf("activation requires an absolute, clean checkout path")
	}
	root, err := filepath.EvalSymlinks(opts.Checkout)
	if err != nil {
		return activationSource{}, fmt.Errorf("resolve development checkout: %w", err)
	}
	return activationSource{Kind: "checkout", Root: root}, nil
}

func validateCheckout(root string) ([]string, error) {
	return validateCheckoutWithWalk(root, fs.WalkDir)
}

func validateCheckoutWithWalk(root string, walk func(fs.FS, string, fs.WalkDirFunc) error) ([]string, error) {
	command := exec.Command("git", "-C", root, "rev-parse", "--show-toplevel")
	// A caller's Git overrides must not substitute another repository.
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "GIT_") {
			command.Env = append(command.Env, variable)
		}
	}
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("inspect development checkout %s with git: %w", root, err)
	}
	if !equivalentDirs(strings.TrimSuffix(string(output), "\n"), root) {
		return nil, fmt.Errorf("--checkout must name the Git checkout root, not a subdirectory")
	}
	dir, err := rootfs.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	data, err := rootfs.ReadFile(dir, "go.mod")
	if err != nil {
		return nil, fmt.Errorf("read development checkout go.mod: %w", err)
	}
	module := ""
	for _, line := range strings.Split(string(data), "\n") {
		words := strings.Fields(line)
		if len(words) >= 2 && words[0] == "module" {
			module = strings.Trim(words[1], `"`)
			break
		}
	}
	if module != "github.com/gjoranv/daim" {
		return nil, fmt.Errorf("development checkout must identify the github.com/gjoranv/daim module")
	}
	data, err = rootfs.ReadFile(dir, "internal/payload/supported-skills.json")
	if err != nil {
		return nil, fmt.Errorf("read development checkout supported skills: %w", err)
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return nil, fmt.Errorf("read development checkout supported skills: %w", err)
	}
	want := payload.SupportedSkills()
	ordered := slices.Clone(names)
	slices.Sort(ordered)
	if !slices.Equal(ordered, normalized(want)) {
		return nil, fmt.Errorf("development checkout supported skills differ from this CLI; rebuild/install the matching CLI")
	}
	info, err := dir.Lstat("skills")
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("development checkout skills must be a real directory: %v", err)
	}
	for _, name := range want {
		skillRoot := "skills/" + name
		info, err := dir.Lstat(skillRoot)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("development skill %s must be a directory without symlinks: %v", name, err)
		}
		err = walk(rootfs.New(dir), skillRoot, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if path == skillRoot && !info.IsDir() || !info.IsDir() && !info.Mode().IsRegular() {
				return fmt.Errorf("development skill path %s must be a regular file or directory without symlinks", path)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("validate development skill %s: %w", name, err)
		}
		info, err = dir.Lstat(skillRoot + "/SKILL.md")
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("development skill %s requires a regular SKILL.md: %v", name, err)
		}
	}
	return want, nil
}
