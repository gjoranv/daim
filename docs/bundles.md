# Working with bundles

A bundle is for curated, living knowledge that you want to own, revise, and
share on your terms. It is one directory tree of Markdown files, normally kept
in Git, and configured in daim with `role: bundle`.

You normally ask an agent with the daim skills to capture, update, and share
this knowledge. The agent handles the authoring details and proposes changes for
your review, while the `daim` CLI finds and reads knowledge, maintains generated
catalogs, and checks the files.

## Create and configure a bundle

Create a personal bundle. See the [Quick start](../README.md#quick-start) if you
have not installed daim and the agent skills:

```sh
daim init ~/git/you/daim-personal
```

Keep the directory in a Git repository you control. Commit the files that
`daim init` created:

```sh
git -C ~/git/you/daim-personal init --initial-branch=main
git -C ~/git/you/daim-personal add .
git -C ~/git/you/daim-personal commit -m "Initialize personal daim bundle"
```

A bundle can stay local. To keep a hosted copy and let the skills synchronize
it, add the repository as `origin`, push, and record its default branch. Create
an empty private repository first, then run:

```sh
git -C ~/git/you/daim-personal remote add origin https://github.com/you/daim-personal.git
git -C ~/git/you/daim-personal push -u origin main
git -C ~/git/you/daim-personal remote set-head origin --auto
```

Before changing a bundle that has an `origin` remote, the capture, triage, and
promote skills synchronize it through `origin`: they fetch from it and bring
the bundle up to date with its default branch. They stop if they cannot tell
which branch that is. `git clone` records it automatically; the last command
records it when you add `origin` yourself.

Then [configure the directory as a personal
bundle](sources.md#start-with-a-personal-bundle).

A bundle that receives captures must be an editable local checkout. A [cached
copy](sources.md#read-repository-files-from-a-cache) of a bundle is read-only.
It can still supply the shared routing and format contracts to a bundle created
with `--defer-contract`, and capture checks it for related knowledge.

## Capture knowledge with your agent

Capture produces durable conclusions, not session transcripts or routine work
history.

At the end of a session, ask the agent to decide whether anything is worth
preserving:

```text
Anything to capture from this session?
```

This open-ended request is the usual path. The agent reviews the session and
selects the most useful durable findings. When you already know what matters,
you can also direct it, for example: `Capture what we learned about retry
budgets.`

The [`daim-capture`](../skills/daim-capture/SKILL.md) skill first checks whether
existing knowledge needs updating. A new entry must answer a concrete question
and change what a later session would do. If nothing meets that bar, the agent
reports that no entry was earned and leaves the bundle unchanged.

For entries that do earn a place, the skill drafts the complete text before
touching the bundle. It checks consequential claims against their evidence,
then shows you the final wording, the limits of that evidence, and any unresolved
uncertainty. Capture is personal-first by default.

Nothing is written until you explicitly confirm the final proposal. If the
wording changes substantially after that, the agent shows you the revised
proposal and asks again. One confirmation authorizes the bundle write, catalog
update, lint, and a local commit; it does not mark a personal entry as reviewed.
Before pushing, the agent audits that commit with the
[`daim-audit`](../skills/daim-audit/SKILL.md) skill in a read-only subagent,
applies the fixes it finds, and then asks once before pushing. You can skip the
audit, or run it in another session instead.

The agent evaluates every proposed entry for direct capture to the common
bundle. When an entry is clearly team-ready, it offers that route alongside the
personal default, shows why the entry is suitable, and uses only team-readable
links. It uses a branch and never pushes directly to the common bundle's
default branch. After committing on that branch, it audits the commit with the
`daim-audit` skill in a read-only subagent and applies any fixes without asking
you again. When the audit is done, with every finding fixed or settled by you,
the agent asks whether you checked every entry against its listed evidence. For a self-sourced normative or
process entry, it asks whether the entry accurately states the intended rule or
decision. It writes `verified` with your actor and the current timestamp in a
last commit only for entries you checked, then pushes.

The PR publishes that change. Ordinary review does not repeat the evidence
check, though a reviewer may add their own event after independently checking an
entry. If review changes factual content, evidence, the `resource`, or a
self-sourced rule or decision, the responsible operator checks the final version
again and refreshes `verified`. Editorial, title, cross-link-only, catalog, and
metadata-only changes do not need another check and leave both timestamps as
they are. Existing personal entries follow the same rule through
promotion.

You can state that intent directly:

```text
Capture this directly to the common bundle.
```

This request does not bypass the proposal or confirmation. The agent must still
show what it plans to save and why it belongs in the common bundle, then get
your explicit confirmation before writing.

## Review captured knowledge

Before accepting the change, check that each entry:

- captures one useful concept;
- stands on its own outside the original session;
- cites durable evidence;
- belongs in the right bundle;
- does not duplicate knowledge that already has a home.

If it duplicates existing knowledge, ask the agent to update that knowledge
instead.

Open the changed Markdown file in an editor with a rendered preview, such as
IntelliJ IDEA or [Obsidian](https://obsidian.md/). The Markdown files are the
system of record, so you can review them and their Git history with your usual
tools.

You can ask the agent to explain an entry or its supporting sources:

```text
Show me the retry-budget entry and its supporting sources.
```

`daim get` is also available for agents, scripts, or terminal troubleshooting.
It accepts an entry ID formed from the source name and relative path:

```sh
daim get --purpose diagnostic personal:network/retry-budget.md
```

## Update existing knowledge

Capture updates existing knowledge automatically. Before changing anything, the
workflow searches all configured sources. It updates an entry when it still
answers the same durable question, creates a replacement when an older state
should remain retrievable, and removes or reroutes material that no longer has
durable value. This avoids accumulating conflicting entries for the same
knowledge.

If you want to update a particular piece of knowledge, ask directly:

```text
Update what we know about retry budgets to match the current code.
```

## Share selected knowledge

After configuring a [common bundle](sources.md#add-a-common-bundle) as an
editable local checkout, ask the agent to review personal knowledge for sharing.
A cached common bundle is read-only, so promotion stops and asks for a local
checkout:

```text
Review entries for promotion.
```

Without a topic, the skill selects from all eligible candidates. Name a topic to
narrow the review, for example, `Review my TLS entries for promotion.`

The [`daim-promote`](../skills/daim-promote/SKILL.md) skill presents a shortlist
and checks that each entry and its evidence are readable by the team. Most
promotions move the existing text unchanged. If a promotion substantially
rewrites an entry or updates existing common knowledge, the agent drafts and
checks the complete final wording, then includes its evidence limits and any
unresolved uncertainty in the same review.

After you confirm the batch, the skill moves it to a common-bundle branch and
audits that commit with the `daim-audit` skill in a read-only subagent. It
applies any fixes without asking you again. When the audit is done, with every
finding fixed or settled by you, it asks whether you checked each entry against
its evidence, or, for a
self-sourced normative or process entry, whether it accurately states the
intended rule or decision. It records `verified` only for the entries you
checked, removes the others from the branch, and then opens the pull request. The audit is
skipped only when you confirm that the entries were already audited and the
promotion moves them unchanged. Knowledge that should remain private or
unchecked stays personal.

After the first run, the skill asks you to confirm the previous promotion run as
a boundary. It shortlists entries changed since then, plus any you name
explicitly, and skips entries marked `never`, `hold`, or `needs-record`. This
keeps unchanged entries and entries you have already decided about from
returning on every run.

See [Agent skills](../skills/README.md) for the other available workflows and
example requests.

## Manual edits and troubleshooting

For the bundle contract, entry format, lifecycle fields, catalogs, and linting,
see the [Bundle reference](bundle-reference.md).
