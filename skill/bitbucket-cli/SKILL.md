---
name: bitbucket-cli
description: Use the `bbs` CLI (Go, ~/go/bin/bbs) to read a self-hosted Bitbucket Data Center 8.19.29 (https://bitbucket.example.com/git). Use for Bitbucket, bitbucket.example.com, pull requests/PRs, code review on Bitbucket, reading files or searching code in a remote repo, branches, tags, commits, compare, build status, or any `PROJ/repo` reference (e.g. ZETA/zeta-marketplace, ACME/acme-site). Also for PR writes the user explicitly asks for: commenting, replying, editing or deleting a comment, retitling or retargeting a PR (`pr edit`), resolving or reopening threads and tasks, adding or removing reviewers, approving, merging. NOT GitHub (no gh), and NOT the Homebrew `bb` binary at /opt/homebrew/bin/bb, which is a different tool.
---

# bbs CLI (Bitbucket Data Center 8.19.29, REST 1.0)

Source: `/path/to/bitbucket-cli`. Reinstall after code changes with `go install ./cmd/bbs` (installs to `~/go/bin`, which is on PATH). This skill file lives in the repo at `skill/bitbucket-cli/` and `~/.claude/skills/bitbucket-cli` is a symlink to it, so edit it there and commit.
Tests, from the repo root: `go test ./...` (unit, `httptest`, no network). Live read-only suite, with `BITBUCKET_URL` and `BITBUCKET_TOKEN` set (see Configuration): `BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/` (about 15s; it refuses write subcommands, so it leaves nothing on the server). If its fixtures change, override them with `BBS_LIVE_REPO=PROJ/repo`, `BBS_LIVE_PR=ID`, `BBS_LIVE_COMMENTS=PROJ/repo:ID` and `BBS_LIVE_SEARCH=TERM`.

## Configuration

The CLI reads real env vars (`BITBUCKET_URL`, `BITBUCKET_TOKEN` = PAT sent as Bearer, `BITBUCKET_INSECURE`, `BITBUCKET_CA_FILE`, `BITBUCKET_CONFIG`; `BBS_LOG` and `BBS_LOG_FILE` control the usage log) or `~/.config/bitbucket-cli/config.json`; a set env var wins over the file. It never loads a dotenv file itself. The two that matter:

| Variable | Holds |
|---|---|
| `BITBUCKET_URL` | server base URL, e.g. `https://bitbucket.example.com/git` |
| `BITBUCKET_TOKEN` | HTTP access token (Profile → Manage account → HTTP access tokens) |

Provide them the way your machine provides secrets. A missing token makes every network command fail with a missing-token error. Run `bbs` from the directory whose repo it should infer, and **don't `cd` away** to load credentials: the working directory decides which repo is inferred.

```bash
bbs pr view 9
```

Never print the token or dump the environment (`env`, `printenv`). The context path `/git` is auto-detected (root 302s to `/git/`) and cached in `~/.config/bitbucket-cli/cache.json` only after a probe succeeds, so a run with the VPN down caches nothing. No request follows a redirect: any 3xx is an error naming the target without its query (`error: bitbucket: HTTP 302: redirected to https://host/path`, exit 1), so a write is never replayed and the token never leaves the configured host. A 401 names where the token came from (`token from BITBUCKET_TOKEN` or `token from config file PATH`), never its value. `BITBUCKET_INSECURE` takes any Go bool (`1`/`true`/`0`/`false`...); an explicit false overrides `insecure: true` in the config file.

## Repo argument

- `PROJ/repo` as first positional; lowercase keys work; personal repos are `~USER/repo`. There is no `--repo` flag (only `search --repo`): `bbs pr view 4710 --repo ACME/acme-site` fails with `no --repo flag; pass PROJ/repo as the first positional` (exit 2); write `bbs pr view ACME/acme-site 4710`.
- Omitted: inferred from `git remote get-url origin` (ssh, https `/git/scm/`, scp forms) of the current directory. Run from inside the target clone, or pass `PROJ/repo` explicitly.
- Commands with a path positional (`file cat|ls|find`, `commit view|diff`, `pr view` ID...) take a repo spec only when there is an extra positional. A lone `file ls X` inside a clone is a path; outside a clone it is a repo. List another repo's root with `bbs file ls PROJ/repo .`.

## Read commands (safe to run freely)

| Command | Purpose |
|---|---|
| `bbs me` / `bbs serverinfo` | `me` is the auth check (an expired or revoked token reports `treated as anonymous`); `serverinfo` also works anonymously, so it only proves connectivity |
| `bbs project list [--filter T]` / `bbs repo list [--project P] [--filter T]` | Discovery (many repos: filter) |
| `bbs repo view [R]` | Default branch, clone URLs, flags |
| `bbs pr list [R] [--state OPEN\|MERGED\|DECLINED\|ALL] [--author U] [--at BRANCH \| --from BRANCH]` | PRs of one repo (default OPEN; `--state ALL` adds a STATE column); `--at` = target branch, `--from` = source branch |
| `bbs pr list --role author\|reviewer\|participant [--state S]` | Dashboard across all repos (adds REPO column, no repo arg) |
| `bbs pr view [R] ID` | `key: value` lines incl. `head` (11-char source head commit: check whether a comment anchor or build is on the latest push), reviewers and merge status (`merge: blocked conflicted`, from canMerge/conflicted/vetoes), then description |
| `bbs pr changes [R] ID` / `pr commits [R] ID` | `TYPE PATH` list (renames `MOVE new (from old)`) / commits (same columns as `commit list`, first message line only). Unlike other lists, both default to all rows (`--limit 0`) |
| `bbs pr diff [R] ID [--stat] [--path P] [--context N]` | `--stat` = per-file `+a -d` plus totals (cheap: fetched with 0 context lines); else unified diff with `a/ b/` paths and 3 context lines (`--context 10` was the server's default: 296KB vs 343KB on a 38-file PR). `--path` takes the full repo-relative path (copy it from `--stat`/`pr changes`) and downloads only that file. `--json` is the lean diff JSON and `--raw` the server's JSON diff (as `commit diff`); `--stat --json` gives `[{path,added,deleted}]` |
| `bbs pr comments [R] ID [--all] [--limit N]` | Always fetches every activity, so threads are complete; no `--start`. `--limit N` keeps the oldest N root threads and ends with `(more: N threads, --limit 0)` (stderr under `--json`). Threads, replies indented: `#id author date [path:line] [(old)] [(outdated)] [[resolved]] [TASK OPEN\|RESOLVED]: text`. `(old)` = anchored on the removed side, `(outdated)` = the line has since changed. Bodies are printed in full (can be large: 18KB for a 16-thread PR); pipe through `head` for a first look. `--all` adds approvals and other activity |
| `bbs pr comment [R] ID (--body B \| --body-file PATH\|-) [--file PATH --line N [--line-type ADDED\|REMOVED\|CONTEXT]] [--reply ID [--reopen]] [--task]` | **Write.** Posts a comment and prints `commented #ID`; `--json` is the server's response. `--file PATH --line N` anchors it inline on the PR's diff: `PATH` is the full repo-relative path (copy it from `pr changes`), and `N` is a new-side line number for `ADDED` (the default) and `CONTEXT`, an old-side one for `REMOVED`. `--file` without `--line` (or the reverse) and an unknown `--line-type` are usage errors (exit 2). `--reply ID` answers that comment; a resolved thread rejects it with `thread #ROOT is resolved; reopen it with bbs pr thread reopen or pass --reopen` (`--reopen` does it in one go, see Agent workflows; it is a usage error without `--reply`). `--task` makes it a task (severity BLOCKER), shown as `TASK OPEN` in `pr comments`; combined with `--reply` it is a task on that thread. `view`, `edit` and `delete` go right after `comment`; written later (`pr comment P/r 9 view 5`) they are a usage error naming the right order. Not verified live (a write would change shared data): an inline anchor on a real diff |
| `bbs pr comment view [R] ID COMMENT_ID` | One comment with its thread context (read-only; `pr comment` without `view` posts). `key: value` lines, a blank line, then the text; the lines are present only when they apply: `id`, `author`, `date`, `version` (0 is real and printed), `root` (the thread's root comment id, replies only), `thread-resolved` (a reply reports its thread's state), `resolver` and `resolved` (roots only, when resolved), `editable` (from `permittedOperations`: only the author can edit), `severity` and `state` (tasks; `state: PENDING` for a draft review comment, shown as its own root since a draft has no thread until published; not verified live), `task-resolver` (resolved tasks, with the date). The text keeps its leading indentation (only trailing whitespace is trimmed), so it can be copied as the base for `pr comment edit`. `--json` is the pruned comment plus `root` for a reply; `--raw` is the server's object and skips the root lookup. An unknown id is `comment #ID not found in PR N` (exit 1). Put `view` right after `comment`, before the repo and ids |
| `bbs pr comment edit [R] ID COMMENT_ID (--body B \| --body-file PATH\|-) [--reopen]` | **Write.** Replaces the text of a comment. Only your own comments can be edited, and not in a resolved thread: both are refused before anything is sent (`can't edit #ID: only its author can`; `thread is resolved, so its comments can't be edited; reopen it with bbs pr thread reopen or pass --reopen`, exit 1). `--reopen` does it in one go: checks the comment is yours, reopens the thread, edits, reads the root again and resolves it (the edit of a root bumps its version); it resolves again even when the edit failed, and resolving records your token's user as the resolver; `reopened #ROOT` / `resolved #ROOT` lines precede the result (stderr under `--json`). Reads the comment first and sends its `version` (0 is valid). Prints `edited #ID (version N)`; `--json` is the server's response. A concurrent change is `comment #ID changed since it was read; run again`. `--body-file` takes the same input as `pr comment`. Put `edit` right after `comment`, before the repo and ids |
| `bbs pr comment delete [R] ID COMMENT_ID` | **Write.** Deletes a comment or task. Reads the comment first and sends its `version` (0 is valid). Refused before anything is sent when the comment has replies (`can't delete #ID: it has N replies`; delete the replies first) or when `permittedOperations.deletable` is false (`can't delete #ID: you may not delete it (only its author or a repo admin can)`); `deletable` was observed false for a teammate's comment with 2 replies. A resolved thread is not refused locally; the server's answer is shown. Prints `deleted #ID`; `--json` is `{"ok":true}`. A concurrent change is `comment #ID changed since it was read; run again`. Put `delete` right after `comment`, before the repo and ids |
| `bbs pr thread reopen\|resolve [R] ID ROOT_COMMENT_ID` | **Write.** Reopens or resolves a comment thread by its root comment. Reads the comment first and sends its `version` (0 is valid); resolving does not change `version`. Prints `reopened #ID` / `resolved #ID`; a thread already in that state prints `#ID already open` / `#ID already resolved` and sends nothing (exit 0). A draft (`PENDING`) comment is refused: `#ID is a draft comment; publish the review first` (exit 2). `--json` is the server's response. A reply id is a usage error naming the root (`#ID is a reply in thread #ROOT; pass the root id`, exit 2), and so is a task (`#ID is a task; use bbs pr task`). Permission and stale-version errors read like `pr comment edit`'s (`can't resolve thread #ID: ...`, `comment #ID changed since it was read; run again`). Resolving a thread does not complete its tasks |
| `bbs pr task reopen\|resolve [R] ID TASK_ID` | **Write.** Resolves or reopens a task (a comment shown as `TASK OPEN\|RESOLVED` in `pr comments`). Reads the comment first and sends `{state, version}` (0 is valid); resolving a task does bump `version`, and the command does not read again. Prints `resolved task #ID` / `reopened task #ID`; a task already in that state prints `#ID already resolved` / `#ID already open` and sends nothing (exit 0). `--json` is the server's response (the unchanged comment for a no-op). A comment that is not a task is a usage error (`#ID is not a task; use bbs pr thread`, exit 2). So is a draft (`#ID is a draft comment; publish the review first`). Errors read like `pr thread`'s (`can't resolve task #ID: ...`, `comment #ID changed since it was read; run again`); a 400 in a resolved thread says `thread #ROOT is resolved; ...` (a resolved thread may block task changes: assumed, not verified live). Resolving a task does not resolve its thread |
| `bbs pr reviewer add [R] ID [USER]... [--from-pr N]` / `pr reviewer remove [R] ID USER...` | **Write.** Adds or removes reviewers, any number of users per call (a username or slug, any case); no PR version is needed. Reads the PR first and decides every user locally, then sends one request per user. `add --from-pr N` also copies the reviewers of PR N in the same repo (`#N` ok; N can't be the PR itself; not on `remove`), skipping the author (`USER is the author`) and inactive users (`skipped USER (inactive)`). Prints `added USER` / `removed USER`; a no-op prints `USER already a reviewer`, `USER is the author` (add) or `USER not a reviewer` (remove) and sends nothing (exit 0). One failing user does not stop the rest: the others are done, then the command ends with `error: reviewer changes failed: USER: message; ...` (exit 1). A 404 with no server message reads `USER: not found (no such user?)`. Under `--json`/`--raw` the per-user lines go to stderr and stdout is the PR's `reviewers` array, read again after a write (`[]` when none). Not verified live (a write would change shared data): the server's answer for an unknown user, the author or a merged PR, and the DELETE itself |
| `bbs pr edit [R] ID [--title T] [--description D \| --description-file PATH\|-] [--to BRANCH] [--draft \| --ready]` | **Write.** Changes the title, description, target branch or draft state; there is no `pr update`. Reads the PR first (version included) and PUTs back title, description and reviewers as read, so only the flags you give change. Prints `edited #N (version V)`, or `#N unchanged` and no request when every value already matches. `--title ""`, no change flag, `--draft` with `--ready` and `--description` with `--description-file` are usage errors (exit 2); a description can't be cleared. A stale version reads `PR #N changed since it was read; run again`; the server's other 409s (same target already has an open PR, source equals target, nothing to merge, a reviewer that can't be added) keep their message. Reviewers: use `pr reviewer`. After `--to`, approvals follow the repo's settings. Not verified live (a write would change shared data): that approvals survive the PUT, and the `--to` and `draft` writes themselves |
| `bbs pr create [R] --from BRANCH --title T [--to BRANCH] [--description D \| --description-file PATH\|-] [--reviewer USER]... [--reviewers-from N] [--draft]` | **Write.** Prints `created #N URL`. `--reviewers-from N` adds the reviewers of PR N in the same repo to any `--reviewer` users, and skips your own user and inactive ones with a stderr line (`skipped USER (author)` / `skipped USER (inactive)`); an explicit `--reviewer` is always sent as typed. A bad N fails before any request. `--to` defaults to the repo's default branch |
| `bbs pr approve\|unapprove\|needs-work [R] ID` / `pr merge [R] ID [--strategy ID] [--message M]` / `pr decline [R] ID` | **Write.** `approve`, `unapprove` and `needs-work` set your own review status (your slug is looked up first, as for `me`) and print `approved #N`, `unapproved #N` or `needs-work #N`. `merge` and `decline` read the PR's version first and send it, then print `merged #N` / `declined #N`. `--strategy` takes a merge strategy id the repo allows (e.g. `no-ff`, `squash`; the allowed set is a repo setting, not checked live); without it the repo's default strategy applies. `--message` sets the merge commit message. Check the `merge:` line of `pr view` before merging. `--json` is the server's response. A refusal (conflicts, vetoes such as open tasks or missing approvals, a strategy the repo doesn't allow) keeps the server's message (exit 1). Not verified live (a write would change shared data) |
| `bbs branch list` / `tag list [R] [--filter T]` | NAME, COMMIT; default branch marked `*`, newest first |
| `bbs commit list [R] [--branch REF] [--since REF] [--path P] [--no-merges]` | HASH, DATE, AUTHOR, MESSAGE |
| `bbs commit view [R] HASH` / `commit diff [R] HASH [--path P] [--context N]` | Header (`commit:` 11-char hash, `date:` YYYY-MM-DD, `parents:`, `message:`) and changed files / diff, both against the first parent |
| `bbs compare [R] --from BASE --to TIP [--commits\|--files\|--stat\|--diff [--path P] [--context N]]` | Default: commits list then `TYPE PATH` files list, each capped at `--limit` from the start; a cut list is followed by `(more: --commits --start N)` or `(more: --files --start N)`, and `--start` without a mode is a usage error. `--commits` / `--files` show one list paged normally. `--stat` = per-file `+a -d` counts (same format as `pr diff --stat`, `--json` = `[{path,added,deleted}]`), `--diff` = what TIP adds over BASE. The mode flags are mutually exclusive, and `--path`/`--context` without `--diff` are a usage error. Natural git semantics; the CLI swaps internally because Bitbucket's API is inverted |
| `bbs file cat [R] PATH [--at REF] [--lines A:B] [--numbers]` | Raw text; `--numbers` (`-n`) numbers lines; binary prints `(binary, N bytes)`; `--lines` starting past the end prints `(file has N lines)` (stderr under `--json`). `--json` = `{"path","at","content"}` (`at` empty for the default branch; binary: `binary`, `size` instead of `content`). A 404 says which part is wrong: `not found: PROJ/repo`, `ref X not found in PROJ/repo` or `PATH not found at REF` |
| `bbs file ls [R] [PATH] [--at REF] [--recursive] [--long]` | One level (dirs end `/`); `--recursive` (`-r`) all files (cap 1000); `--long` (`-l`) sizes. A file PATH prints the path (`--json`: `[{"name":PATH,"type":"FILE"}]`) |
| `bbs file find [R] PATTERN [--at REF]` | Cap 200. `*` does not cross `/`, `**` does; a pattern without `/` matches basenames; `[!x]` negates a class; plain text = case-insensitive substring |
| `bbs search QUERY... [--project P] [--repo PROJ/repo] [--ext E]` | Code search; `--repo` needs the full `PROJ/repo`. Prints `PROJ/repo:path` then `  LINE: text` (max 5 per file, then `... +N more`), footer `(N files)` = total matching files. `--json` = `{"results":[{repo,file,hits,lines:[{line,text}]}],"total":N}`, lines in numeric order. `--limit`/`--start` count files, not hits. `project:`/`repo:`/`ext:` modifiers come from the flags |
| `bbs build status [R] COMMIT_OR_REF` | STATE, KEY, NAME, DATE, URL; `(none)` when no builds |
| `bbs log [--kind K] [--since YYYY-MM-DD] [--group] [--all] [--limit N] [--start N]` | The local usage log (see Usage log), newest first: DATE, KIND, EXIT, ARGS, ERROR; `K` is `unknown`, `usage`, `api`, `error`, or `help`/`ok` (recorded only with `BBS_LOG=all`); `--group` blanks quoted values in errors so alike errors collapse (`unknown command ""`), and `--json` shows the full record; `--group` gives COUNT, KIND, COMMAND, ERROR, most frequent first, COMMAND being the full command words (`pr comment view`, `pr thread resolve`); `--all` also reads the rotated file; `(none)` / `[]` when empty |

## Output conventions

Default output is token-lean TSV with one header line, `key: value` lines, and dates as `YYYY-MM-DD`. The PR REVIEW column reads `1/3ok,1nw` = approved/total reviewers plus needs-work count. Lists take `--limit N` (default 25, `0` = all; `pr changes`/`pr commits` and a plain `file ls` default to all, `file find` to 200, `file ls -r` to 1000; `search --limit` counts files, and `0` there means the server's default, not all) and `--start N`; when truncated the last line is `(more: --start N)`. The server's `nextPageStart` can skip numbers, so pass it through as-is. With `--json`/`--raw` the more-hint goes to stderr, for every list including `file find`, `file ls`, `commit view`, `compare` and `search`. An empty list is `[]` under `--json`, as under `--raw`. A positional that starts with `-` goes after `--` (`bbs search -- -foo -bar`). A flag value that looks like a flag (starts with `-` and a letter) must be written with `=` (`--author=-x`; `--title --draft` fails instead of setting the title to `--draft`); other values such as `--body "- item"` (a bullet), `-1` and a lone `-` (stdin) are fine.

Measured `pr comment view ACME/acme-site 4711 77002` (a resolved task that is a reply in a resolved thread; a root omits `root:` and, when resolved, adds `resolver:` and `resolved:`):

```
id: 77002
author: alice.example
date: 2026-10-09
version: 1
root: 77001
thread-resolved: true
editable: true
severity: BLOCKER
state: RESOLVED
task-resolver: alice.example 2026-10-12

check
```

An unknown id gives `error: bitbucket: HTTP 404: comment #ID not found in PR N` (exit 1).

Prefer the default text. Measured (text / `--json` / `--raw`): `pr list --limit 10` 1.2KB / 24KB / 44KB; `pr view` 0.4KB / 1.6KB / 3.5KB; `pr comments` on a 16-thread PR 18KB / 131KB / 146KB. `--json` is pruned (no self links or avatars), `--raw` is the server's own data (for lists, the server's values re-encoded as one array; for diffs, the body unchanged; `file cat`, `pr diff --stat` and `compare --stat` have no server JSON, so `--raw` equals `--json` there); use them only for exact fields. Diff `--json` is a lean `{"diffs":[{source,destination,hunks:[{...,segments:[{type,lines:["text"]}]}]}]}`: paths and lines are plain strings, and `binary`/`truncated` appear only when true (315KB vs 1.8MB raw on a 38-file PR). All commands also accept `--insecure` and `--ca-file`.

## Agent workflows

Reviewing a PR:
1. `pr view` (state, reviewers, merge status)
2. `pr changes` or `pr diff --stat` (size and shape)
3. `pr diff --path P` per relevant file (never dump a big full diff first)
4. `pr comments` (existing discussion and open tasks)
5. `file cat --at <from-branch> --lines A:B` for surrounding context

Replying to a resolved thread (only when the user asked for the reply): a resolved thread rejects replies and edits, so reopen it, reply, then resolve it again. One step: `pr comment [R] ID --reply COMMENT_ID --reopen --body-file -` (also `pr comment edit ... --reopen`); it prints `reopened #ROOT`, `resolved #ROOT` and the result line (step lines on stderr with `--json`). Resolving again records your token's user as the resolver. With `--reply --reopen` a missing PR or repo is reported as such, not as `comment #ID not found`. The same by hand:
1. `pr thread reopen [R] ID ROOT_COMMENT_ID` (the root id, from `pr comments`)
2. `pr comment [R] ID --reply COMMENT_ID --body-file -`
3. `pr thread resolve [R] ID ROOT_COMMENT_ID`

Before merging a PR with open tasks (only when the user asked): `pr comments [R] ID` and look for `TASK OPEN`; `pr task resolve [R] ID TASK_ID` for each task the user says is done, then `pr view` to check the merge status. Only the lines marked `TASK` take `pr task`; the others take `pr thread`.

Same reviewers as PR N (only when the user asked): `pr reviewer add [R] ID --from-pr N`, then `pr view [R] ID` to check. On a new PR, `pr create ... --reviewers-from N`.

Retitle or retarget a PR (only when the user asked): `pr edit [R] ID --title T` (or `--description-file -`, `--to BRANCH`, `--draft`/`--ready`), then `pr view [R] ID` to check.

Finding a PR by its source branch: `pr list [R] --from BRANCH --state ALL` (`--at` is the target branch; the two can't be combined). Add `--limit 0` if the branch may have more than 25 PRs.

Exploring an unknown repo: `repo view` → `file ls` → `file find` → `search` → `file cat --lines`.

## Usage log

Every failed run (exit 1 or 2) is appended as one JSON line to `bbs.log`, next to `config.json` (`~/.config/bitbucket-cli/bbs.log`; override with `BBS_LOG_FILE`). Its `kind` is `unknown` (unknown command or subcommand), `usage` (bad flags or positionals), `api` (an HTTP error, with its status) or `error`. Values of `--body`, `--description`, `--title` and `--message` are replaced by `<N chars>`, and so is every following word up to the next flag (unquoted text spills into positionals); the token is never in argv. `BBS_LOG=all` also logs successful runs (kind `ok`) and `-h` (kind `help`); `BBS_LOG=off` disables it. Logging never changes output or exit code, and the file rotates to `bbs.log.1` above 1 MiB (under a lock on `bbs.log.lock`, so parallel runs are safe). Nothing is sent anywhere. `bbs log --group --kind unknown` and `--kind usage` show which commands and flags agents get wrong, so check them before editing this skill.

## Write commands: ask first

These change the shared server: `pr create`, `pr edit`, `pr comment` (including `pr comment edit` and `pr comment delete`), `pr thread` (reopen, resolve), `pr task` (reopen, resolve), `pr reviewer` (add, remove), `pr approve`, `pr unapprove`, `pr needs-work`, `pr merge`, `pr decline`. Run them only when the user explicitly asked for that specific action on that specific PR, and confirm first if in doubt. A request to "review", "look at" or "list" is never authorisation. Never run them as a test.

Bodies with shell-special characters (backticks, `$`, quotes, `<x>`): pass `pr comment --body-file PATH` or `pr create --description-file PATH` instead of `--body`/`--description`, and use `-` to read stdin, e.g. `bbs pr comment PROJ/repo 9 --body-file - <<'EOF'` with a quoted heredoc, or a file written first when the command runs inside a `sh -c '...'` wrapper. The text is sent unchanged except for one trailing newline, which is stripped. Giving both the inline and the file flag, or an empty file, is a usage error (exit 2); an unreadable file is exit 1.

## Bitbucket Server specifics

- Users are usernames/slugs (`alice.example`); `me` and the review commands look up your slug with `/users?filter=<username>`, so they also work when the slug differs from the username; `bitbucket.system-user` posts automatic comments (e.g. stale-PR notices), which can look contradictory on an open PR.
- Errors print as `error: bitbucket: HTTP <code>: msg`; exit 1 for API errors, 2 for usage errors. Usage errors, bad flag values included, are one `error: ...` line; `bbs pr` without a subcommand lists the subcommands in that line. A 401 with no server message reads `token rejected (expired or revoked?) — create a new one under Profile → Manage account → HTTP access tokens` (a token's expiry is fixed at creation and can't be checked ahead); a 401 with a server message is a permission error and keeps its text; Bitbucket's `400 Unknown Reason` HTML pages read `HTTP 400: Bad Request` (any detail after the status line is kept). Missing objects read `comment #9 not found in PR N`, `PR 99999 not found in PROJ/repo` or `not found: PROJ/repo`.
- Help for one group or subcommand only: `bbs help pr`, `bbs pr -h`, `bbs pr diff -h`, `bbs help pr diff` (same text as `bbs pr diff -h`), `bbs pr comment help` (the plain, `view`, `edit` and `delete` lines). A subcommand's `-h` lists its flags, single-letter ones with one dash (`-n`, `-r`, `-l`). Cheaper than the full `bbs --help`.
- PR and comment ids take an optional `#` (`#4711`), as copied from `pr comments`.
- A removed reviewer stays a participant (`participants[]`, role `PARTICIPANT`), so `pr view` no longer lists them as a reviewer but the server remembers them. The PR's author can't be a reviewer.
- `bbs pr` has no `activities` or `update`: use `pr comments --all`, `pr edit`, and `pr view --raw` for the raw PR JSON.
- In a worktree whose `origin` isn't the target repo, pass `PROJ/repo` explicitly.
- A ```suggestion fence in `--body-file` works as plain markdown; check it with `pr comment view`. There is no `--suggest` flag.
- `pr view` has no comment/task counts (the single-PR endpoint doesn't return them); use `pr comments`.

## Known gaps

- Write commands are covered by `httptest` tests only, never run against the live server.
- Untested live because the fixture repo lacks the data: `build status` and `tag list` with results (only `(none)` was seen), and a user whose slug differs from the username (only `httptest`).
- No `branch list --details`.
- `compare --diff` is rendered client-side from JSON (the server returns 406 for text there) and omits "No newline at end of file"; `pr diff` and `commit diff` are the server's own text diff.
- `compare --stat` shows counts but not ADD/MODIFY types; plain `compare` shows types.
- A branch or tag whose name looks like a hex hash is treated as a commit hash.
