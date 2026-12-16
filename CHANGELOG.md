# Changelog

## 0.4.0 (2026-12-16)

- New `bbs attachment get [PROJ/repo] ID|attachment:REPO_ID/ID [--lines A:B] [-n|--numbers] [--raw] [-o FILE|--output FILE] [-f|--force]`: reads a file attached to a PR comment (`GET .../attachments/ID`, a read). Without `-o`, text goes to stdout and binary prints `(binary, N bytes)`, like `file cat` (`--lines` and `--numbers` work the same). `-o` writes the file atomically, refuses to replace an existing one without `--force` (exit 2) and prints `wrote FILE (N bytes)`. The link form copied from a comment, `attachment:2037/21673`, is checked against the repository's id first: another repository is an error naming both ids. `--raw` writes the file bytes unchanged (usable for binaries); `--json` prints `{id, repo, contentType, size, name, content}` (`binary` instead of `content` for a binary file, `path` with `-o`). Links pasted from comment text work as they are, including the markdown form; `-o` files are saved with mode 0600. A missing attachment reads `attachment N not found in PROJ/repo`.
- Uploading an attachment is not possible with an HTTP access token, so `bbs` has no upload command (see `docs/feature-request-pr-attachments.md` and the ADR). The skill says so: save the file locally, ask the user to drag it into the comment box, then read it with `attachment get`.

## 0.3.1 (2026-12-14)

- Installing over a Bitbucket Setup with the old bundle id (`biz.netcentric.bitbucket-cli.setup`) no longer leaves the old app in place: macOS Installer put the new one in `/Applications/Bitbucket Setup.localized/`, and the old app, which looks for the old plugin marketplace, was the one that opened. The installer now moves the new app into place and removes those folders.
- The skill's `description` is quoted in the frontmatter. Unquoted, its `10.2.9: ` made the YAML invalid (`mapping values are not allowed in this context`).

## 0.3.0 (2026-12-14)

- Bitbucket Setup asks for the server URL (prefilled from the saved login, else a build default, else empty; https only). The package's server, ids and names are build settings of `scripts/package-macos.sh` (`BITBUCKET_SERVER_URL`, `PKG_ID`, `PLUGIN_MARKETPLACE`, `PLUGIN_OWNER`); the plugin's marketplace is `bitbucket-cli-marketplace`.
- Bitbucket Setup's window opens at 600×760 and can be made larger, so the signed-in and plugin sections fit without scrolling.
- New `bbs login [--url URL] --token-stdin`: verifies the token read from stdin (the call `bbs me` makes), then saves the URL in the config file and the token in the macOS keychain (service `bitbucket-cli`, account = the URL's origin), with a `token_in_keychain` marker in the file. If the keychain fails the token stays in the 0600 file with a `warning:`. There is no `--token VALUE` flag: bbs logs argv.
- New `bbs check [--url URL] [--token-stdin] [--json]`: verifies the configured (or stdin) token without saving anything and prints `url`, `user`, `name`, `version` and `token` (its source: `stdin`, `BITBUCKET_TOKEN`, `keychain (bitbucket-cli)` or the config path); `--json` is one object with `tokenSource`.
- New `bbs logout`: deletes the keychain item and the token and marker of the config file (the URL stays).
- The token is now `BITBUCKET_TOKEN`, then the config file, then the keychain (read only when the file has the marker). Breaking: a `BITBUCKET_URL` for another server than the saved one no longer picks up the saved token from the config file (it never could from the keychain), nor its `insecure`/`ca_file`; a saved token with no saved URL is never sent to a `BITBUCKET_URL`. `login --url` for another server drops the saved TLS exceptions unless `--insecure`/`--ca-file` are given. `logout` clears a token even when no URL is saved and touches the keychain only when the marker is set. The missing-credentials error now reads `no credentials configured (run Bitbucket Setup or bbs login --token-stdin, or set BITBUCKET_TOKEN)`. A 401 names `keychain (bitbucket-cli)` or `stdin` as the token source.
## 0.2.0 (2026-12-13)

- Version 0.2.0 targets the Bitbucket Data Center 10.2 REST API.
- New `pr diff --shortstat`: the totals line (`6 files, +72 -19`) from the server's `diff-stats-summary`, in one small request.
- New `compare --shortstat`: the same totals for `--from BASE --to TIP` (the inverted `from`/`to` of the server is swapped as for the other compare modes).
- `compare --stat` on a diff the server truncated takes its totals line from the server's `diff-stats-summary` instead of the incomplete sum, and the note says so.
- `pr view` shows `comments: N` and `tasks: N open, M resolved` (and `queued: yes` for a PR in the merge queue), read with `withProperties=true`; `pr view --raw` and `--json` now include `properties`.
- `pr view` shows `diff: 6 files, +72 -19` from `diff-stats-summary` (one more request per view; `--json` adds `diffStats`, `--raw` skips it).
- `pr list` marks a PR waiting in the merge queue with a `[queued] ` title prefix.
- `pr comments` shows a multi-line comment as `path:12-15` (`12(old)-15` when it starts on a removed line and ends on an added one), and `pr comment view` gains a `location:` line.
- `pr comments` shows reactions at the end of a comment header (`[thumbsup 2, heart 1]`), and `pr comment view` a `reactions:` line with who reacted.
- Breaking: the `(diff truncated by server...)` note of `compare --stat` and of the text diffs moved from stdout to stderr, like every other status line.
- New `commit diff --shortstat`: the totals of one commit against its first parent.
- Breaking: a write (including `api post|put|delete`) that fails with a message-less 401 or 403 while the token works now says `forbidden: the token for USER lacks permission for this (repo admin?)` instead of `token rejected`; the rejected text stays for a token that really fails.
- New `pr comment --line START-END` for a multi-line comment (with `--start-line-type` when the first line is on the other side); `--line` is now text, `N` or `START-END`.
- `pr merge` prints `queued #N (merge queue)` when the server put the PR in a merge queue instead of merging it (and fails with `#N is not merged` for any other non-MERGED answer), and a new `--bypass-queue` merges at once (repo admin; without it `forbidden: bypassing the merge queue needs repo admin`). A message-less 409 on merge is explained from the merge status (conflict with the target or a PR ahead in the queue, or the vetoes). `pr comments --all` shows `MERGE_QUEUE_ADDED`, `MERGE_QUEUE_EJECTED` with its reason, and `(queued 32s)` on `MERGED`.
- New `pr reaction add|remove [PROJ/repo] ID COMMENT_ID EMOTICON`: react to a comment or remove your reaction (`reacted thumbsup on #C`; `nothing to do` when already so; an unknown shortcut suggests close ones).
- New `build required [PROJ/repo]`: the repo's required-build conditions (`ID`, `KEYS`, `REF`, `EXEMPT`, `PR`, `QUEUE`, printed `true`/`false`), with ref matchers printed as `branch:main`, `pattern:release/*`, `model:production` or `any`.
- New `build required add|edit|delete` (repo admin; dry run until `--apply`): `add --key PARENT_KEY... --ref MATCHER [--exempt MATCHER] [--pr=true|false] [--queue=true|false]` (a flag left out is not sent: the server defaults it to true on `add`, `edit` keeps it), with MATCHER `branch:NAME|pattern:GLOB|model:BRANCH_TYPE|any`; `edit ID` reads the condition and sends it whole (the server rejects a partial PUT); `delete ID` of an unknown id is a nothing-to-do. A required build matches on the build's parent key. A condition required for neither pull requests nor the merge queue (`--pr=false --queue=false`, or the result of an `edit`) is a usage error before any write: the server answers 400.
- New `repo default-tasks [PROJ/repo | --project P]`: the default PR tasks that matching new PRs get (`ID`, `SOURCE`, `TARGET`, `DESCRIPTION`).
- New `repo default-tasks add|edit|delete` (repo admin; dry run until `--apply`): `add --description D [--source MATCHER] [--target MATCHER]` (matchers default to `any`), `edit ID` sends the whole task back, `delete ID...` of an unknown id is a nothing-to-do; `--project P` works on a project's tasks (`~USER` is a usage error). No delete-all.
- New `repo merge-queue [PROJ/repo]`: the repo's merge-queue settings (`ID`, `BRANCH`, `ENABLED`, `MAX`), read only, from an undocumented endpoint.
- `pr comment delete` explains the message-less 400 the server gives for a delete in a resolved thread (`thread #ROOT is resolved; ...`), and a new `--reopen` reopens the thread, deletes and resolves it again.
- `pr approve`, `unapprove` and `needs-work` read the PR and refuse your own with `you are the author; you can't review your own PR` before any PUT (the server answers a message-less 400); with several ids the others still run.

## 0.1.0 (2026-12-13)

- Breaking: every write is a dry run until `--apply` (all `(write)` commands: `pr create|edit|comment|comment edit|comment delete|thread|task|reviewer|approve|unapprove|needs-work|merge|decline` and `api post|put|delete`). Without it the command does the reads it needs, sends no POST, PUT or DELETE, prints one `would ... (add --apply)` line on stdout and exits 0. Scripts that write must add `--apply`.
- `pr approve`, `unapprove`, `needs-work`, `merge` and `decline` take several PR ids. One failure does not stop the rest, and the exit code is 1 if any failed. In these commands a first positional containing `/` is `PROJ/repo`; every other positional must be a PR id.
- New `bbs api get|post|put|delete PATH`: a passthrough to the REST API for what no command covers (`get` has `--max-bytes`; `post`, `put` and `delete` are writes and need `--apply`).
- Redirects are refused: no request follows a 3xx, which is an error (exit 1) naming the target without its query, so a write is never replayed and the token never leaves the configured host.
- Breaking: a value flag followed by a word that looks like a flag (`--title --draft`, `--body -x`) is a usage error (exit 2, nothing sent); write `--flag=-x`. Values such as `- item`, `-1` and `-` are unaffected.
- Breaking: surplus positionals are usage errors on `me`, `serverinfo`, `project list` and `repo list`; an empty `--message` or `--strategy` on `pr merge` is a usage error.
- `bbs help A B` routes like `bbs A B -h`, with the same text and the same errors.
- A 401 without a server message says the token was rejected and names its source (`token from BITBUCKET_TOKEN` or `token from config file PATH`), never its value.
- `--repo` and `-R` are not flags; the error now gives the positional form (`bbs pr view PROJ/repo 9`).
- Long forms: `--numbers`, `--recursive` and `--long` next to `-n`, `-r` and `-l`.
- Breaking: status lines go to stderr in every mode, and stdout carries records only. The more-hint `(more: --start N)` moved from stdout to stderr, and `nothing to do: ...` and `warning: ...` are stderr lines (exit 0). Scripts that read the hint from stdout must read stderr.
- Breaking: an empty list prints nothing on stdout (no header line) and `no results` on stderr, exit 0 (`no results: PART` when only one part of the output is empty); `--json` and `--raw` still print `[]`.
- `pr create` with an unknown `--reviewer` explains the server's message-less 409 (`no such user: X`); the author as a reviewer is dropped by the server without an error.
- `pr edit --description ""` (or an empty `--description-file`) clears the description; a flag left out keeps it.
- `pr edit`, merge and decline report `nothing to do: ...` on stderr when there is nothing to change (an unchanged PR, an already merged or declined PR).
- `pr comment edit --reopen`: when the final resolve fails, the error says the edit landed and gives the `pr thread resolve` command.
- The usage log (`<config dir>/bbs.log`, failed runs only; `BBS_LOG=off` disables it, `BBS_LOG=all` logs successes too) is disclosed in the root help, the skill and the ADR: it keeps args (`--body`, `--description`, `--title` and `--message` values redacted), error text (which can carry values) and the working directory. Lines are capped at about 4 KB.
- `bbs --version` and `bbs version` print `bbs 0.1.0 (REV)` without loading any configuration.
- The skill is split into a short `SKILL.md` (byte budget pinned by a test) and `references/*.md` for long rows and edge cases.
- Verified against Bitbucket Data Center 10.2.9.
