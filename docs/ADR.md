# ADR: bbs, a token-efficient Bitbucket Data Center CLI

Status: accepted (2026-10-15). A copy lives in the codebase-memory index (`manage_adr`, project `<index-project>`); keep the two in sync.

## PURPOSE
`bbs` is a token-efficient CLI for a self-hosted Bitbucket Data Center 8.19.29 (https://bitbucket.example.com/git), built mainly for AI agents.
- Most of its commands are reads: PRs, diffs, comments, files, code search, commits, branches and build status.
- It also has a few write commands (pr create/comment/approve/unapprove/needs-work/merge/decline). An agent may run these only after the user explicitly asks.
- The companion skill is `~/.claude/skills/bitbucket-cli/SKILL.md`.
- Its conventions come from the sibling project `jira-cli` (Jira Server 9.17.4).

## STACK
- Go 1.27 with the standard library only (`flag`, `net/http`, `encoding/json`). No third-party dependencies.
- Bitbucket REST APIs: `/rest/api/1.0`, `/rest/build-status/1.0` and `/rest/search/latest/search`.
- Authentication is a Personal Access Token sent as `Authorization: Bearer`. The current user comes from the `X-AUSERNAME` response header.
- Every request sends `X-Atlassian-Token: no-check`, so writes pass the XSRF check.
- Install with `go install ./cmd/bbs`, which puts the binary at `~/go/bin/bbs`. The name is `bbs` because Homebrew's unrelated bitbucket-cli already uses `bb`.

## ARCHITECTURE
- **`cmd/bbs/main.go`:** the dispatcher plus a command registry.
  - Each command file calls `register(cmd{name, order, usage, run})` from `init()`.
  - `main.go` builds the usage text from the registry, sorted by `order`.
  - Adding a command never touches `main.go`, which is what let several agents write command files in parallel.
- **`cmd/bbs/util.go`:** shared helpers.
  - `newFlags` gives every command `--json`, `--raw`, `--insecure` and `--ca-file`. `parse` allows flags and positionals in any order. `pageFlags` adds `--limit` (default 25, 0 = all) and `--start`.
  - `emitList`, `printTSV` and `moreHint` handle list output, and `prune` builds the `--json` output. `kv`, `str`, `decode` and `day` are small formatting helpers.
  - `repoArg` and `repoArgN` resolve the `PROJ/repo` argument (see PATTERNS).
- **Command files:**
  - `core.go`: me, serverinfo, project, repo
  - `pr.go`: list, view, diff, changes, comments, commits, plus the write commands
  - `code.go`: branch, tag, build
  - `commit.go`: commit, compare, and the JSON-to-unified-diff renderer
  - `file.go`: cat, ls, find
  - `search.go`: code search
- **`internal/client`:** the HTTP client and error decoding (`error: bitbucket: HTTP <code>: msg`).
  - `GetPaged` follows `nextPageStart` until `--limit` is reached, fetching at most 100 per page.
  - `GetText` fetches `/raw/` file text and `GetPlain` fetches text diffs.
  - `Post`, `Put` and `Delete` back the write commands.
  - `detect.go` finds the context path (see PATTERNS).
- **`internal/config`:** reads `BITBUCKET_URL`, `BITBUCKET_TOKEN`, `BITBUCKET_INSECURE`, `BITBUCKET_CA_FILE` and `BITBUCKET_CONFIG` from the environment, or from `~/.config/bitbucket-cli/config.json`.
  - It deliberately does NOT load `.env`. Callers source it by absolute path (`set -a; . /abs/path/.env; set +a`).
  - Callers must not `cd` to do so, because the working directory decides which repo is inferred.

## PATTERNS
- **Context path:**
  - The server root redirects (302) to `/git/`.
  - The client probes `application-properties`; a 200, 401 or 403 means the path is right.
  - On a 404 it reads the root's `Location` header, then tries `/git`, then `/bitbucket`.
  - The result is cached in `~/.config/bitbucket-cli/cache.json`.
- **Repo argument:**
  - The first positional is `PROJ/repo`. Lowercase works, and personal repos are written `~USER/repo`.
  - Without it, the repo comes from `git remote get-url origin`, in ssh, https (`/git/scm/`) or scp form.
  - `repoArgN(pos, n)` treats a positional as a repo only when there are n+1 positionals. Branch-like values therefore go in flags (`--at`, `--branch`, `--from`, `--to`).
- **Lean output:**
  - The default is TSV with one header line, or `key: value` lines.
  - Dates are trimmed to YYYY-MM-DD and hashes to 11 characters. Links, avatars and nested project/repo objects are dropped.
  - Paged lists end with `(more: --start N)`, where N is the server's `nextPageStart` unchanged.
  - `--json` is pruned (nested repos collapse to `PROJ/slug`) and puts the more-hint on stderr. `--raw` is the full response.
  - Measured sizes, text / json / raw: `pr list --limit 10` is 1.2 / 24 / 44 KB; `pr view` is 0.4 / 1.6 / 3.5 KB.
  - Help can be scoped (`bbs help pr`, `bbs pr diff -h`). Usage errors and unknown commands print a single line.
- **Diffs:**
  - The server returns plain text only when the request sends exactly `Accept: text/plain`. `GetPlain` sends that; `GetText` keeps `*/*` for `/raw/`.
  - `pr diff` fetches `.diff`. With `--path` it fetches `/diff/{path}`, which downloads just that file (1 KB instead of 19 KB).
  - `commit diff` fetches `commits/{id}/diff?since=<first parent>`. If the server answers 406, it falls back to the JSON renderer.
  - `src://` and `dst://` prefixes are rewritten to `a/` and `b/`.
  - Commit changes and diffs come back empty without `since`.
  - When `--path` matches nothing, the output hints that paths are repo-relative.
- **Compare:** the API's `from` is the tip and its `to` is the base. `bbs compare --from BASE --to TIP` keeps git's meaning and swaps the two internally.
- **PR comments:**
  - Anchors come from each activity's `commentAnchor`, collected across all of a comment's activities.
  - Replies nest under `comments[]` and are deduplicated by id.
  - Markers: `(old)` for the old side of the diff, `(outdated)`, `[resolved]`, and `TASK OPEN` / `TASK RESOLVED` for BLOCKER severity.
- **Search:**
  - The flags map to the `project:`, `repo:PROJ/slug` and `ext:` query modifiers.
  - Only lines containing `<em>` hits are printed, at most 5 per file. Tags are stripped before entities are decoded.
  - `--limit` counts files, not hits.
- **Errors and writes:**
  - HTML 404s become messages such as `PR N not found in P/r`.
  - Exit code 1 means an API error; 2 means a usage error.
  - `merge` and `decline` fetch the PR's version first. Reviews use `PUT /participants/{slug}`.
  - Every write prints one confirmation line.

## TRADEOFFS
- **Write commands:** they are tested only with httptest, never against the live server, to keep the live server safe.
- **Tests:**
  - Unit tests (`go test ./...`) use `httptest` fakes and need no network.
  - The live suite, `cmd/bbs/live_test.go` (build tag `live`), runs every read command against the real server. It builds the binary once, uses a temporary config and a neutral working directory, and a denylist guard refuses write subcommands. Run: load `.env`, then `BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/` (about 8s).
  - Its fixtures (ZETA/zeta-marketplace PR 9, ACME/acme-site PR 4711) are live data and may change; `BBS_LIVE_REPO`, `BBS_LIVE_PR`, `BBS_LIVE_COMMENTS=PROJ/repo:ID` and `BBS_LIVE_SEARCH` override them.
- **Compare diffs:** `compare --diff` is rendered from JSON, because `/compare/diff` returns 406 to text/plain. The `--stat` counts come from JSON fetched with `contextLines=0`.
- **PR view:** it shows no comment or task counts. The single-PR endpoint returns null `properties`; only the list endpoint has them.
- **PR comments:** bodies are printed in full, never truncated. For a 16-thread PR that is about 18 KB, against 146 KB raw.
- **Filtering and caps:**
  - `repo list --project --filter` filters on the client.
  - `file ls -r` is capped at 1000 lines and `file find` at 200; both print the more-hint when they stop.
- **Left out:** a branch details view and a default-branch column, because either would cost one API call per row.
- **Ambiguities and untested paths:**
  - A lone `file ls X` reads X as a path inside a clone, but as a repo outside one.
  - A ref name that looks like hex is taken as a commit hash.
  - Not exercised live, because the fixture repo lacks the data: build status and tags with results, and compare counts between branches that differ.

## PHILOSOPHY
- **Every output byte must earn its place.** Agents read the default output; JSON is an escape hatch, not the norm.
- **Never truncate silently.** Always print the more-hint or a cap notice.
- **Read freely, write only on explicit request.** A request to "review" or "list" never authorises a write.
- **Secrets never reach the transcript.** `.env` is only sourced, never printed, and a global env-guard PreToolUse hook enforces this.
- **Mirror jira-cli's conventions:** its flags, its exit codes (1 for API errors, 2 for usage errors) and TSV output. Agents can then carry the same habits across both tools.
- **Check against the live server before documenting.** The skill and this ADR record what the server was seen to do, not what the API docs imply.
