---
name: bitbucket-cli
description: Use the `bbs` CLI (Go, ~/go/bin/bbs) to read a self-hosted Bitbucket Data Center 8.19.29 (https://bitbucket.example.com/git). Use for Bitbucket, bitbucket.example.com, pull requests/PRs, code review on Bitbucket, reading files or searching code in a remote repo, branches, tags, commits, compare, build status, or any `PROJ/repo` reference (e.g. ZETA/zeta-marketplace, ACME/acme-site). NOT GitHub (no gh), and NOT the Homebrew `bb` binary at /opt/homebrew/bin/bb, which is a different tool.
---

# bbs CLI (Bitbucket Data Center 8.19.29, REST 1.0)

Source: `/path/to/bitbucket-cli`. Reinstall after code changes with `go install ./cmd/bbs` (installs to `~/go/bin`, which is on PATH). This skill file lives in the repo at `skill/bitbucket-cli/` and `~/.claude/skills/bitbucket-cli` is a symlink to it, so edit it there and commit.
Tests, from the repo root: `go test ./...` (unit, `httptest`, no network). Live read-only suite: `set -a && . ./.env && set +a && BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/` (about 8s; it refuses write subcommands). If its fixtures change, override them with `BBS_LIVE_REPO=PROJ/repo`, `BBS_LIVE_PR=ID`, `BBS_LIVE_COMMENTS=PROJ/repo:ID` and `BBS_LIVE_SEARCH=TERM`.

## Configuration

The CLI reads real env vars (`BITBUCKET_URL`, `BITBUCKET_TOKEN` = PAT sent as Bearer, `BITBUCKET_INSECURE`, `BITBUCKET_CA_FILE`, `BITBUCKET_CONFIG`) or `~/.config/bitbucket-cli/config.json`. It does **not** load `.env` itself. Each Bash call is a fresh shell, so load the `.env` inline by absolute path, **without `cd`**: the working directory decides which repo is inferred.

```bash
set -a && . /path/to/bitbucket-cli/.env && set +a && bbs pr view 9
```

Never print, cat, grep or `Read` the `.env` file (a hook blocks it): it holds the PAT and other secrets. Never dump the environment (`env`, `printenv`) after sourcing it. The context path `/git` is auto-detected (root 302s to `/git/`) and cached in `~/.config/bitbucket-cli/cache.json`.

## Repo argument

- `PROJ/repo` as first positional; lowercase keys work; personal repos are `~USER/repo`.
- Omitted: inferred from `git remote get-url origin` (ssh, https `/git/scm/`, scp forms) of the current directory. Run from inside the target clone, or pass `PROJ/repo` explicitly.
- Commands with a path positional (`file cat|ls|find`, `commit view|diff`, `pr view` ID...) take a repo spec only when there is an extra positional. A lone `file ls X` inside a clone is a path; outside a clone it is a repo. List another repo's root with `bbs file ls PROJ/repo .`.

## Read commands (safe to run freely)

| Command | Purpose |
|---|---|
| `bbs me` / `bbs serverinfo` | Auth and connectivity check |
| `bbs project list [--filter T]` / `bbs repo list [--project P] [--filter T]` | Discovery (many repos: filter) |
| `bbs repo view [R]` | Default branch, clone URLs, flags |
| `bbs pr list [R] [--state OPEN\|MERGED\|DECLINED\|ALL] [--author U] [--at BRANCH]` | PRs of one repo (default OPEN; `--state ALL` adds a STATE column) |
| `bbs pr list --role author\|reviewer\|participant [--state S]` | Dashboard across all repos (adds REPO column, no repo arg) |
| `bbs pr view [R] ID` | `key: value` lines incl. reviewers and merge status (`merge: blocked conflicted`, from canMerge/conflicted/vetoes), then description |
| `bbs pr changes [R] ID` / `pr commits [R] ID` | `TYPE PATH` list / commits |
| `bbs pr diff [R] ID [--stat] [--path P] [--context N]` | `--stat` = per-file `+a -d` plus totals (cheap); else unified diff with `a/ b/` paths. `--path` takes the full repo-relative path (copy it from `--stat`/`pr changes`) and downloads only that file |
| `bbs pr comments [R] ID [--all]` | Threads, replies indented: `#id author date [path:line] [(old)] [(outdated)] [[resolved]] [TASK OPEN\|RESOLVED]: text`. `(old)` = anchored on the removed side, `(outdated)` = the line has since changed. Bodies are printed in full (can be large: 18KB for a 16-thread PR); pipe through `head` for a first look. `--all` adds approvals and other activity |
| `bbs branch list` / `tag list [R] [--filter T]` | NAME, COMMIT; default branch marked `*`, newest first |
| `bbs commit list [R] [--branch REF] [--since REF] [--path P] [--no-merges]` | HASH, DATE, AUTHOR, MESSAGE |
| `bbs commit view [R] HASH` / `commit diff [R] HASH [--path P] [--context N]` | Header and changed files / diff, both against the first parent |
| `bbs compare [R] --from BASE --to TIP [--stat\|--diff] [--path P]` | Commits+files (default), per-file `+a -d` counts (`--stat`, same format as `pr diff --stat`), or diff of what TIP adds over BASE. Natural git semantics; the CLI swaps internally because Bitbucket's API is inverted |
| `bbs file cat [R] PATH [--at REF] [--lines A:B] [-n]` | Raw text; `-n` numbers lines; binary prints `(binary, N bytes)` |
| `bbs file ls [R] [PATH] [--at REF] [-r] [-l]` | One level (dirs end `/`); `-r` all files (cap 1000); `-l` sizes |
| `bbs file find [R] PATTERN [--at REF]` | Cap 200. `*` does not cross `/`, `**` does; a pattern without `/` matches basenames; plain text = case-insensitive substring |
| `bbs search QUERY... [--project P] [--repo PROJ/repo] [--ext E]` | Code search; `--repo` needs the full `PROJ/repo`. Prints `PROJ/repo:path` then `  LINE: text` (max 5 per file, then `... +N more`), footer `(N files)` = total matching files. `--limit`/`--start` count files, not hits. `project:`/`repo:`/`ext:` modifiers come from the flags |
| `bbs build status [R] COMMIT_OR_REF` | STATE, KEY, NAME, DATE, URL; `(none)` when no builds |

## Output conventions

Default output is token-lean TSV with one header line, `key: value` lines, and dates as `YYYY-MM-DD`. The PR REVIEW column reads `1/3ok,1nw` = approved/total reviewers plus needs-work count. Lists take `--limit N` (default 25, `0` = all) and `--start N`; when truncated the last line is `(more: --start N)`. The server's `nextPageStart` can skip numbers, so pass it through as-is. With `--json`/`--raw` the more-hint goes to stderr.

Prefer the default text. Measured (text / `--json` / `--raw`): `pr list --limit 10` 1.2KB / 24KB / 44KB; `pr view` 0.4KB / 1.6KB / 3.5KB; `pr comments` on a 16-thread PR 18KB / 131KB / 146KB. `--json` is pruned (no self links or avatars), `--raw` is the full response; use them only for exact fields. All commands also accept `--insecure` and `--ca-file`.

## Agent workflows

Reviewing a PR:
1. `pr view` (state, reviewers, merge status)
2. `pr changes` or `pr diff --stat` (size and shape)
3. `pr diff --path P` per relevant file (never dump a big full diff first)
4. `pr comments` (existing discussion and open tasks)
5. `file cat --at <from-branch> --lines A:B` for surrounding context

Exploring an unknown repo: `repo view` → `file ls` → `file find` → `search` → `file cat --lines`.

## Write commands: ask first

These change the shared server: `pr create`, `pr comment`, `pr approve`, `pr unapprove`, `pr needs-work`, `pr merge`, `pr decline`. Run them only when the user explicitly asked for that specific action on that specific PR, and confirm first if in doubt. A request to "review", "look at" or "list" is never authorisation. Never run them as a test.

## Bitbucket Server specifics

- Users are usernames/slugs (`alice.example`); `bitbucket.system-user` posts automatic comments (e.g. stale-PR notices), which can look contradictory on an open PR.
- Errors print as `error: bitbucket: HTTP <code>: msg`; exit 1 for API errors, 2 for usage errors. Missing objects read `PR 99999 not found in PROJ/repo` or `not found: PROJ/repo`.
- Help for one group or subcommand only: `bbs help pr`, `bbs pr -h`, `bbs pr diff -h`. Cheaper than the full `bbs --help`.
- `pr view` has no comment/task counts (the single-PR endpoint doesn't return them); use `pr comments`.

## Known gaps

- Write commands are covered by `httptest` tests only, never run against the live server.
- Untested live because the fixture repo lacks the data: `build status` and `tag list` with results (only `(none)` was seen), and `compare` between branches that actually differ (only success was checked, not the counts).
- No `branch list --details`.
- `compare --diff` is rendered client-side from JSON (the server returns 406 for text there) and omits "No newline at end of file"; `pr diff` and `commit diff` are the server's own text diff.
- `compare --stat` shows counts but not ADD/MODIFY types; plain `compare` shows types.
- A branch or tag whose name looks like a hex hash is treated as a commit hash.
