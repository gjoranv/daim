# daim skills

The `daim` CLI provides the commands for working with durable knowledge. These
skills guide an agent through recall, capture, triage, promotion, and audit. They help
decide what to read, preserve, or share, and discover sources from the local
daim configuration rather than fixed names or paths.

## Everyday loop

Recall before starting work and capture after it is finished.

| Skill | Use it to | Example request |
| --- | --- | --- |
| [`daim-recall`](daim-recall/SKILL.md) | Find and selectively read knowledge relevant to the current task. | `Check what we know about exponential backoff.` |
| [`daim-capture`](daim-capture/SKILL.md) | Distill finished work into durable entries, personal-first by default. | `Anything to capture from this session?` |

## Sharing and migration

Promotion shares selected entries from a personal bundle with a team's common
bundle. Triage migrates durable findings out of an agent's built-in memory,
which often mixes useful knowledge with noisy or transient notes.

Before capture, triage, or promotion, the workflow updates configured bundle
checkouts when it is safe. It fast-forwards a clean checkout on its remote
default branch and leaves bundles without a remote repository as they are. It
stops if a checkout has uncommitted changes, is on another branch, has no known
default branch, or cannot be updated cleanly.

When triage migrates a knowledge entry, it replaces the original agent-memory
file with a compact stub; the durable content then lives in the personal bundle.
The stub keeps a short synopsis, its daim ID, and a link to the resolved local
entry for navigation.

> **Warning:** Triage modifies your agent memory. Each migrated entry becomes a
> stub pointing to the personal bundle, where its full content now lives. If the
> bundle becomes unavailable, those stubs no longer lead to the migrated content.
> Keep the bundle available, or restore the full entries in their original
> locations before removing it.

| Skill | Use it to | Example request |
| --- | --- | --- |
| [`daim-promote`](daim-promote/SKILL.md) | Select and review candidates from the personal bundle for promotion to a common bundle. | `Review entries for promotion.` |
| [`daim-triage`](daim-triage/SKILL.md) | Review an agent's built-in memory, configured as a `staging` source, and preserve durable findings in the personal bundle. | `Triage my agent memory.` |

## Audit

An audit reviews what a capture, triage, or promotion wrote before it is pushed
or published, without the writing session's reasoning. The writing session runs
it in a read-only subagent with fresh context, applies the fixes it finds, and
re-audits, so you stay in one session; decisions and unresolved findings come
back to you. Where a subagent is not available, or you prefer, the session gives
you a prompt to run the audit in another session instead. Capture runs an
audit before pushing a personal entry unless you decline it; direct common
capture and promotion require one before pushing the common-bundle branch. A
clean audit never replaces your own go-ahead or evidence check.

| Skill | Use it to | Example request |
| --- | --- | --- |
| [`daim-audit`](daim-audit/SKILL.md) | Check new or changed entries and records against the bundle contracts, their evidence, and retrieval. | `Audit the last commit in my personal bundle.` |

## Install

Follow the root README's [Quick start](../README.md#quick-start) to install
daim and make these skills available to your agent. Each skill directory is
complete, including capture's supporting PR asset.

Capture checks for an available, editable personal bundle before
synchronization or drafting. It stops on configured-source errors, and it can
stop without writes when no personal bundle is configured. See
[Working with bundles](../docs/bundles.md) to create one.

## Read sources and respect write capabilities

Use `daim sources --json` to resolve sources from configuration. Read from
`read_path`, and require `editable: true` before writing a destination at its
local `path`. Audience and role do not grant write access. Cached common bundles
can supply reconciliation evidence and readable contract files, but must not
enter bundle Git synchronization, capture, promotion, or catalog write paths.
Triage needs an editable personal destination and writable staging files.

Cached `read_path` values are temporary. After publication, superseded generations
expire after one hour or sooner to retain at most ten per source, including the
current one. Resolve paths again for later work or after expiration; never store
a generation path in configuration or a durable pointer. See
[cache refresh and repair](../docs/sources.md#refresh-and-repair-caches).
