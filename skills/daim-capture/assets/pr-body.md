<!--
Fill in the Entries list, one line per entry with its path in the bundle (such as `topic/entry-name.md`), delete
this comment, and change nothing under "For the reviewer". That part carries only the two questions that decide the
review: lint, catalogs, and the evidence check ran before the PR was opened.
-->
## Entries

- `<path>`: <one line on what the entry answers>

## For the reviewer

Two questions decide this review:

- Should this become shared team memory?
- Is it clear and useful to a teammate who lacks the original context?

The PR author should already have checked each entry against its evidence; their `verified` event records it. If you still find an entry that does not match its evidence, say so in the thread: the author re-verifies the final version before merge.

If you checked an entry against its evidence yourself, you may add your own event to its `verified` list, keeping the author's:

```yaml
verified:
  - { by: human:<author-id>, at: <author's timestamp> }
  - { by: human:<your-id>, at: <RFC 3339 timestamp with an explicit offset> }
```

Approval or merge alone records no verification.
