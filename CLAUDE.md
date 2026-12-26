# bbkt — Bitbucket Data Center pull request CLI

## What this talks to

**Bitbucket Data Center REST API 1.0** (`<host>/rest/api/1.0`), not Bitbucket
Cloud's REST 2.0. The two are incompatible and almost every example online is for
Cloud. When adding an endpoint, read the Data Center reference:
<https://developer.atlassian.com/server/bitbucket/rest/>

That reference's OpenAPI models an activity with only its base fields, so the
`comment`, `commentAction` and `commentAnchor` a comment activity carries are
absent from it, and it types an anchor's `path` as an object. The legacy 7.21
reference prints real example payloads, a string `path` among them:
<https://docs.atlassian.com/bitbucket-server/rest/7.21.0/bitbucket-rest.html>.
`bitbucket.Path` decodes either form.

## Constraints that shaped the design

- **No local repository registry.** Repo-scoped commands parse the git remote;
  cross-repo views use Bitbucket's server-side `/inbox/pull-requests` and
  `/dashboard/pull-requests`. Bitbucket answers "what needs me" itself, so there
  is nothing to keep in sync.
- **No diff command.** `git diff origin/target...origin/source` is the same
  merge-base diff the web view renders. Fetching it over the API would be a worse
  copy of something git already does. Every hint bbkt prints uses
  **remote-tracking refs** on the remote `--remote` names, never the bare
  `DisplayID`. `diffRefs` in `cmd/pr_view.go` builds them and says why. A
  branch name is the server's text, so `shellWord` quotes each ref the line
  prints.
  `pr comment create` reads one file's diff over the API to place a comment, and
  never prints it.
- **A comment's line type is read from Bitbucket's diff, never asked for.** An
  anchor needs `lineType` (ADDED, REMOVED, CONTEXT) beside the line, and a wrong
  one puts the comment somewhere other than the line meant. The user gives a
  path, a line and a side; `ResolveAnchor` finds the rest in the pull request's
  own effective diff, the one Bitbucket validates the anchor against. Rejected:
  `--line-type`/`--file-type` flags, which hand the user a fact they can get
  wrong, and the local `git diff`, which `-R` cannot reach and whose rename
  detection need not match Bitbucket's.
- **Merge reads the version first, and checks the head the caller saw.**
  Bitbucket uses `version` for optimistic concurrency; a stale one must fail
  rather than merge commits the caller never saw. Never cache it across
  commands. The version covers only the moment between bbkt's read and its
  POST, while a reviewer read the diff long before. So `pr merge --head <sha>`
  compares the reviewed commit with `fromRef.latestCommit` from that same read,
  and refuses on a mismatch. It takes a full commit id only, because a short
  prefix can be forged to match.
- **Approve goes through `/participants/{user}`,** not the deprecated
  `/approve`. The current user comes from the `X-AUSERNAME` response header —
  REST 1.0 has no `/myself` endpoint.

## Where effects leave the process

Each external effect has one door, and every caller goes through it. A new call
to the same program or endpoint uses that door, so a timeout, an error's wording
or a test stub is added once.

- **HTTP to Bitbucket**: `Client.do` in `bitbucket/client.go`. It sets the
  token, reads the username header, and turns a failure into `APIError` or
  `UnreachableError`.
- **git**: `git` in `bitbucket/repo.go`, for the remote, the branch and the
  worktree prefix.
- **The editor**: `runEditor` in `cmd/editor.go`, on the controlling terminal.
  `editorCommand` only looks the binary up.
- **The browser**: `browse` in `cmd/pr_open.go`, which starts the opener and
  does not wait for it.

The three subprocesses run three ways. git's output is read, the editor holds
the terminal in the foreground, and the opener is left running. So each program
keeps its own door rather than sharing one subprocess helper.

## Tested against the published payloads

`bitbucket/client_test.go` drives an `httptest` server with payloads built from
the Data Center reference, and that is where an endpoint's shape gets pinned.
That is the whole verification a change needs. Nothing waits on a run against a
live instance: the first one after a release is ordinary use. A payload it shows
to differ from the reference is a bug, and its fix moves the fixture to the real
shape.

Each `--json` read has a JSON Schema file under `schemas/`. Programs that read
bbkt validate against that file instead of guessing the shape.
`TestEachJSONReadMatchesItsPublishedSchema` in `cmd/output_schema_test.go` runs
each read against the reference payloads in `cmd/testdata/` and validates what
it prints. When a change adds a field to an output type, it adds the field to
the schema too. When a change removes a field or changes its meaning, it raises
the schema's version. The version is the `$id`'s `vN`, and also
`schema_version` where the document is an object.

bbkt is installed with `go install …@latest`, which applies no ldflags, so
`buildVersion` reads the module version from build info. It runs under WSL as well
as on native Linux and macOS, which is why `pr open` tries `wslview` before
`xdg-open`.

## Gotchas

- **Project/repository-scoped tokens cannot merge.** A merge creates a commit,
  which needs a real user identity. Only personal tokens work for `pr merge`.
- **An anchor's FROM and TO run opposite to a pull request's fromRef and
  toRef.** FROM is the file before the pull request, where a removed line lives;
  TO is the file after it, which is the source branch's version. The CLI says
  `old` and `new` so nobody has to hold that inversion.
- **Every diff line carries a number on both sides.** An added line's `source`
  is a position in the old file, not a line of it. Only CONTEXT segments and the
  side's own segment type count when matching a line (`segmentOnSide`), and
  `TestResolveAnchorReadsTheLineTypeFromTheDiff` uses a diff whose sides number
  later lines differently so a swap fails it.
- **The changes resource ignores `start`** and returns one page. Walking it with
  `paged` would read that page forever, so `fileChange` makes one request at
  `changesLimit`.
- **Branch names containing underscores** break a Jira-key regex that ends in
  `\b` — `_` is a word character. `SplitIssueKey` relies on a greedy `\d+`
  instead. The `bugfix/DATA-7_null_handling` case of `TestTitleFromBranch` in
  `cmd/pr_create_test.go` pins it.

## Never write the breaking-change trailer in a commit message

The words `BREAKING CHANGE` — either number, colon or not, subject or body — cut a major release
here, and a major on this repo is an outage rather than a version. `commit-analyzer-cz` matches
them unanchored against the raw message and ORs the result with the configured major rules, so
`.semrelrc` cannot stop it and it majors even a `fix:` commit.

The module path carries no `/vN` suffix, so once a major exists `go install …@latest` cannot see it
and silently resolves the highest v1 instead. An installer comparing versions then reports the tool
stale forever while installing nothing. Every already-installed binary is stranded too:
`goselfupdate` refuses a lower version, and `bbkt update` prints `already at latest` with the
installed version. Recovery is a reinstall on
each machine, and it is not a rewrite — branch protection refuses one on `main`, and the offending
commit re-cuts the major on every push until a tag above it takes it out of range.

**The ban covers a commit that merely discusses the trailer.** One explaining this exact caveat cut
a fresh major on push. Name it some other way — "that marker" — and never quote it.

Deliberate majors use `chore(release-major)`, the one subject `.semrelrc` leaves as a major. The
release carrying one also adds the `/vN` suffix to the module path, so `go install <module>/vN@latest`
resolves the tag. Without the suffix, a deliberate major is the same outage.
