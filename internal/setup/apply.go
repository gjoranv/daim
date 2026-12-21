package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
)

// Apply revalidates the planned changes under a process lock. Interruptions
// before the success-record commit retain the prior successful revisions.
func (p *Plan) Apply() error {
	return p.ApplyContext(context.Background(), io.Discard)
}

// ApplyContext reports acquisition progress and cancels its Git processes when
// ctx is interrupted. Activation commits independently before acquisition.
// Cancellation is observed after activation's durable commit.
func (p *Plan) ApplyContext(ctx context.Context, progress io.Writer) error {
	if err := p.applyActivation(); err != nil {
		return err
	}
	p.activationApplied = !p.Inactive
	if p.opts.Remove || p.pending != nil || p.finished != nil {
		return nil
	}
	if err := p.applyConfiguration(ctx, progress); err != nil {
		p.configuration.Err = err
		outcome := "no skill activation was needed"
		if p.activationApplied {
			outcome = "skill activation committed"
		}
		if errors.Is(err, errDefaultSourceUnavailable) {
			return fmt.Errorf("%s; recall configuration incomplete: %w", outcome, err)
		}
		if errors.Is(err, errAmbiguousCheckouts) {
			return fmt.Errorf("%s; recall configuration failed: %w", outcome, err)
		}
		return fmt.Errorf("%s; recall configuration failed: %w; correct the configuration problem and run daim setup again", outcome, err)
	}
	return nil
}

func (p *Plan) applyActivation() error {
	if p.Inactive && p.finished == nil {
		return nil
	}
	if len(p.Problems) != 0 {
		return fmt.Errorf("setup has unresolved conflicts; no changes applied")
	}
	if err := p.checkConfigurationOverlap(); err != nil {
		return err
	}
	// Full preflight rejects stale decisions before creating state or a lock.
	checked, err := previewWithHooks(p.opts, p.progress.ID, p.hooks)
	if err != nil {
		return err
	}
	if !p.sameDecisions(checked) {
		return fmt.Errorf("setup changed since preview; run setup again to inspect the new plan")
	}
	if err := p.checkConfigurationOverlap(); err != nil {
		return err
	}
	if err := mkdirDurable(p.paths.state, 0700); err != nil {
		return err
	}
	lock, err := lockFile(p.paths.lock)
	if err != nil {
		return err
	}
	defer lock.Close()
	fresh, err := previewWithHooks(p.opts, p.progress.ID, p.hooks)
	if err != nil {
		return err
	}
	if !p.sameDecisions(fresh) {
		return fmt.Errorf("setup changed since preview; run setup again to inspect the new plan")
	}
	if err := p.checkConfigurationOverlap(); err != nil {
		return err
	}
	if fresh.finished != nil {
		if err := os.Remove(fresh.paths.pending); err != nil {
			return err
		}
		if err := syncDir(fresh.paths.state); err != nil {
			return err
		}
	}
	if fresh.Inactive {
		return nil
	}
	return fresh.applyLocked()
}

func (p *Plan) sameDecisions(other *Plan) bool {
	return len(other.Problems) == 0 && reflect.DeepEqual(p.actions, other.actions) && reflect.DeepEqual(p.before, other.before) &&
		reflect.DeepEqual(p.pending, other.pending) && reflect.DeepEqual(p.finished, other.finished) && reflect.DeepEqual(p.after, other.after) && p.pathBin == other.pathBin && p.resolved == other.resolved
}

func (p *Plan) applyLocked() (failure error) {
	defer func() {
		var interrupted simulatedCrash
		if failure != nil && p.pending == nil && !p.changed && !p.uncertain && !errors.As(failure, &interrupted) {
			if err := p.clearUnchangedAttempt(); err != nil {
				failure = errors.Join(failure, err)
			}
		}
	}()
	// A recovered rename may have crashed before either parent was synced.
	// Complete that durability work before journaling its completion.
	for _, move := range p.evidence().Backups {
		if !move.Done {
			continue
		}
		if err := checkSnapshot(move.Destination, &move.Original); err != nil {
			return err
		}
		for _, dir := range []string{filepath.Dir(move.Source), filepath.Dir(move.Destination)} {
			if err := p.syncExistingDir(dir); err != nil {
				return err
			}
		}
	}
	p.progress.Ready = false
	p.progress.After = &p.after
	if err := writeJSON(p.paths.pending, &p.progress, p.pending == nil); err != nil {
		return err
	}
	if err := p.interrupt("after-intent"); err != nil {
		return err
	}
	for _, item := range p.actions {
		switch item.kind {
		case "keep", "forget missing", "preserve":
			if err := checkSnapshot(item.path, item.expected); err != nil {
				return err
			}
		case "backup":
			if err := p.moveBackup(item); err != nil {
				return err
			}
		case "link":
			if err := mkdirDurable(filepath.Dir(item.path), 0755); err != nil {
				return err
			}
			if err := p.mutationResult(os.Symlink(item.link.Target, item.path)); err != nil {
				return err
			}
			if err := p.interrupt("after-link-create"); err != nil {
				return err
			}
			got, err := snapshot(item.path)
			if err != nil || got == nil || got.Target != item.link.Target {
				return fmt.Errorf("new activation link changed at %s: %v", item.path, err)
			}
			p.recordCreation(item.link, *got)
			if err := p.syncAppliedDir(filepath.Dir(item.path)); err != nil {
				if saved := writeJSON(p.paths.pending, &p.progress, false); saved != nil {
					return errors.Join(err, fmt.Errorf("could not save post-create identity: %w", saved))
				}
				return err
			}
		case "remove":
			if err := checkSnapshot(item.path, item.expected); err != nil {
				return err
			}
			if err := p.mutationResult(os.Remove(item.path)); err != nil {
				return err
			}
			if err := p.interrupt("after-link-remove"); err != nil {
				return err
			}
			if err := p.syncAppliedDir(filepath.Dir(item.path)); err != nil {
				return err
			}
		}
		if err := writeJSON(p.paths.pending, &p.progress, false); err != nil {
			return err
		}
		if err := p.interrupt("after-progress"); err != nil {
			return err
		}
	}
	if err := p.interrupt("before-record"); err != nil {
		return err
	}
	// A non-cooperating editor must not have changed the ownership record.
	current, err := p.paths.readRecord()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, p.before) {
		return fmt.Errorf("ownership record changed during setup; recovery journal retained")
	}
	if !p.opts.Remove {
		for _, item := range p.progress.Created {
			if err := checkSnapshot(item.Link.Destination, &item.Identity); err != nil {
				return err
			}
		}
	}
	if err := p.syncRecoveryDirs(); err != nil {
		return err
	}
	p.progress.Ready = true
	if err := writeJSON(p.paths.pending, &p.progress, false); err != nil {
		return err
	}
	if err := p.interrupt("after-ready"); err != nil {
		return err
	}
	// writeJSON can return a knownNoChange error after the record rename succeeds.
	p.uncertain = true
	if err := p.mutationResult(writeJSON(p.paths.record, &p.after, p.before == nil)); err != nil {
		return err
	}
	if err := p.interrupt("after-record"); err != nil {
		return err
	}
	if err := os.Remove(p.paths.pending); err != nil {
		return err
	}
	return syncDir(p.paths.state)
}

func (p *Plan) recordCreation(link Link, id identity) {
	for i, item := range p.progress.Created {
		if item.Link.Destination == link.Destination {
			p.progress.Created[i] = created{Link: link, Identity: id}
			return
		}
	}
	p.progress.Created = append(p.progress.Created, created{Link: link, Identity: id})
}

func (p *Plan) moveBackup(item action) error {
	if err := directoryWithoutSymlinks(filepath.Dir(item.backup), p.opts.Home); err != nil {
		return err
	}
	if err := mkdirDurable(filepath.Dir(item.backup), 0700); err != nil {
		return err
	}
	if err := checkSnapshot(item.path, item.expected); err != nil {
		return err
	}
	if err := p.mutationResult(renameExclusive(item.path, item.backup)); err != nil {
		return fmt.Errorf("backup move %s -> %s failed without replacing the destination: %w", item.path, item.backup, err)
	}
	if err := p.interrupt("after-backup-rename"); err != nil {
		return err
	}
	if err := p.syncAppliedDir(filepath.Dir(item.path)); err != nil {
		return err
	}
	if err := p.syncAppliedDir(filepath.Dir(item.backup)); err != nil {
		return err
	}
	for i, move := range p.progress.Backups {
		if move.Destination == item.backup {
			p.progress.Backups[i].Done = true
		}
	}
	return nil
}

func (p *Plan) interrupt(point string) error {
	if p.hooks.checkpoint != nil {
		if err := p.hooks.checkpoint(point); err != nil {
			return simulatedCrash{err}
		}
	}
	return nil
}

type simulatedCrash struct{ error }

func (p *Plan) syncAppliedDir(name string) error {
	if p.hooks.syncDirectory != nil {
		return p.hooks.syncDirectory(name)
	}
	return syncDir(name)
}

// syncRecoveryDirs syncs parent directories before any operation is marked ready.
// It includes journaled changes even when recovery schedules no further action.
func (p *Plan) syncRecoveryDirs() error {
	var dirs []string
	for _, item := range p.actions {
		dirs = append(dirs, filepath.Dir(item.path))
	}
	evidence := p.evidence()
	for _, record := range []*Record{p.before, evidence.After} {
		if record != nil {
			for _, link := range record.Links {
				dirs = append(dirs, filepath.Dir(link.Destination))
			}
		}
	}
	for _, link := range evidence.Creates {
		dirs = append(dirs, filepath.Dir(link.Destination))
	}
	for _, item := range evidence.Created {
		dirs = append(dirs, filepath.Dir(item.Link.Destination))
	}
	for _, dir := range normalized(dirs) {
		if err := p.syncExistingDir(dir); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) syncExistingDir(name string) error {
	for {
		err := p.syncAppliedDir(name)
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(name) == name {
			return err
		}
		name = filepath.Dir(name)
	}
}

func (p *Plan) mutationResult(err error) error {
	if err == nil {
		p.changed = true
	} else if !knownNoChange(err) {
		p.uncertain = true
	}
	return err
}

func knownNoChange(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist)
}

func (p *Plan) clearUnchangedAttempt() error {
	current, err := p.paths.readJournal()
	if err != nil {
		return fmt.Errorf("cannot safely clear failed-operation journal: %w", err)
	}
	if current == nil {
		return nil
	}
	if !reflect.DeepEqual(current, &p.progress) {
		return fmt.Errorf("failed-operation journal changed; preserve %s", p.paths.pending)
	}
	record, err := p.paths.readRecord()
	if err != nil || !reflect.DeepEqual(record, p.before) {
		return fmt.Errorf("successful record changed; preserve failed-operation journal %s", p.paths.pending)
	}
	if err := os.Remove(p.paths.pending); err != nil {
		return fmt.Errorf("clear failed-operation journal %s: %w", p.paths.pending, err)
	}
	if err := syncDir(p.paths.state); err != nil {
		return fmt.Errorf("failed-operation journal removal is not durable: %w", err)
	}
	return nil
}
