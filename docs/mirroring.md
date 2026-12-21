# Mirror daim into a distribution

This guide is for maintainers of a daim distribution: a copy of the daim
repository that an organization builds under its own Go module path, with its
own defaults, README, and [tap hook](releasing.md#publish-to-a-tap). Changes to
the files the distribution shares with daim are made in daim first. The
distribution takes them by mirroring, and a check reports where the two
repositories differ in ways the distribution has not declared.

The examples use `github.com/example/daim` for the daim module, checked out at
`~/src/daim`, and `github.com/example-corp/daim` for the distribution. Replace
them with your own.

## What a distribution shares and owns

A distribution keeps every file identical to daim except where it declares a
difference. In shared files, only the module path differs: the distribution
replaces `github.com/example/daim` with its own module path wherever it is the
whole module path, as in an import such as `github.com/example/daim/internal/x`.
A longer name such as `github.com/example/daim-common` is a different
repository and stays as it is.

Shared files include the Go code, `go.mod`, `go.sum`, the release and CI
workflows, the skills, and the reference documentation. Versions, checksums, and pinned action
commits in them must match exactly.

A distribution owns the files it replaces or adds, such as
`distribution/defaults.yaml`, `.github/workflows/publish-tap.yml`, `README.md`,
its own guides, and the configuration of its own update bot. It lists them in an
[exception file](#declare-distribution-differences).

When a shared file must change, change it in daim and mirror the result. A
security fix may land in the distribution first; [Update
dependencies](releasing.md#in-a-distribution) describes how to bring it back to
daim.

## Check a distribution

From a checkout of the distribution, run:

```sh
go run ./scripts/mirrorcheck ~/src/daim
```

The check compares the commit each checkout has checked out, so commit your
changes before you run it. It reads the module paths from each commit's
`go.mod` and the exception file from the distribution's commit. It never
fetches and changes neither repository.

```
upstream:     /home/me/src/daim at 3f2c9d0e41b7a8c6f5e2d1b0a9c8e7f6d5c4b3a2 (module github.com/example/daim)
distribution: . at 9a41b2c3d4e5f60718293a4b5c6d7e8f9a0b1c2d (module github.com/example-corp/daim)
exceptions:   distribution/mirror-exceptions.json at 9a41b2c3d4e5f60718293a4b5c6d7e8f9a0b1c2d
content differs: skills/daim-capture/SKILL.md
only in upstream: docs/new-guide.md
2 undeclared differences
to compare a file both have: git -C /home/me/src/daim show 3f2c9d0e41b7a8c6f5e2d1b0a9c8e7f6d5c4b3a2:<path> | diff -u - <path>
```

Each line between the header and the count is a difference the exception file
does not declare. To see what differs in a file that both repositories have,
run the command on the last line with `<path>` replaced by that file's path.
It compares daim's file with the distribution's checked-out copy, so lines that
name the module path differ too.

The check succeeds only when it prints `only declared differences remain`. When
it cannot run, for example because a revision does not exist, it prints an error
that starts with `mirrorcheck:` instead of the header. Both kinds of failure
give a nonzero exit status.

To compare other commits, add a revision to either checkout:

```sh
go run ./scripts/mirrorcheck ~/src/daim@v1.4.0 .@main
```

Use `-exceptions <path>` before the checkouts to read the exception file from
another path in the distribution's commit.

## Declare distribution differences

The exception file is `distribution/mirror-exceptions.json` in the
distribution:

```json
{
  "differ": ["README.md", "distribution/defaults.yaml"],
  "upstreamOnly": [".github/dependabot.yml"],
  "distributionOnly": ["renovate.json", "distribution/mirror-exceptions.json"]
}
```

- `differ` lists files that both repositories have, with different contents.
  Their executable bits must still match.
- `upstreamOnly` lists files that only daim has.
- `distributionOnly` lists files that only the distribution has, including the
  exception file itself.

Each entry is an exact file path; directories and patterns are not accepted. A
listed file must exist where the file declares it, so the check also fails when
a declared file disappears. A passing check says nothing about the contents of
the declared files, so review changes to them, and to the exception file, like
any other change.

## Mirror daim changes

1. Choose the daim commit to mirror, normally the latest commit on daim's main
   branch, and update both checkouts. If the distribution changed a shared file
   first, make the same change in daim before you continue.

   To find such a change, run the check and, for each file it reports as
   `content differs`, look for the distribution's copy in daim's history of
   that file, with the module path replaced by daim's:

   ```sh
   h=$(perl -0777 -pe 's{(?<![\w.-])github\.com/example-corp/daim(?![\w-]|\.[\w.-])}{github.com/example/daim}g' path/to/file | git hash-object --stdin)
   git -C ~/src/daim log --all --format= --raw --no-abbrev -- path/to/file | awk '{print $4}' | grep -qx "$h" || echo "changed first: path/to/file"
   ```

   A file whose copy daim never held was changed in the distribution.

2. On a new branch of the distribution, run the check against that commit and
   resolve each line it reports:

   - For `content differs` or `only in upstream`, take daim's file and replace
     the module path. Like the check, the `perl` command leaves a binary file,
     one with a NUL byte in its first 8000 bytes, unchanged:

     ```sh
     mkdir -p "$(dirname path/to/file)"
     git -C ~/src/daim show <commit>:path/to/file > path/to/file
     perl -0777 -pi -e 'next if substr($_, 0, 8000) =~ /\0/; s{(?<![\w.-])github\.com/example/daim(?![\w-]|\.[\w.-])}{github.com/example-corp/daim}g' path/to/file
     ```

     If the file is executable in daim, run `chmod +x path/to/file` as well.

   - For `only in distribution`, delete the file if daim deleted it.

   - For `executable bit differs`, set the bit to match daim.

   If the distribution should keep a difference instead, declare it in the
   exception file in the same change.

   The check never compares the files the exception file lists under `differ`,
   so it does not report daim's changes to them. Compare daim's versions of
   those files between the commit the distribution last mirrored, which the
   trailer lookup below finds, and the commit you are mirroring:

   ```sh
   git -C ~/src/daim diff <last mirrored commit> <commit> -- <each file listed under differ>
   ```

   Carry over changes to text that describes shared behavior, such as what a
   skill does, so the distribution's own pages stay true to the files it
   mirrors.

3. Commit, and end the commit message, after a blank line, with a trailer that
   names the full daim commit you mirrored:

   ```
   Upstream-Commit: <full commit hash>
   ```

   Run the distribution's tests and the check again, and repeat until the check
   reports `only declared differences remain`. Review the change and merge it.

4. Run the check once more against the merged commit.

The trailer records each mirror in the distribution's history. To find the
daim commit the distribution last mirrored, fetch and search its main branch,
not a branch you are working on:

```sh
git fetch origin
git log origin/main --format='%(trailers:key=Upstream-Commit,valueonly)' | awk 'NF { print; exit }'
```

Read parsed trailer values rather than grepping commit messages, which can also
match examples in the message body. No output means that no mirror on that
branch has recorded a trailer yet.
