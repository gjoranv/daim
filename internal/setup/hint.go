package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/gjoranv/daim/internal/payload"
)

// Hint reports local setup work without loading a payload or changing state.
// Release provenance is deliberately absent from this compatibility check.
// The running executable decides whether a bare daim setup can apply when no
// setup state exists yet.
func Hint(home, executable string) string {
	p := userPaths(home)
	record, err := p.readRecord()
	if err != nil {
		return "setup state needs attention: " + err.Error()
	}
	pending, err := p.readJournal()
	if err != nil {
		return "setup recovery needs attention: " + err.Error()
	}
	if pending != nil && pending.Ready && reflect.DeepEqual(record, pending.After) {
		pending = nil
	}
	if pending != nil {
		command := recoveryCommand(pending)
		if !pending.Selection.Remove {
			if _, err := os.Stat(pending.Selection.Source.Root); err != nil {
				return fmt.Sprintf("pending activation source %s is unavailable: %v; restore it before running %s, or cancel with daim setup --remove", pending.Selection.Source.Root, err, command)
			}
		}
		return "unfinished setup; run " + command
	}
	if record != nil && len(record.Links) == 0 {
		return ""
	}
	if record == nil {
		// Without setup state, only a packaged binary can be set up by a
		// bare daim setup. A binary built from source may have its skills
		// linked by hand, so it gets no hint unless its package is damaged.
		packaged, err := packagedInstallation(executable)
		if err != nil {
			return "packaged daim needs attention: " + err.Error()
		}
		if !packaged {
			return ""
		}
	}
	command := "daim setup"
	if record != nil {
		for _, link := range record.Links {
			if link.Source.Kind == "checkout" {
				command += " --checkout " + quotePath(link.Source.Root)
				break
			}
		}
	}
	supported := payload.SupportedSkills()
	if record != nil {
		for _, link := range record.Links {
			if !slices.Contains(supported, link.Skill) {
				return "retired skill links need review; run " + command
			}
		}
	}
	agents, _ := discoverAgents(home)
	if record == nil && len(agents) != 0 {
		return "setup has not completed; run " + command
	}
	for _, agent := range agents {
		for _, skill := range supported {
			name := filepath.Join(agentRoot(home, agent), skill, "SKILL.md")
			info, err := os.Stat(name)
			if os.IsNotExist(err) {
				return "supported skills are missing; run " + command
			}
			if err != nil {
				return fmt.Sprintf("cannot inspect %s: %v; run %s", name, err, command)
			}
			if !info.Mode().IsRegular() {
				return "supported skills are missing; run " + command
			}
		}
	}
	return ""
}

func quotePath(path string) string {
	return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}

// packagedInstallation reports whether the executable runs from a Homebrew
// keg. A keg layout whose opt link does not lead back to it is reported as an
// error rather than treated as a binary built from source. It only resolves
// links and inspects two directories.
func packagedInstallation(executable string) (bool, error) {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return false, nil
	}
	if _, _, ok := homebrewKeg(resolved); !ok {
		return false, nil
	}
	if _, err := inferPackage(executable); err != nil {
		return true, err
	}
	return true, nil
}
