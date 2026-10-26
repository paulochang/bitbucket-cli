# ADR: bbs, a token-efficient Bitbucket Data Center CLI

Status: accepted (2026-10-15). A copy lives in the codebase-memory index (`manage_adr`, project `<index-project>`); keep the two in sync.

## PURPOSE
`bbs` is a token-efficient CLI for a self-hosted Bitbucket Data Center 8.19.29 (https://bitbucket.example.com/git), built mainly for AI agents.
- Most of its commands are reads: PRs, diffs, comments, files, code search, commits, branches and build status.
- It also has a few write commands (pr create/edit/comment/comment edit/thread reopen|resolve/task reopen|resolve/reviewer add|remove/approve/unapprove/needs-work/merge/decline). An agent may run these only after the user explicitly asks.
- The companion skill is `~/.claude/skills/bitbucket-cli/SKILL.md`.
- Its conventions come from the sibling project `jira-cli` (Jira Server 9.17.4).

## STACK
- Go 1.27 with the standard library only (`flag`, `net/http`, `encoding/json`). No third-party dependencies.
- Bitbucket REST APIs: `/rest/api/1.0`, `/rest/build-status/1.0` and `/rest/search/latest/search`.
- Authentication is a Personal Access Token sent as `Authorization: Bearer`. The current user's username comes from the `X-AUSERNAME` response header. `application-properties` is open to anonymous callers, so an expired or revoked token gets a 200 without that header: `me` reports the request as anonymous and names the token source (`BITBUCKET_TOKEN` or the config path). Its slug comes from `GET /users?filter=<username>`, matching `name` exactly (case-insensitive): `/users/{userSlug}` takes a slug, not a username.
- Every request sends `X-Atlassian-Token: no-check`, so writes pass the XSRF check.
- Install with `go install ./cmd/bbs`, which puts the binary at `~/go/bin/bbs`. The name is `bbs` because Homebrew's unrelated bitbucket-cli already uses `bb`.

## ARCHITECTURE
- **`cmd/bbs/main.go`:** the dispatcher plus a command registry.
  - Each command file calls `register(cmd{name, order, usage, run})` from `init()`.
  - `main.go` builds the usage text from the registry, sorted by `order`.
  - Adding a command never touches `main.go`, which is what let several agents write command files in parallel.
- **`cmd/bbs/util.go`:** shared helpers.
  - `newFlags` gives every command `--json`, `--raw`, `--insecure` and `--ca-file`. `parse` allows flags and positionals in any order, ends flag parsing at `--`, and turns every flag error except `-h` into a usage error. `pageFlags` adds `--limit` (default 25, 0 = all) and `--start`; `allFlags` (pr changes/commits) registers the same flags with default 0, so `-h` shows the real default.
  - `emitList`, `printTSV`, `moreHint` and `moreHintErr` (the stderr hint for `--json`/`--raw`) handle list output, and `prune` builds the `--json` output. `kv`, `str`, `decode` and `day` are small formatting helpers.
  - `repoArg` and `repoArgN` resolve the `PROJ/repo` argument (see PATTERNS).
  - `dispatch` also serves nested groups: a `cmdName` such as `"pr thread"` prints the lines of `registry["pr"]` that start with those words. `flagUsage` matches the flag set name word by word (`"pr comment view"` finds the `pr comment view|edit ...` line); a two-word name skips lines whose third word is a nested subcommand, so `"pr comment"` still finds the plain `pr comment ...` line. `dispatchOr(name, subs, def, args)` is dispatch with a default handler for a command that also does its own work: `pr comment` routes `view`/`edit` and runs `prComment` for anything else, so `pr comment help` prints the group's lines while `pr comment -h` is answered by prComment's own flag set. `num(m, key)` returns a number and whether it is present, because a comment's version can be 0.
- **Command files:**
  - `core.go`: me, serverinfo, project, repo
  - `pr.go`: list, view, diff, changes, comments, commits, comment view, plus the write commands
  - `pr.go` thread helpers: `prThreadIndex` (the `nested`/`rootOf` walk shared by `pr comments` and the root lookup) and `prCommentRoot(cl, base, cid)`, which returns a comment's root thread object with one `activities?fromType=COMMENT&fromId=<cid>&limit=1` request (plain `Get`, not `GetPaged`, which would force paging), checks that the first activity's comment is `cid` or holds it in its replies, and otherwise falls back to the full activity walk. A 404 on the lookup whose `exceptionName` is a missing PR, repository or project passes that error through; a bare 404 (no message, no exception) costs one `GET` of the PR, and if that 404s too its `PR N not found in P/r` is returned. Otherwise a 404, or an id absent after the walk, is `comment #ID not found in PR N`. Comment and PR ids are canonicalised with `strconv.Itoa` (`010`, `+10`, `#10` are 10), because they are compared with the server's ids as strings.
  - `code.go`: branch, tag, build
  - `commit.go`: commit, compare, and the JSON-to-unified-diff renderer
  - `file.go`: cat, ls, find
  - `search.go`: code search
  - `log.go`: the usage log (`logRun`, `logKind`, `redactArgs`) and `bbs log`, which reads it back
- **`internal/client`:** the HTTP client and error decoding (`error: bitbucket: HTTP <code>: msg`).
  - `GetPaged` follows `nextPageStart` until `--limit` is reached, fetching at most 100 per page. A page with `isLastPage:false` whose `nextPageStart` does not advance is an error (`server did not advance paging`), never a silent end; `file ls` and `listFiles` (`file find`, `file ls -r`) check the same.
  - `GetText` fetches `/raw/` file text and `GetPlain` fetches text diffs.
  - `Post`, `Put` and `Delete` back the write commands.
  - `detect.go` finds the context path (see PATTERNS).
  - `Error` keeps the messages and each `exceptionName`. A 401 with no JSON message reads as a rejected token, and a `NNN Unknown Reason` HTML page reads as the status text.
- **`internal/config`:** reads `BITBUCKET_URL`, `BITBUCKET_TOKEN`, `BITBUCKET_INSECURE`, `BITBUCKET_CA_FILE` and `BITBUCKET_CONFIG` from the environment, or from `~/.config/bitbucket-cli/config.json`.
  - `LogPath()` sits next to `CachePath()`: `BBS_LOG_FILE` when non-empty, else `bbs.log` in the config directory, and `""` when the home directory is unknown (logging off).
  - `BITBUCKET_INSECURE` is parsed with `strconv.ParseBool`, and an explicit false overrides the config file.
  - It deliberately does NOT load `.env`. Callers source it by absolute path (`set -a; . /abs/path/.env; set +a`).
  - Callers must not `cd` to do so, because the working directory decides which repo is inferred.

## PATTERNS
- **Context path:**
  - The server root redirects (302) to `/git/`.
  - The client probes `application-properties`; a 200, 401 or 403 means the path is right.
  - On a 404 it reads the root's `Location` header, then tries `/git`, then `/bitbucket`.
  - Candidates and probes are limited to the configured scheme and host:port, so the token never goes to a redirect target on another host (e.g. an SSO page answering 401).
  - The result is cached in `~/.config/bitbucket-cli/cache.json` only after a probe succeeds. If every probe fails (VPN down, timeout), the URL is used as given for that run and detection is retried next time. The first transport-level error ends detection, because every probe goes to the same host: a blackholed host costs one timeout, not four.
- **Repo argument:**
  - The first positional is `PROJ/repo`. Lowercase works, and personal repos are written `~USER/repo`.
  - Without it, the repo comes from `git remote get-url origin`, in ssh, https (`/git/scm/`) or scp form.
  - `repoArgN(pos, n)` treats a positional as a repo only when there are n+1 positionals. Branch-like values therefore go in flags (`--at`, `--branch`, `--from`, `--to`).
- **Lean output:**
  - The default is TSV with one header line, or `key: value` lines.
  - Dates are trimmed to YYYY-MM-DD and hashes to 11 characters. Links, avatars and nested project/repo objects are dropped.
  - Paged lists end with `(more: --start N)`, where N is the server's `nextPageStart` unchanged.
  - `--json` is pruned (nested repos collapse to `PROJ/slug`). `--raw` is the server's data: diffs print the body unchanged, lists print the server's values as one array (`search` and `file ls` included), and `serverinfo`/`repo view` add nothing (`baseUrl`/`defaultBranch` are `--json` only). Both put every more-hint on stderr, `search` included.
  - An empty list is `[]` under `--json` (prune empties it, `printGeneric` keeps the list type). Wrappers keep theirs too: `search` gives `{"results":[],"total":0}`, `compare` `{"changes":[],"commits":[]}`, diffs `{"diffs":[]}`.
  - Diff `--json` is `leanDiff`, built from the decoded `diffResp`: paths and lines are plain strings, and `binary`/`truncated` appear only when true (315 KB against 409 KB before, with the 3-line default, and 1.8 MB raw on a 38-file PR). It goes to `writeJSON` unpruned: prune drops `""`, which would lose blank diff lines.
  - `file cat --json` is `{path, at, content}`; `pr diff --stat --json` and `compare --stat --json` are `[{path, added, deleted}]`. None has a server JSON form, so `--raw` gives the same.
  - `file cat --lines` starting past the end prints `(file has N lines)` instead of nothing, on stderr under `--json`/`--raw`. `file ls` on a file prints the path, or `[{name, type: FILE}]` under `--json`.
  - `search --json` lists hit lines as `[{line, text}]` in numeric order; a map keyed by line number sorted them as text.
  - Measured sizes, text / json / raw: `pr list --limit 10` is 1.2 / 24 / 44 KB; `pr view` is 0.4 / 1.6 / 3.5 KB.
  - Help can be scoped (`bbs help pr`, `bbs pr diff -h`). Usage errors (bad flag values included) and unknown commands print a single `error:` line and exit 2; only a bare `bbs` prints the full help.
- **Diffs:**
  - All three diff commands default to 3 context lines (git's default); the server's own default is 10. `--stat` fetches with `contextLines=0`.
  - The server returns plain text only when the request sends exactly `Accept: text/plain`. `GetPlain` sends that; `GetText` keeps `*/*` for `/raw/`.
  - `pr diff` fetches `.diff`. With `--path` it fetches `/diff/{path}`, which downloads just that file (1 KB instead of 19 KB). With `--json`/`--raw` it uses the JSON `/diff` endpoint, like `commit diff`.
  - `commit diff` fetches `commits/{id}/diff?since=<first parent>`. If the server answers 406, it falls back to the JSON renderer.
  - `src://` and `dst://` prefixes are rewritten to `a/` and `b/`.
  - Commit changes and diffs come back empty without `since`.
  - When `--path` matches nothing, the output hints that paths are repo-relative.
- **Compare:** the API's `from` is the tip and its `to` is the base. `bbs compare --from BASE --to TIP` keeps git's meaning and swaps the two internally.
  - The default output has two lists (commits, changed files), which one `--start` cannot page. `--commits` and `--files` show one list with normal paging. The default caps each list at `--limit`, rejects `--start`, and names the mode in its hints: `(more: --commits --start N)`, `(more: --files --start N)`.
  - `--path` and `--context` apply only to `--diff`; with any other mode they are a usage error rather than silently ignored.
- **PR comments:**
  - Every activity page is fetched: a reply and its root, or a comment's EDITED and ADDED activities, can sit on different pages, so server paging would repeat comments and orphan replies. There is no `--start`; `--limit N` keeps the oldest N root threads and prints `(more: N threads, --limit 0)`.
  - Anchors come from each activity's `commentAnchor`, collected across all of a comment's activities.
  - Replies nest under `comments[]` and are deduplicated by id.
  - Markers: `(old)` for the old side of the diff, `(outdated)`, `[resolved]`, and `TASK OPEN` / `TASK RESOLVED` for BLOCKER severity.
  - `pr comment view` is `GET .../comments/{id}` plus `prCommentRoot`. The single GET has no `parent` key (live, 8.19.29): its keys are `author comments createdDate id permittedOperations properties severity state text threadResolved updatedDate version`, and a resolved root adds `threadResolvedDate` and `threadResolver`. `RestComment` documents `parent` and `reply`, but the server returns neither, and no query parameter asks for them. A draft (`state: PENDING`) skips `prCommentRoot` and is shown as its own root: draft review comments are not activities until the review is published (**assumed, not verified live**). The text is printed with CRLF normalised and only trailing whitespace trimmed, since leading indentation (a code block) is content an agent copies for `pr comment edit`.
  - `pr comment edit` reads, then writes: `GET .../comments/{id}` (for `version`, `permittedOperations.editable` and `threadResolved`), then `PUT .../comments/{id}` with `{"text", "version"}`. The version is sent as a JSON number and may be 0 (`num` checks presence, not non-zero); a response without it is an error rather than a guess. Not editable (only the author can) and resolved thread are refused before any PUT. `prMapWriteErr(err, cid, forbidden)` maps the PUT errors, and the thread and task PUTs reuse it: a 409 is "changed since it was read; run again" unless `Exceptions` or the message mention archived (then the server text passes through); a 401/403 with JSON messages is `forbidden: <server message>`; a JSON-less 401 keeps the token-rejected text. **Assumed, not verified live (a PUT would change shared data): a PUT with only `text` and `version` keeps `severity` and `threadResolved`.**
  - `pr thread reopen|resolve` sets `threadResolved` on the root comment: `GET .../comments/{id}` (version, `threadResolved`, `severity`), then `PUT .../comments/{id}` with exactly `{"version", "threadResolved"}` (`prThreadSet`). Resolving or reopening a thread does not bump the comment's `version`. A thread already in the wanted state is reported without a PUT. A task (BLOCKER) is refused, since its state is separate, and so is a reply, found with `prCommentRoot`, because a reply only reports its thread's state (it carries the root's `threadResolved`) and the server won't take it. `permittedOperations.transitionable` is not checked locally: it only appears to gate this, so the server decides and its 401/403 text goes through `prMapWriteErr`.
  - `pr task reopen|resolve` (`prTaskSet`): a task is a comment with `severity: BLOCKER` and `state: OPEN|RESOLVED` (an absent state counts as OPEN). `GET .../comments/{id}`, then `PUT .../comments/{id}` with exactly `{"state", "version"}`; a comment that is not a BLOCKER is a usage error pointing at `pr thread`, and a task already in the wanted state is reported without a PUT. This PUT was chosen over the equivalent `PUT .../blocker-comments/{id}` because the one `comments` route serves every comment id the other commands already take. The legacy `/tasks` API is deprecated and 404s on this server. Resolving a task bumps `version` (unlike a thread), so nothing is re-read after the single PUT. Whether a resolved thread blocks a task PUT is undocumented: a 400 goes through `prDiagnoseResolved` (it names the root when the thread is resolved, without the `--reopen` hint since `pr task` has no such flag; else the original error stays) and is not prevented. **Assumed, not verified live (a PUT would change shared data): the `{state, version}` body and the version bump.**
  - A resolved thread rejects a new reply with an HTML 400 and no message (observed). `prComment` diagnoses it only after the failure: on an HTTP 400 for a `--reply` POST, `prDiagnoseResolved(cl, base, cid, err)` GETs the target (a reply reports its thread's `threadResolved`) and, if resolved, names the root (`prCommentRoot`): `thread #ROOT is resolved; reopen it with bbs pr thread reopen or pass --reopen`. An open thread, or a failing diagnosis GET, keeps the original error. `--reopen` (only with `--reply`, else a usage error; also on `pr comment edit`) wraps the write in `withThreadOpen`: root lookup (`prCommentRoot`), and for a resolved root PUT `{version, threadResolved:false}` with the version of the root `prCommentRoot` already returned (a GET only if it lacks one), write, GET root again, PUT `{version, threadResolved:true}`. The re-read matters: editing a root bumps its `version`, while reopening and resolving do not. The thread is resolved again even when the write failed (errors joined), and a failed reopen skips the write. `edit --reopen` reads the comment first to refuse a non-editable one before the thread is touched, then again inside the write for the version. Resolving again records the token's user as the resolver. Step lines (`reopened #R`, `resolved #R`) go to stdout, or to stderr under `--json` (`prStep`), so stdout stays the one comment object; the result line comes last.
  - `fromId` on `activities` starts the page at the activity of the thread's root, for a reply too (including replies two levels deep). Replies have no activity of their own. An unknown id is an HTML 404.
  - A reply reports its thread's `threadResolved`, so a failed reply needs one GET of the target, with no root lookup. Only a root carries `threadResolver`/`threadResolvedDate`.
  - `version` can be 0 (replies often are). It is printed, and `--json` keeps it, because `prune` drops only nulls and empty strings, arrays and objects, never 0 or false.
  - `permittedOperations` is `{editable, transitionable, deletable}`: `editable` is true only for the author, so `edit` can refuse before the PUT.
- **Search:**
  - The flags map to the `project:`, `repo:PROJ/slug` and `ext:` query modifiers.
  - Only lines containing `<em>` hits are printed, at most 5 per file. Tags are stripped before entities are decoded.
  - `--limit` counts files, not hits.
- **Errors and writes:**
  - HTML 404s become messages such as `PR N not found in P/r`, or `comment #C not found in PR N` for a comment path.
  - A 401 with no JSON message (HTML or empty) reads `token rejected (expired or revoked?) — create a new one under Profile → Manage account → HTTP access tokens`. A 401 with a JSON message is a permission error and keeps the server's text. The token expiry can't be read in advance.
  - A bare HTML page whose stripped text starts with `<status> ` (Bitbucket's `400 Unknown Reason ...`) reads as `http.StatusText`, e.g. `HTTP 400: Bad Request`, keeping a detail after the status line (`409 Conflict: repository is archived` reads `Conflict: repository is archived`); a non-standard code (520) has no status text and keeps the stripped text. Other HTML keeps its stripped text.
  - `/raw/` returns the same bare HTML 404 for a missing file, repo, project or ref. On a 404 `file cat` probes the repo and then `/commits?until=REF` to report which one is wrong.
  - `pr changes`, `commit view` and `compare` share `printChanges`: renames read `MOVE new (from old)`.
  - Exit code 1 means an API error; 2 means a usage error.
  - `merge` and `decline` fetch the PR's version first. Reviews use `PUT /participants/{slug}`, with the slug looked up as in STACK.
  - `pr edit` (`prEdit`): `GET .../pull-requests/{id}`, then `PUT` with the full-field body `{version, title, description, reviewers}` read from the GET, because the spec doesn't say what an omitted field does and Bitbucket has dropped omitted reviewers before. `version` is a JSON number (`num`; a missing one is an error and sends no PUT). Reviewers go back as `[{"user":{"name"}}]` only. `toRef` is sent only with `--to`, as `{id, repository:{slug, project:{key}}}` built from the GET's `toRef.repository` (the GET's whole map would pair the new id with the old `displayId` and `latestCommit`); `draft` only with `--draft`/`--ready`. If every override equals the current value, `#N unchanged` and no PUT. A description can't be cleared (`readBody` rejects an empty file, an empty `--description` counts as absent). Errors: `prMapWriteErr` is not used, since it would call any non-archived 409 a stale version, wrong for the duplicate-target, source-equals-target, nothing-to-merge and reviewer-can't-be-added 409s. Only a 409 whose `Exceptions` or message mention "out of date"/`OutOfDate` becomes `PR #N changed since it was read; run again` (`prWrapErr`, so `errors.As` still finds the 409); everything else keeps the server's message. Observed (agents' `curl` on ACME/acme-site #4712 and #4710): a PUT of `{version, title, description, reviewers}` answers 200, bumps the version and keeps reviewers and `draft`. **Assumed, not verified live (a PUT would change shared data): that echoing reviewers by name keeps their approvals, and the `--to` and `draft` writes themselves.**
  - Every write prints one confirmation line per action (per user for `pr reviewer`).
  - `pr reviewer add|remove` (`prReviewerSet`): `POST .../pull-requests/{id}/participants` with `{"user":{"name"},"role":"REVIEWER"}`, and `DELETE .../participants/{slug}` (escaped like `prReview`), per the 8.19 swagger. Neither needs the PR version. The slug comes from the PR's own `reviewers[]` (name and slug both match, ignoring case), so `remove` needs no `/users` lookup. A removed reviewer stays a participant, so "not a reviewer" means "not in `reviewers[]`". Decisions are local and made first, before any request: already a reviewer, the author (`USER is the author`, no error) and, for remove, not a reviewer are lines without a request. After each POST the response's `user` joins the local list and after a DELETE the user leaves it, so a user typed twice by name and slug is a no-op the second time. `add --from-pr N` (not on `remove`: an unknown flag) reads PR N of the same repo after the target and merges its `reviewers[].user` after the explicit users (repeats dropped, ignoring case); N equal to the target (after `prID`, so `#95` is `95`) is a usage error before any request. The order of checks is: already a reviewer, the author, inactive (`skipped USER (inactive)`, only for a copied user whose `active` is `false`; an explicit user is sent as typed), then the POST. `pr create --reviewers-from N` reads PR N in the target repo after argument validation and before the `default-branch` GET, merges its reviewers with `--reviewer`, and drops copied users that are the token's user (`cl.Username()`, already captured from the source GET's `X-AUSERNAME`) or inactive, each with a stderr line, so one deactivated reviewer does not fail the create; an explicit `--reviewer` is passed through and left to the server. **Assumed: the server's answer to an inactive or author reviewer in a create body.** Writes go one at a time and one failing user does not stop the rest: the lines of the others are already printed, and the end is `prWrapErr("reviewer changes failed: u1: m1; u2: m2", errors.Join(errs...))`, so `errors.As` still finds the first `*client.Error` (the usage log records `api` with its status). A 404 with no JSON message becomes `u: not found (no such user?)`, because the bare HTML 404 would read `PR N not found` through `notFound`; a JSON message is kept. Under `--json`/`--raw` the lines go to stderr and stdout is the PR's `reviewers` (the POST returns a participant and the DELETE nothing), read again after a write and taken from the first read when nothing was written; a missing `reviewers` is `[]` also under `--raw`. **Assumed, not verified live (a write would change shared data): the DELETE itself and its 204, and the server's answer for an unknown user, the author and a merged or declined PR.**
  - Free-text bodies (`pr comment --body-file`, `pr create --description-file`) go through `readBody`: `-` reads stdin, and exactly one trailing `\n` or `\r\n` is stripped (what editors and heredocs append) and nothing else, so a deliberate second newline survives. Inline values are sent as given. Both flags, neither when required (`readBody`'s `need` names the command: `pr comment needs --body or --body-file`), or an empty file or stdin is a usage error; a read failure is a plain error (exit 1). An empty inline `--description` is still treated as absent.
- **Usage log:**
  - `main()` works out the exit code and a kind, calls `logRun`, then exits. Kinds: `unknown` (unknown command or subcommand; a bare `bbs` too, checked before the `usageError` test because `errNoCommand` is one), `usage`, `api` (with the HTTP status) and `error`. Failed runs are always logged; `BBS_LOG=all` adds successes and `-h`, `BBS_LOG=off` disables it.
  - Records are JSONL: timestamp, build revision (`debug.ReadBuildInfo`, 11 chars, `+dirty`), kind, exit, status, redacted args, error, cwd, `agent` (`CLAUDECODE` set) and duration. The cwd is kept because it decides the inferred repo.
  - `redactArgs` replaces the values of `--body`, `--description`, `--title` and `--message` with `<N chars>` in the `--f v`, `--f=v`, `-f v` and `-f=v` forms, plus every following token up to the next `-`-prefixed one (unquoted text spills into positionals; a trailing repo or id may be hidden too), and stops at `--`. The token is never in argv, and file contents behind `--body-file` are never read into the log. The file is created with mode 0600.
  - Logging never fails a run: every error is ignored and output and exit code are unchanged. At 1 MiB the file is renamed to `bbs.log.1` (one generation). Size check, rename and append run under `syscall.Flock` on `bbs.log.lock` (unix; a no-op elsewhere), so concurrent runs rotate once and never overwrite `.1` with a fresh file.
  - Errors that rewrite an API failure's message (`prMsgError`: the resolved-thread diagnosis, `prMapWriteErr`, comment-not-found) unwrap to the `*client.Error`, so they log as `api` with the status.
  - `bbs log` reads it back (TSV, newest first; `--group` collapses to count, kind, command and error with quoted input normalised, the command being the longest registered command path from the usage lines (`pr comment view`, `pr thread resolve`), never a positional, for reviewing which skill wording agents get wrong).
  - Tests that run `main()`, and the live suite's `bbsIn`, clear `BBS_LOG_FILE`/`BBS_LOG` and point `HOME` and `BITBUCKET_CONFIG` into a temp dir, so the log never reaches the real `~`.

## TRADEOFFS
- **Usage log:** a local file only. Nothing is sent anywhere, and there is no telemetry. The cost is that argv and cwd are on disk (0600, free-text flags redacted); search terms and paths are kept because they are what makes the log useful.
- **Live guard and `--role`:** `liveRefused` refuses any argv token that is a denied write subcommand, including `reviewer`; it skips the value of `--role`, so the read-only `pr list --role reviewer` stays allowed (`--role=reviewer` is one token and was never refused).
- **Write commands:** they are tested only with httptest, never against the live server, to keep the live server safe.
- **Tests:**
  - Unit tests (`go test ./...`) use `httptest` fakes and need no network.
  - The live suite, `cmd/bbs/live_test.go` (build tag `live`), runs every read command against the real server. It builds the binary once, uses a temporary config and a neutral working directory, and a denylist guard refuses write subcommands. `TestLiveGuardDeniesWrites` checks, without network, that every usage line marked `(write)` in the registry is in the denylist. Run: load `.env`, then `BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/` (about 8s).
  - Its fixtures (ZETA/zeta-marketplace PR 9, ACME/acme-site PR 4711) are live data and may change; `BBS_LIVE_REPO`, `BBS_LIVE_PR`, `BBS_LIVE_COMMENTS=PROJ/repo:ID` and `BBS_LIVE_SEARCH` override them.
- **Compare diffs:** `compare --diff` is rendered from JSON, because `/compare/diff` returns 406 to text/plain. The `--stat` counts come from JSON fetched with `contextLines=0`.
- **PR list by branch:** `--at` is the target branch (`at=<ref>`); `--from` is the source branch and sends `at=<ref>&direction=OUTGOING`. The server takes one `at`, so the two can't be combined, and the `--role` dashboard takes neither.
- **PR view:** `head` is the 11-char `fromRef.latestCommit` (after `from`), to check whether a comment anchor or build is on the latest push; `--json` and `--raw` already carry it. It shows no comment or task counts. The single-PR endpoint returns null `properties`; only the list endpoint has them.
- **Threads versus tasks:** they are independent. Resolving a thread does not complete the tasks in it, and `pr thread` refuses a task id rather than guess which state was meant.
- **Tasks versus threads:** `pr task` is a separate command from `pr thread` rather than one `resolve` that picks by severity: the two states are independent, and a wrong guess would change the wrong one. Each refuses the other's ids with a pointer to the right command.
- **PR comments:** bodies are printed in full, never truncated. For a 16-thread PR that is about 18 KB, against 146 KB raw.
- **Filtering and caps:**
  - `repo list --project --filter` filters on the client.
  - `file ls -r` is capped at 1000 lines and `file find` at 200; both print the more-hint when they stop, on stderr under `--json`/`--raw`.
  - `file ls` on a file still fetches a 1000-line page of it. A 1-entry first page would save that, but would add a request to every directory listing, the common case.
- **Left out:** a branch details view and a default-branch column, because either would cost one API call per row.
- **Ambiguities and untested paths:**
  - A lone `file ls X` reads X as a path inside a clone, but as a repo outside one.
  - A ref name that looks like hex is taken as a commit hash.
  - Not exercised live, because the fixture repo lacks the data: build status and tags with results, and a user whose slug differs from the username.

## PHILOSOPHY
- **Every output byte must earn its place.** Agents read the default output; JSON is an escape hatch, not the norm.
- **Never truncate silently.** Always print the more-hint or a cap notice.
- **Read freely, write only on explicit request.** A request to "review" or "list" never authorises a write.
- **Secrets never reach the transcript.** `.env` is only sourced, never printed, and a global env-guard PreToolUse hook enforces this.
- **Mirror jira-cli's conventions:** its flags, its exit codes (1 for API errors, 2 for usage errors) and TSV output. Agents can then carry the same habits across both tools.
- **Check against the live server before documenting.** The skill and this ADR record what the server was seen to do, not what the API docs imply.
