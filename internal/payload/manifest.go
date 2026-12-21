// Package payload defines and verifies the installed binary and skill payload.
// It does not write personal configuration or activate skills.
package payload

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/gjoranv/daim/internal/rootfs"
)

const (
	SchemaVersion = 1
	ManifestPath  = "share/daim/manifest.json"
	BinaryPath    = "bin/daim"
	SkillsPath    = "share/daim/skills"
	ConfigPath    = "share/daim/config.example.yaml"
	// LicensePath holds daim's own license, and NoticesPath the license
	// notices of the modules linked into the executable, one directory per
	// module path. The notices travel with the binary, as their licenses ask.
	LicensePath = "share/daim/LICENSE"
	NoticesPath = "share/daim/licenses"
)

//go:embed supported-skills.json
var supportedSkillsJSON []byte

var supportedSkills = func() []string {
	var names []string
	if err := json.Unmarshal(supportedSkillsJSON, &names); err != nil {
		panic("invalid embedded supported-skills.json: " + err.Error())
	}
	return names
}()

// SupportedSkills returns a copy of the reviewed package inputs. Release
// assembly copies each entire directory from skills/, including every asset.
func SupportedSkills() []string {
	return slices.Clone(supportedSkills)
}

// Identity comes from the running executable's buildMetadata, never from
// executing the binary found in the package being inspected.
type Identity struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Dirty   bool   `json:"dirty"`
}

type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Manifest has a format version independent of the daim release version.
// Files contains every regular file in the payload except the manifest itself.
type Manifest struct {
	SchemaVersion int      `json:"schema_version"`
	BuildKind     string   `json:"build_kind"`
	Identity      Identity `json:"identity"`
	Skills        []string `json:"skills"`
	Files         []File   `json:"files"`
}

var (
	commitPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	hashPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Read rejects unknown fields, duplicate JSON keys, trailing JSON, and invalid
// inventory paths before the caller uses a path to access package files.
func Read(data []byte) (*Manifest, error) {
	keys := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueValue(keys); err != nil {
		return nil, fmt.Errorf("manifest JSON: %w", err)
	}
	if _, err := keys.Token(); err != io.EOF {
		return nil, fmt.Errorf("manifest JSON: expected one object")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return nil, fmt.Errorf("manifest JSON: %w", err)
	}
	if err := manifest.validate(); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func (m *Manifest) validate() error {
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported manifest schema_version %d; want %d", m.SchemaVersion, SchemaVersion)
	}
	if m.BuildKind != "release" && m.BuildKind != "development" {
		return fmt.Errorf("manifest build_kind must be release or development")
	}
	if strings.TrimSpace(m.Identity.Version) != m.Identity.Version || m.Identity.Version == "" || m.Identity.Version == "unknown" || m.Identity.Version == "(devel)" {
		return fmt.Errorf("manifest identity.version must name the release or development build")
	}
	if !commitPattern.MatchString(m.Identity.Commit) {
		return fmt.Errorf("manifest identity.commit must be a full lowercase Git commit hash")
	}
	if m.BuildKind == "release" && (m.Identity.Dirty || m.Identity.Version == "dev") {
		return fmt.Errorf("release payload requires a clean, versioned build")
	}
	supported := SupportedSkills()
	seenSkills := map[string]bool{}
	for _, skill := range m.Skills {
		if !slices.Contains(supported, skill) || seenSkills[skill] {
			return fmt.Errorf("unsupported or duplicate skill %q", skill)
		}
		seenSkills[skill] = true
	}
	if len(seenSkills) != len(supported) {
		return fmt.Errorf("manifest must contain all supported skills: %s", strings.Join(supported, ", "))
	}
	seenFiles := map[string]bool{}
	for _, file := range m.Files {
		if !validPath(file.Path) {
			return fmt.Errorf("manifest path %q must be a clean package-relative slash path", file.Path)
		}
		if seenFiles[file.Path] {
			return fmt.Errorf("duplicate manifest path %q", file.Path)
		}
		seenFiles[file.Path] = true
		if !allowedFile(file.Path, supported) {
			return fmt.Errorf("manifest path %q is outside the supported payload", file.Path)
		}
		if !hashPattern.MatchString(file.SHA256) {
			return fmt.Errorf("manifest path %q requires a lowercase SHA-256 digest", file.Path)
		}
	}
	required := []string{BinaryPath, ConfigPath, LicensePath}
	for _, skill := range supported {
		required = append(required, path.Join(SkillsPath, skill, "SKILL.md"))
	}
	for _, name := range required {
		if !seenFiles[name] {
			return fmt.Errorf("manifest is missing required file %q", name)
		}
	}
	return nil
}

func validPath(name string) bool {
	return name != "." && name != "" && !strings.ContainsAny(name, "\\:\x00") &&
		!path.IsAbs(name) && path.Clean(name) == name && name != ".." && !strings.HasPrefix(name, "../")
}

func allowedFile(name string, supported []string) bool {
	if name == BinaryPath || name == ConfigPath || name == LicensePath || strings.HasPrefix(name, NoticesPath+"/") {
		return true
	}
	for _, skill := range supported {
		if strings.HasPrefix(name, SkillsPath+"/"+skill+"/") {
			return true
		}
	}
	return false
}

// uniqueValue checks duplicate keys at every object depth. encoding/json would
// otherwise accept the last occurrence, making a manifest ambiguous to readers.
func uniqueValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, container := token.(json.Delim)
	if !container {
		return nil
	}
	seen := map[string]bool{}
	for decoder.More() {
		if delim == '{' {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok {
				return fmt.Errorf("expected an object key")
			}
			if seen[key] {
				return fmt.Errorf("duplicate key %q", key)
			}
			seen[key] = true
		}
		if err := uniqueValue(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

// Package retains the supplied stable Prefix for activation. ResolvedPrefix is
// used only for verification; linking through it would pin skills to a Cellar
// version that Homebrew may remove during cleanup.
type Package struct {
	Prefix         string
	ResolvedPrefix string
	Manifest       Manifest
}

// Verify checks the package inventory, hashes, and running executable identity.
// executable is supplied by the CLI using os.Executable. A byte-identical copy
// may run from another path; matching version strings alone are insufficient.
func Verify(prefix, executable string, running Identity) (*Package, error) {
	return verifyWithWalk(prefix, executable, running, fs.WalkDir)
}

func verifyWithWalk(prefix, executable string, running Identity, walk func(fs.FS, string, fs.WalkDirFunc) error) (*Package, error) {
	if !filepath.IsAbs(prefix) {
		return nil, fmt.Errorf("package prefix must be absolute")
	}
	prefix = filepath.Clean(prefix)
	resolved, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return nil, fmt.Errorf("resolve package prefix %s: %w", prefix, err)
	}
	root, err := rootfs.OpenRoot(resolved)
	if err != nil {
		return nil, fmt.Errorf("open package prefix: %w", err)
	}
	defer root.Close()
	manifestFile, err := regularFile(root, ManifestPath)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(manifestFile)
	manifestFile.Close()
	if err != nil {
		return nil, fmt.Errorf("read package manifest: %w", err)
	}
	manifest, err := Read(data)
	if err != nil {
		return nil, err
	}
	if running != manifest.Identity {
		return nil, fmt.Errorf("running binary identity %+v differs from payload identity %+v; run the matching packaged binary", running, manifest.Identity)
	}
	expected := map[string]string{}
	for _, file := range manifest.Files {
		expected[file.Path] = file.SHA256
		opened, err := regularFile(root, file.Path)
		if err != nil {
			return nil, err
		}
		if err := checkHash(opened, file.SHA256); err != nil {
			return nil, err
		}
	}
	// Start at the package root to observe the literal spelling of bin/daim
	// and the share/daim ancestors too. Skip directories outside the inventory.
	seen := map[string]bool{}
	err = walk(rootfs.New(root), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == "." || name == "bin" || name == "share" {
			if !entry.IsDir() {
				return fmt.Errorf("payload parent %s is not a directory", name)
			}
			return nil
		}
		if name != BinaryPath && name != "share/daim" && !strings.HasPrefix(name, "share/daim/") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("payload symlinks are not supported: %s", name)
		}
		if entry.IsDir() {
			if name == "share/daim" || name == SkillsPath || name == NoticesPath || strings.HasPrefix(name, NoticesPath+"/") {
				return nil
			}
			for _, skill := range manifest.Skills {
				skillRoot := SkillsPath + "/" + skill
				if name == skillRoot || strings.HasPrefix(name, skillRoot+"/") {
					return nil
				}
			}
			return fmt.Errorf("unsupported payload directory %q", name)
		}
		if name != ManifestPath && expected[name] == "" {
			return fmt.Errorf("unlisted payload file %q", name)
		}
		seen[name] = true
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("check payload inventory: %w", err)
	}
	// A case-insensitive or normalization-insensitive open can resolve a path
	// absent from directory entries. Require every manifest spelling to exist.
	for _, file := range manifest.Files {
		if !seen[file.Path] {
			return nil, fmt.Errorf("manifest path %q has no exact filesystem entry", file.Path)
		}
	}
	runningFile, err := rootfs.OpenRegular(os.OpenFile, executable)
	if err != nil {
		return nil, fmt.Errorf("open running executable: %w", err)
	}
	if err := checkHash(runningFile, expected[BinaryPath]); err != nil {
		return nil, fmt.Errorf("running executable does not match the packaged binary: %w", err)
	}
	return &Package{Prefix: prefix, ResolvedPrefix: resolved, Manifest: *manifest}, nil
}

func regularFile(root *os.Root, name string) (*os.File, error) {
	return regularFileWithStat(root, name, root.Lstat)
}

func regularFileWithStat(root *os.Root, name string, lstat func(string) (os.FileInfo, error)) (*os.File, error) {
	filename := ""
	parts := strings.Split(name, "/")
	for i, part := range parts {
		filename = path.Join(filename, part)
		info, err := lstat(filename)
		if err != nil {
			return nil, fmt.Errorf("payload file %s: %w", name, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("payload path %s contains a symlink: %s", name, filename)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, fmt.Errorf("payload parent %s is not a directory", filename)
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("payload file %s is not a regular file", name)
		}
	}
	// Root confines the open even if a path component changes after Lstat.
	return rootfs.OpenRegular(root.OpenFile, name)
}

func checkHash(file *os.File, expected string) error {
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", file.Name())
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return fmt.Errorf("hash %s: %w", file.Name(), err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected {
		return fmt.Errorf("SHA-256 mismatch for %s", file.Name())
	}
	return nil
}
