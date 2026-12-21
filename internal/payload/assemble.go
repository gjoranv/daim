package payload

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Build describes the inputs of one package. Checkout is a daim repository
// root supplying skills/, config.example.yaml, and LICENSE; Executable holds
// the final binary bytes, which are copied unchanged so that their digest
// stays valid. Notices lists the modules linked into the executable, whose
// license notices the package carries.
type Build struct {
	Checkout   string
	Executable string
	Kind       string
	Identity   Identity
	Notices    []Module
}

// Module is one module linked into the executable: its module path and the
// directory holding its source, such as its directory in the module cache.
type Module struct {
	Path string
	Dir  string
}

// noticePrefixes name the files of a module's root directory that carry its
// license terms, matched case-insensitively.
var noticePrefixes = []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS"}

// Assemble writes a complete package prefix at dest, which must not exist. It
// copies each supported skill directory in full, never harvesting files from
// an agent installation, and inventories every copied file in the manifest.
//
// Verify cannot notice a source file missing from both the package and its
// inventory, so Assemble also compares the result with its sources, and then
// verifies the package with its own binary as the running executable.
func Assemble(build Build, dest string) (*Manifest, error) {
	if _, err := os.Lstat(dest); err == nil {
		return nil, fmt.Errorf("package destination %s already exists", dest)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	sources := map[string]string{
		BinaryPath:  build.Executable,
		ConfigPath:  filepath.Join(build.Checkout, "config.example.yaml"),
		LicensePath: filepath.Join(build.Checkout, "LICENSE"),
	}
	for _, module := range build.Notices {
		if err := addNotices(sources, module); err != nil {
			return nil, err
		}
	}
	var dirs []string
	for _, skill := range SupportedSkills() {
		root := filepath.Join(build.Checkout, "skills", skill)
		info, err := os.Lstat(root)
		if err != nil {
			return nil, fmt.Errorf("supported skill %s: %w", skill, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("supported skill %s is not a directory: %s", skill, root)
		}
		err = filepath.WalkDir(root, func(filename string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(root, filename)
			if err != nil {
				return err
			}
			name := path.Join(SkillsPath, skill, filepath.ToSlash(rel))
			switch {
			case entry.IsDir():
				dirs = append(dirs, name)
			case entry.Type().IsRegular():
				sources[name] = filename
			default:
				return fmt.Errorf("skill source %s is not a regular file or directory", filename)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	// Directories are created explicitly so that empty supporting directories
	// survive, as the contract permits.
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(dest, filepath.FromSlash(dir)), 0755); err != nil {
			return nil, err
		}
	}
	var files []File
	for name, source := range sources {
		digest, err := copyFile(source, filepath.Join(dest, filepath.FromSlash(name)), name == BinaryPath)
		if err != nil {
			return nil, err
		}
		files = append(files, File{Path: name, SHA256: digest})
	}
	slices.SortFunc(files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		BuildKind:     build.Kind,
		Identity:      build.Identity,
		Skills:        SupportedSkills(),
		Files:         files,
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if _, err := Read(data); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dest, ManifestPath), data, 0644); err != nil {
		return nil, err
	}
	if err := compareSources(dest, files, sources); err != nil {
		return nil, err
	}
	if _, err := Verify(dest, filepath.Join(dest, BinaryPath), build.Identity); err != nil {
		return nil, fmt.Errorf("assembled package fails verification: %w", err)
	}
	return &manifest, nil
}

// addNotices adds the license files in the root of a module's directory to
// the package sources, under the module's path. A module without any is an
// error, since its license terms would otherwise be missing from the package.
func addNotices(sources map[string]string, module Module) error {
	entries, err := os.ReadDir(module.Dir)
	if err != nil {
		return fmt.Errorf("license notices of %s: %w", module.Path, err)
	}
	found := false
	for _, entry := range entries {
		upper := strings.ToUpper(entry.Name())
		if !entry.Type().IsRegular() || !slices.ContainsFunc(noticePrefixes, func(prefix string) bool { return strings.HasPrefix(upper, prefix) }) {
			continue
		}
		name := path.Join(NoticesPath, module.Path, entry.Name())
		if !validPath(name) || !strings.HasPrefix(name, NoticesPath+"/") {
			return fmt.Errorf("module path %q cannot name a notice directory", module.Path)
		}
		sources[name] = filepath.Join(module.Dir, entry.Name())
		found = true
	}
	if !found {
		return fmt.Errorf("module %s has no license file in %s", module.Path, module.Dir)
	}
	return nil
}

// compareSources rehashes every source and every assembled file, and requires
// the assembled tree to contain exactly the inventoried files and manifest.
func compareSources(dest string, files []File, sources map[string]string) error {
	if len(files) != len(sources) {
		return fmt.Errorf("inventory has %d files for %d sources", len(files), len(sources))
	}
	for _, file := range files {
		source, ok := sources[file.Path]
		if !ok {
			return fmt.Errorf("inventory path %s has no source", file.Path)
		}
		for _, filename := range []string{source, filepath.Join(dest, filepath.FromSlash(file.Path))} {
			digest, err := hashFile(filename)
			if err != nil {
				return err
			}
			if digest != file.SHA256 {
				return fmt.Errorf("%s does not match the inventory digest for %s", filename, file.Path)
			}
		}
	}
	count := 0
	err := filepath.WalkDir(dest, func(filename string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		count++
		return nil
	})
	if err != nil {
		return err
	}
	if count != len(files)+1 {
		return fmt.Errorf("assembled package has %d files; want %d inventoried files and the manifest", count, len(files))
	}
	return nil
}

func copyFile(source, target string, executable bool) (string, error) {
	// Lstat first: a symlinked source would otherwise be copied as its target.
	info, err := os.Lstat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("package source %s is not a regular file", source)
	}
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	// Preserve the executable bit of supporting assets; the binary always has it.
	mode := os.FileMode(0644)
	if executable || info.Mode()&0100 != 0 {
		mode = 0755
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return "", err
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, digest), in); err != nil {
		out.Close()
		return "", fmt.Errorf("copy %s: %w", source, err)
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func hashFile(filename string) (string, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}
