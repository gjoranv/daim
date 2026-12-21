package setup

import (
	"fmt"
	"os"
	"reflect"
	"slices"
)

func cloneJournal(original *journal) *journal {
	copy := *original
	copy.Backups = slices.Clone(original.Backups)
	copy.Created = slices.Clone(original.Created)
	copy.Creates = slices.Clone(original.Creates)
	copy.CancelledMoves = slices.Clone(original.CancelledMoves)
	if original.CancelledActivation != nil {
		copy.CancelledActivation = cloneJournal(original.CancelledActivation)
	}
	return &copy
}

func (p *Plan) evidence() *journal {
	if p.progress.CancelledActivation != nil {
		return p.progress.CancelledActivation
	}
	return &p.progress
}

func appendUniqueLink(links []Link, link Link) []Link {
	for _, old := range links {
		if old.Destination == link.Destination {
			return links
		}
	}
	return append(links, link)
}

func (p *Plan) checkCancellation(owned map[string]Link) error {
	evidence := p.evidence()
	creates := evidence.Creates
	if evidence.SchemaVersion == 1 && evidence.After != nil {
		for _, link := range evidence.After.Links {
			committed := false
			if evidence.Before != nil {
				for _, old := range evidence.Before.Links {
					committed = committed || old.Destination == link.Destination && old.Target == link.Target
				}
			}
			if !committed {
				creates = append(creates, link)
			}
		}
	}
	for _, link := range creates {
		got, err := snapshot(link.Destination)
		if err != nil {
			return err
		}
		if got == nil || os.FileMode(got.Mode)&os.ModeSymlink == 0 {
			if _, recorded := owned[link.Destination]; got != nil && !recorded {
				p.actions = append(p.actions, action{kind: "preserve", link: link, path: link.Destination, expected: got})
			}
			continue
		}
		if old, ok := owned[link.Destination]; ok && got.Target == old.Target {
			continue
		}
		known := false
		for _, item := range evidence.Created {
			known = known || item.Link.Destination == link.Destination
		}
		for _, move := range evidence.Backups {
			known = known || move.Source == link.Destination && reflect.DeepEqual(got, &move.Original)
		}
		if !known {
			return manualRecovery(p.paths, "unrecorded activation link at "+link.Destination+" has no durable post-create identity")
		}
		if _, recorded := owned[link.Destination]; !recorded {
			p.actions = append(p.actions, action{kind: "preserve", link: link, path: link.Destination, expected: got})
		}
	}
	return nil
}

func (p *Plan) activationError(err error) error {
	if p.pending != nil {
		return fmt.Errorf("%w; pending activation can be cancelled with daim setup --remove", err)
	}
	return err
}

func manualRecovery(paths paths, detail string) error {
	return fmt.Errorf("%s; preserve ownership record %s, journal %s, and backups %s; recover manually using docs/setup.md#recover-manually-without-losing-evidence before retrying --remove", detail, paths.record, paths.pending, paths.backups)
}

func recoveryCommand(pending *journal) string {
	if pending.Selection.Remove {
		return "daim setup --remove"
	}
	if pending.Selection.Source.Kind == "checkout" {
		return "daim setup --checkout " + quotePath(pending.Selection.Source.Root)
	}
	return "daim setup --package " + quotePath(pending.Selection.Source.Root)
}
