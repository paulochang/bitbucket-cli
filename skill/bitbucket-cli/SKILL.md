---
name: bitbucket-cli
description: "Use the `bbs` CLI for a self-hosted Bitbucket Data Center 10.2.9: pull requests/PRs and code review, reading files and searching code in a remote repo, branches, tags, commits, compare, build status, any `PROJ/repo` reference (e.g. PROJ/my-repo), and PR writes the user asks for (reply to, edit or delete a comment, retitle or retarget with `pr edit`, resolve or reopen threads and tasks, add or remove reviewers, approve, merge). NOT GitHub (no gh), and NOT the Homebrew `bb` at /opt/homebrew/bin/bb."
---

# bbs CLI (Bitbucket Data Center 10.2.9, REST 1.0)

`[R]` in the commands below is the optional repo, `PROJ/repo` (e.g. `ACME/acme-site`), as the first positional. Left out, it is inferred from `git remote get-url origin` when you run inside a clone. Files under `references/` hold the detail; read one only when its row in "Deeper references" fits the task.

## Configuration

The CLI reads real env vars (`BITBUCKET_URL`, `BITBUCKET_TOKEN` = PAT sent as Bearer, `BITBUCKET_INSECURE`, `BITBUCKET_CA_FILE`, `BITBUCKET_CONFIG`; `BBS_LOG` and `BBS_LOG_FILE` control the usage log) or `~/.config/bitbucket-cli/config.json`; a set env var wins over the file. It never loads a dotenv file itself. The two that matter:

| Variable | Holds |
|---|---|
| `BITBUCKET_URL` | server base URL, as saved by `bbs login` or Bitbucket Setup (e.g. `https://bitbucket.example.com/git`) |
| `BITBUCKET_TOKEN` | HTTP access token (Profile → Manage account → HTTP access tokens) |

Provide them the way your machine provides secrets, or save the token once with the Bitbucket Setup app or `bbs login --token-stdin` (macOS keychain; a set env var still wins; never ask for the token in chat); `bbs check` verifies the configured login and `bbs logout` forgets it (`references/output-and-config.md`). A missing token makes every network command fail with a missing-token error. Run `bbs` from the directory whose repo it should infer, and **don't `cd` away** to load credentials: the working directory decides which repo is inferred.

```bash
bbs pr view 9
```

Never print the token or dump the environment (`env`, `printenv`). `BITBUCKET_INSECURE` takes any Go bool (`1`/`true`/`0`/`false`...); an explicit false overrides `insecure: true` in the config file, and a value Go can't parse as a bool is silently ignored. A 401 names where the token came from, never its value. No request follows a redirect (any 3xx is an error). More: `references/output-and-config.md`.

`bbs --version` or `bbs version` prints `bbs X.Y.Z (rev)` and needs no configuration.

## Repo argument

- `PROJ/repo` as first positional; lowercase keys work; personal repos are `~USER/repo`. There is no `--repo` flag (only `search --repo`): `bbs pr view 4710 --repo ACME/acme-site` fails with `no --repo flag; pass PROJ/repo as the first positional` (exit 2); write `bbs pr view ACME/acme-site 4710`.
- Omitted: inferred from `git remote get-url origin` (ssh, https `/git/scm/`, scp forms) of the current directory. Run from inside the target clone, or pass `PROJ/repo` explicitly.
- Commands with a path positional (`file cat|ls|find`, `commit view|diff`, `pr view` ID...) take a repo spec only when there is an extra positional. A lone `file ls X` inside a clone is a path; outside a clone it is a repo. List another repo's root with `bbs file ls PROJ/repo .`.
- In a worktree whose `origin` isn't the target repo, pass `PROJ/repo` explicitly.
- PR and comment ids take an optional `#` (`#4711`), as copied from `pr comments`.

## Output and stderr rules

- Default output is token-lean TSV with one header line, or `key: value` lines; dates are `YYYY-MM-DD`. Prefer it; use `--json` (pruned) or `--raw` (the server's data) only for exact fields.
- stdout carries records only. Status lines go to stderr in every mode: `(more: --start N)` when a list was cut, `no results`, `nothing to do: ...`, `warning: ...`, `(diff truncated by server...)`. Lists take `--limit N` (default 25, `0` = all; some commands differ: `file ls`, `file find`, `search`, `pr comments`; see `references/output-and-config.md`) and `--start N`; pass the server's `nextPageStart` through as-is.
- Don't add `2>&1` or `2>/dev/null`: the tool output already shows stderr, and it carries the more-hint and `no results`; `2>&1 | head` or `| grep` drops them, so a capped list looks complete.
- An empty list prints nothing on stdout (no header) and `no results` on stderr, exit 0 (when only part is empty, stderr says `no results: PART`, e.g. `no results: files`); under `--json` and `--raw` it is `[]` with stderr silent.
- A positional that starts with `-` goes after `--` (`bbs search -- -foo -bar`). A flag value that looks like a flag (starts with `-` and a letter) must be written with `=` (`--author=-x`); other values such as `--body "- item"`, `-1` and a lone `-` (stdin) are fine.
- Exit codes: 1 for API errors (`error: bitbucket: HTTP <code>: msg`), 2 for usage errors (one `error: ...` line). A 401 reading `token rejected (expired or revoked?)` means create a new token (Profile → Manage account → HTTP access tokens).
- Help for one group or subcommand only: `bbs help pr`, `bbs pr -h`, `bbs pr diff -h`, `bbs help pr diff` (same text as `bbs pr diff -h`), `bbs pr comment help`. Cheaper than the full `bbs --help`. All commands also accept `--insecure` and `--ca-file`.

Details, limits per command, measured sizes: `references/output-and-config.md`.

## Read commands (safe to run freely)

| Command | Purpose |
|---|---|
| `bbs me` / `bbs serverinfo` | `me` is the auth check (an expired or revoked token reports `treated as anonymous`); `serverinfo` also works anonymously, so it only proves connectivity |
| `bbs project list [--filter T]` / `bbs repo list [--project P] [--filter T]` | Discovery (many repos: filter) |
| `bbs repo view [R]` | Default branch, clone URLs, flags |
| `bbs repo merge-queue [R]` | Merge-queue settings: ID, BRANCH, ENABLED, MAX (read only) |
| `bbs repo default-tasks [R \| --project P]` | Default PR tasks (ID, SOURCE, TARGET, DESCRIPTION) that matching new PRs get |
| `bbs pr list [R] [--state OPEN\|MERGED\|DECLINED\|ALL] [--author U] [--at BRANCH \| --from BRANCH]` | PRs of one repo (default OPEN; `--state ALL` adds a STATE column; TITLE starts `[draft]`/`[queued]` when so); `--at` = target branch, `--from` = source branch |
| `bbs pr list --role author\|reviewer\|participant [--state S]` | Dashboard across all repos (adds REPO column, no repo arg) |
| `bbs pr view [R] ID` | `key: value` lines incl. `head` (11-char source head commit), reviewers, `comments:`/`tasks:` counts, `diff:` totals, merge status (`merge: blocked conflicted`), then description |
| `bbs pr changes [R] ID` / `pr commits [R] ID` | `TYPE PATH` list / commits; both default to all rows (`--limit 0`) |
| `bbs pr diff [R] ID [--stat\|--shortstat] [--path P] [--context N]` | `--stat` = per-file `+a -d` plus totals (cheap), `--shortstat` = totals only; `--path` takes the full repo-relative path (from `--stat`/`pr changes`) and downloads only that file |
| `bbs pr comments [R] ID [--all] [--limit N]` | Every thread complete, replies indented, with `[path:line[-END]]`, `[[resolved]]`, `TASK OPEN\|RESOLVED` markers, `[thumbsup 2]` reactions; bodies in full (can be large; pipe through `head` for a first look); no `--start`; `--all` adds approvals and other activity |
| `bbs pr comment view [R] ID COMMENT_ID` | One comment with its thread context (read-only; `pr comment` without `view` posts) |
| `bbs api get PATH [--max-bytes N]` | The escape hatch for anything without a command: GET any REST path; prints at most `--max-bytes` (default 65536, 0 = all) and then says so on stderr |
| `bbs branch list [R] [--filter T]` / `bbs tag list [R] [--filter T]` | NAME, COMMIT; default branch marked `*`, newest first (`branch list`) |
| `bbs commit list [R] [--branch REF] [--since REF] [--path P] [--no-merges]` | HASH, DATE, AUTHOR, MESSAGE |
| `bbs commit view [R] HASH` / `commit diff [R] HASH [--path P] [--context N\|--shortstat]` | Header (`commit:` 11-char hash, `date:` YYYY-MM-DD, `parents:`, `message:`) and changed files / diff, both against the first parent |
| `bbs compare [R] --from BASE --to TIP [--commits\|--files\|--stat\|--shortstat\|--diff [--path P] [--context N]]` | Default: commits list then files list; the mode flags are mutually exclusive. Natural git semantics (the CLI swaps the inverted API internally) |
| `bbs file cat [R] PATH [--at REF] [--lines A:B] [--numbers]` | Raw text; PATH is repo-relative; a 404 says which part is wrong: `not found: PROJ/repo`, `ref X not found in PROJ/repo` or `PATH not found at REF` |
| `bbs file ls [R] [PATH] [--at REF] [--recursive] [--long]` | One level (dirs end `/`); `--recursive` (`-r`) all files (cap 1000); `--long` (`-l`) sizes |
| `bbs file find [R] PATTERN [--at REF]` | Cap 200. `*` does not cross `/`, `**` does; plain text = case-insensitive substring |
| `bbs attachment get [R] ID\|attachment:RID/ID [-o FILE]` | A file attached to a PR comment; the `[name](attachment:2037/21673)` link is in the comment text of `pr comments`. Text to stdout, binary as `(binary, N bytes)`. **bbs can't upload**: save the file locally, ask the user to drag it into the comment box in the browser, then read it with this command (`references/read-commands.md`) |
| `bbs search QUERY... [--project P] [--repo PROJ/repo] [--ext E]` | Code search; `--repo` needs the full `PROJ/repo`; `--limit`/`--start` count files, not hits |
| `bbs build status [R] COMMIT_OR_REF` | STATE, KEY, NAME, DATE, URL; no builds = empty stdout and `no results` on stderr |
| `bbs build required [R]` | Required-build conditions: ID, KEYS (build parent keys), REF, EXEMPT, PR, QUEUE |
| `bbs log [--kind K] [--since YYYY-MM-DD] [--group] [--all] [--limit N] [--start N]` | The local usage log (failed runs), newest first; `--group` collapses to COUNT, KIND, COMMAND, ERROR |

Review, find-a-PR-by-source-branch and explore-a-repo workflows: `references/read-commands.md`.

Full rows, flags and edge cases: `references/read-commands.md`.

## Write commands: dry run, then ask first

Every **Write** command (`pr create`, `pr edit`, `pr comment` including `edit` and `delete`, `pr thread` and `pr task` reopen|resolve, `pr reviewer` add|remove, `pr reaction` add|remove, `build required` and `repo default-tasks` add|edit|delete, `pr approve`, `pr unapprove`, `pr needs-work`, `pr merge`, `pr decline`, `api post|put|delete`) is a dry run until `--apply`. It runs the reads it needs (version, comment, reviewers), sends no POST, PUT or DELETE and prints one line on stdout, exit 0: `would approve #9 (add --apply)`, `would comment on #9: 42 chars (add --apply)`, `would merge #9 into main (add --apply)`. A write with several steps prints one combined line (`would reopen #10, reply to #11 on #9: 1 char, resolve #10 again`). Under `--json` it is `{"dryRun":true,"would":"..."}`, with `dry run: add --apply to write` on stderr. With `--apply` the output is the result line.

The flow:
1. Run the command without `--apply`. This is always safe, so run it freely.
2. Show the `would ...` line to the user.
3. Rerun the same command with `--apply` only when the user explicitly asked for that specific write on that specific PR. A request to "review", "look at" or "list" is never authorisation. Never add `--apply` to test a command.

| Write command | Does |
|---|---|
| `bbs pr comment [R] ID (--body B \| --body-file PATH\|-) [--file PATH --line N\|S-E [--line-type ADDED\|REMOVED\|CONTEXT]] [--reply ID [--reopen]] [--task] [--apply]` | Posts a comment (`commented #ID`); `--file`/`--line` anchor it inline (`S-E` a range); `--reply` answers a comment; `--task` makes it a task |
| `bbs pr comment edit [R] ID COMMENT_ID (--body B \| --body-file PATH\|-) [--reopen] [--apply]` | Replaces the text of your own comment |
| `bbs pr comment delete [R] ID COMMENT_ID [--reopen] [--apply]` | Deletes a comment or task (refused when it has replies; `--reopen` for a resolved thread) |
| `bbs pr thread reopen\|resolve [R] ID ROOT_COMMENT_ID [--apply]` | Reopens or resolves a thread by its root comment |
| `bbs pr task reopen\|resolve [R] ID TASK_ID [--apply]` | Resolves or reopens a task (a comment marked `TASK` in `pr comments`) |
| `bbs pr reviewer add [R] ID [USER]... [--from-pr N] [--apply]` / `pr reviewer remove [R] ID USER... [--apply]` | Adds or removes reviewers |
| `bbs pr reaction add\|remove [R] ID COMMENT_ID EMOTICON [--apply]` | Reacts to a comment (`thumbsup`, `heart`, `+1`) or removes your reaction |
| `bbs build required add\|edit\|delete [R] [--apply]` | Required-build conditions (repo admin): `--key` = build *parent* key, `--ref branch:N\|pattern:G\|model:T\|any` |
| `bbs repo default-tasks add\|edit\|delete [R \| --project P] [--apply]` | Default PR tasks (repo admin); `--source`/`--target` take the `--ref` forms, default `any` |
| `bbs pr edit [R] ID [--title T] [--description D \| --description-file PATH\|-] [--to BRANCH] [--draft \| --ready] [--apply]` | Changes title, description, target branch or draft state; there is no `pr update` |
| `bbs pr create [R] --from BRANCH --title T [--to BRANCH] [--description D \| --description-file PATH\|-] [--reviewer USER]... [--reviewers-from N] [--draft] [--apply]` | Creates a PR (`created #N URL`) |
| `bbs pr approve\|unapprove\|needs-work [R] ID... [--apply]` / `pr merge [R] ID... [--strategy ID] [--message M] [--bypass-queue] [--apply]` / `pr decline [R] ID... [--apply]` | Set your review status (not on your own PR), merge or decline; take several PR ids. Check the `merge:` line of `pr view` before merging; a merge queue prints `queued #N (merge queue)`, not `merged` |
| `bbs api post\|put\|delete PATH [--body JSON \| --body-file PATH\|-] [--apply]` | Same PATH rule as `api get`; prefer a real command where one exists |

Other forms:
- Nothing to do: a no-op prints `nothing to do: ...` on stderr, exit 0, and sends nothing. A skipped item prints `warning: skipped X (author)` or `(inactive)` on stderr.
- Batch ids: `pr approve|unapprove|needs-work|merge|decline` take several PR ids, `pr merge P/r 9 10`. A first word with `/` is the repo and every other word must be a PR id (`pr approve 9 abc` is a usage error with no request). The ids run in turn; a failing one prints `error: #N: ...` on stderr and the rest still run; exit 1 if any failed. A dry run prints one line per id.
- A `--reopen` write that landed but could not resolve the thread again fails with `commented #N, but resolving thread #R again failed: ...; do not retry, run bbs pr thread resolve PROJ/repo ID R --apply` (exit 1, the result line is still printed); the same holds for `edited #N, but resolving thread #R again failed: ...` from `pr comment edit --reopen`. Do not rerun the write: run the printed `... --apply` command once, and only if the user asked for the original write.

Bodies with shell-special characters (backticks, `$`, quotes, `<x>`): pass `pr comment --body-file PATH` or `pr create --description-file PATH` instead of `--body`/`--description`, and use `-` to read stdin, e.g. `bbs pr comment PROJ/repo 9 --body-file - --apply <<'EOF'` with a quoted heredoc, or a file written first when the command runs inside a `sh -c '...'` wrapper. The text is sent unchanged except for one trailing newline, which is stripped. Giving both the inline and the file flag, or an empty file, is a usage error (exit 2); an unreadable file is exit 1.

Full rows, the list of no-op forms and workflows (reply to a resolved thread, tasks before a merge, same reviewers as PR N, retitle): `references/pr-writes.md`.

## Usage log

Every failed run (exit 1 or 2) is appended to `bbs.log` next to `config.json`, including argument values (`--body`, `--description`, `--title`, `--message` values are replaced by `<N chars>`; the error text is kept as is and can repeat values). `BBS_LOG=off` disables it. `bbs log --group --kind unknown` and `--kind usage` show which commands and flags agents get wrong. Details: `references/output-and-config.md`.

## Deeper references

| File | Covers | Read it when |
|---|---|---|
| `references/read-commands.md` | Full rows of the longer read commands (`pr view|changes|diff|comments`, `pr comment view`, `api get`, `commit`, `compare`, `file`, `search`, `build status|required`, `repo default-tasks|merge-queue`, `log`) and the review and exploring workflows | you need a flag, an output column or an edge case of a read command |
| `references/pr-writes.md` | Full rows of every write command, no-op and error forms, workflows for resolved threads, open tasks, reviewers and retitling | you are about to run a write the user asked for, or a write failed |
| `references/output-and-config.md` | Output conventions (per-command default limits, partial empties, measured sizes), connection details (redirects, context path, token source) and the usage log | a list looks cut or empty, you need per-command default limits or `--json` sizes, or a connection problem is unclear |
| `references/server-notes.md` | Error and 401 wording, Bitbucket Server specifics (users, participants, system user, missing endpoints) and known gaps | an error message is unclear, a result looks odd, or you wonder if something is supported |
