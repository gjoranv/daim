---
okf_version: "0.2"
---

# {{.Name}}

Curated durable knowledge, kept as plain markdown in git: one concept per file,
retrieved with the `daim` CLI and browsable directly through the per-directory
`index.md` files.

This bundle is **contract-deferring**: the routing taxonomy and universal format
spec live at the root of the deployment's contract-bearing bundle, and this
bundle follows them without keeping a copy. Its local type vocabulary is in
[`daim.yaml`](daim.yaml). Find the shared bundle with `daim sources`, and the
taxonomy itself with `daim query routing taxonomy`.
Copying either file here would be the duplication the taxonomy forbids.

The `## Subdirectories` and `## Entries` catalog sections are owned by
`daim catalog` wherever a deployment enables generated catalogs, so write
framing prose under a heading of its own rather than inside them.

Subdirectories are added as entries are captured, one per project or topic.
Each holds its own `index.md`, whose first paragraph describes it in its
parent's listing.

## Entries

| Entry | Type | Summary |
|---|---|---|
