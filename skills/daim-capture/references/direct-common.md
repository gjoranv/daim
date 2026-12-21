# Direct common capture

Follow this procedure after the operator chooses the direct-common route in `SKILL.md`'s Operating mode. It writes
straight to the common bundle through a branch and a PR; personal capture never needs it.

The evidence question waits until the audit loop ends (step 5 below), so the operator checks the text that will be
published. Then ask about every entry separately:

```text
For [entry], have you checked its listed `sources` or `resource`? Instead, for
a self-sourced normative or process entry, does it accurately state the intended
rule or decision?
```

The routing answer selects the common bundle. An explicit yes for an entry
verifies only that entry. Record it as `verified.by` with the operator id that
`SKILL.md`'s "Provenance (every entry)" defines. A
general capture request, a taxonomy route, or a request to share later is not
enough. Keep unverified entries in the personal bundle for promotion.

After that explicit choice:

1. Keep related entries together in one PR. Do not use this route for an ambiguous, private, autonomous, or
   non-team-relevant capture.
2. In the common bundle checkout, stop if the worktree is not clean, or if it has no `origin` remote: this route
   publishes through a PR. Fetch `origin`, refresh and read its default branch as `SKILL.md`'s "Synchronize managed
   bundles" does, and stop if it is unknown. Start a new descriptive branch from that remote default
   branch. The branch must not be the default branch.
3. Write the entries and catalogs. Add a `log.md` milestone only when the
   capture qualifies under the shared write step's milestone rule. Preserve
   `generated` unless the content is substantively rewritten; a content-changing
   heal of an already verified entry follows the exception under `SKILL.md`'s
   "Provenance (every entry)". Run `daim lint <common-source>` and fix every finding before
   committing.
4. Commit on the capture branch, then run the audit loop in `references/audit-loop.md` in this skill's directory on
   that commit before anything is pushed. A direct common capture is new team-facing prose, so this audit has no skip.
   When the loop ends, continue with the evidence question; the audit result is not that consent.
5. Ask the evidence question above for every entry. Add the operator's `verified` event to each entry they confirm,
   in one last commit after lint; remove any entry they do not confirm from the branch and capture it in the personal
   bundle instead.
6. Before any push, compare `git branch --show-current` with the remote default branch from
   `refs/remotes/origin/HEAD`. If they match, stop: create or switch to the capture branch. If the remote default
   branch is unknown, stop and ask the operator rather than guessing. Push only with
   `git push -u origin <capture-branch>`; never push a direct-common capture to the remote's default branch.
7. Open one PR from that branch to the remote's default branch. First write the body: copy the PR body template
   (`assets/pr-body.md` in this skill's directory) to a scratch file and follow its leading comment, which you
   delete. Then run `gh pr create --web --title <title> --body-file <file>` by default, so the operator sees and
   finishes a form that already holds that body; `--web` without `--body-file` opens an empty form and the template
   never reaches the PR.
   When a browser cannot be used, first check that no PR exists for the branch (`gh pr list --head <branch>`), then
   run the same command without `--web`. After either path, confirm the PR exists (`gh pr view <branch> --json url`):
   a missing PR is a failure, not a go-ahead, and the check before and after keeps a retry from opening a duplicate.
   Do not merge the PR yourself.

If review changes an entry's factual content, listed evidence, `resource`, or
the stated rule or decision of a self-sourced entry, the responsible operator
checks the final version before merge and refreshes their verification event.
Editorial, catalog, and metadata-only changes do not need another evidence
check. When a reviewer appends their own event and `verified` is still a
singleton mapping, first convert it to a list that retains the operator event,
then add the reviewer event; a reviewer who cannot write the branch sends the
event to the author to append.
