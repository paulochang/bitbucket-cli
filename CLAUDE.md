# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

`bbs` is a token-efficient CLI, built mainly for AI agents, for a self-hosted Bitbucket Data Center 10.2.9 (the server comes from `bbs login`, Bitbucket Setup or `BITBUCKET_URL`; nothing company-specific is hard-coded, and real server or company values never go in the repo). Go 1.27, standard library only: don't add dependencies. Design decisions and observed server behaviour are recorded in `docs/ADR.md`; read it before changing how a command talks to the server.

## Commands

```bash
go build ./... && go vet ./... && go vet -tags live ./...   # vet the opt-in live suite too; it has its own build tag
gofmt -l .                                                  # must print nothing
go test ./...                                               # unit tests, httptest fakes, no network
go test ./cmd/bbs/ -run TestPrCommentsActivityAnchor -v            # a single test
go run ./cmd/bbs <command>                                  # try a change without installing; install bbs only from the .pkg (a ~/go/bin/bbs shadows /usr/local/bin/bbs on PATH: remove a stale one)

# Live read-only suite against the real server (about 10s); needs BITBUCKET_URL and BITBUCKET_TOKEN set.
# -count=1 skips cached results.
BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/

# macOS packaging (macos/, scripts/; mirrors jira-cli)
scripts/make-icon.sh              # after editing macos/AppIcon.svg: regenerate macos/AppIcon.icns (needs rsvg-convert from Homebrew), then commit both
TEAM_ID=… NOTARY_PROFILE=… scripts/package-macos.sh  # reads VERSION (an argument or $VERSION overrides, for test builds): dist/bbs-VERSION.pkg (installs /usr/local/bin/bbs, /Applications/Bitbucket Setup.app and the Claude Code plugin in /usr/local/share/bitbucket-cli/claude-plugin) inside dist/bbs-VERSION.dmg, plus dist/bitbucket-cli-VERSION.plugin and dist/bitbucket-cli-skill-VERSION.zip for a manual upload to the Claude app; signs/notarizes when identities and the profile exist; needs Xcode's swiftc
scripts/release.sh [--dry-run]    # on a clean main equal to origin/main: checks VERSION, CHANGELOG.md and the tags, tags v$VERSION, runs package-macos.sh; never pushes or publishes. Then `git push origin vX.Y.Z` and publish a GitHub release with only the new `dist/bbs-X.Y.Z.dmg` and the `CHANGELOG.md` section as notes (`gh release create`; `release.sh` prints the command)
```

Bitbucket Setup.app (`macos/BitbucketSetup.swift`) only drives the CLI: `bbs check --json --token-stdin` to verify, `bbs login --token-stdin` to save (token to the keychain), and `claude plugin ... --json` for the plugin. The token never goes in argv. `macos/scripts/postinstall` first puts the app at `/Applications/Bitbucket Setup.app`: when that path holds a Setup app with another bundle id (the old `biz.netcentric.bitbucket-cli.setup`), Installer never replaces it but installs the new one as `Bitbucket Setup.localized/Bitbucket Setup.app` (`-1.localized`, ...), and it decides that before any script runs, so a preinstall can't help. The script moves the newest copy into place and deletes the leftover folders, touching only bundle ids that end in `.bitbucket-cli.setup` (tested in `scripts/postinstall_test.go`); then it opens the app after a double-click install. Build settings come from the environment of `scripts/package-macos.sh` (listed in its header): `PKG_ID`, `PLUGIN_MARKETPLACE` (default `bitbucket-cli-marketplace`), `PLUGIN_OWNER`, `BITBUCKET_SERVER_URL` (empty by default). The script stamps them into the app's Info.plist as `BitbucketPluginID` and `BitbucketDefaultServerURL`; the app prefills its server field from the saved login (`bbs check`), else that key, else empty, and only accepts https.

The live suite's fixtures are live data, so they can change. Override them with `BBS_LIVE_REPO=PROJ/repo`, `BBS_LIVE_PR=ID`, `BBS_LIVE_COMMENTS=PROJ/repo:ID` and `BBS_LIVE_SEARCH=TERM`. The `attachment get` check has no default fixture: it runs only with `BBS_LIVE_ATTACHMENT=PROJ/repo:ID` and is skipped otherwise.

To try a command against the server, bbs needs `BITBUCKET_URL` (e.g. `https://bitbucket.example.com/git`) and an HTTP access token: either both in the environment (`BITBUCKET_TOKEN` wins over a saved token) or saved once with Bitbucket Setup.app / `bbs login --token-stdin` (macOS keychain). The live suite always needs both in the environment. The CLI never reads a dotenv file itself. Don't `cd` to load credentials: the working directory decides which repo is inferred. Example: `bbs pr view ACME/acme-site 4711`.

## Hard rules

- **`.env` holds several unrelated secrets.** Never print it, in whole or in part. Only source it. The global env-guard hook blocks other uses; switch to an allowed form rather than working around it.
- **Treat the live server as production.** Only run read commands against it. Never run `pr create|edit|comment|comment edit|comment delete|thread|task|reviewer|reaction|approve|unapprove|needs-work|merge|decline`, `build required add|edit|delete`, `repo default-tasks add|edit|delete` or `api post|put|delete` as a test (`pr comment view` and `api get` are the reads in that group), nor `login`/`logout` (they overwrite the saved keychain token and config). A write without `--apply` is a dry run and sends nothing, but the live guard still refuses it. Write commands are tested with httptest in the committed suites. The only code that writes to a real server is an optional, untracked local suite, `cmd/bbs/playground_local_test.go` (build tag `playground`, excluded via `.git/info/exclude`), which writes only to the throwaway repo named in `BBS_PLAYGROUND_REPO` and cleans up after itself; never point it at a shared repo and never combine it with the `live` tag.
- **Commit messages:** one line, no body, no trailers, no ticket prefix.

## Codebase index

The repo is indexed in codebase-memory-mcp as project `<index-project>`. Use `search_graph` → `trace_path` / `get_code_snippet` for "where is X / who calls Y" before grepping. The index also holds a copy of the ADR (`manage_adr`):
- When `docs/ADR.md` changes, update the matching section with `mode: set_sections`.
- The index copy has an 8000-character limit, so it is a condensed version.
- Keep the same section names: PURPOSE, STACK, ARCHITECTURE, PATTERNS, TRADEOFFS, PHILOSOPHY.

## Architecture

- **Command registry (`cmd/bbs/main.go`):**
  - Each command file (`core.go`, `login.go`, `version.go`, `pr.go`, `code.go`, `commit.go`, `file.go`, `attachment.go`, `search.go`, `api.go`, `log.go`) calls `register(cmd{name, order, usage, run})` from `init()`.
  - `main.go` builds the top-level and per-group help from that registry, so adding a command never touches `main.go`. `usage` is the help text, so keep it accurate.
  - Group commands route subcommands through `dispatch(name, subs{...}, args)` in `util.go`; `dispatchOr` adds a default handler for a command that is also a group (`pr comment` runs `prComment` unless the first word is `view`/`edit`/`delete`). Nested groups (`pr thread`, `pr task`, `pr reviewer`) pass a two-word name, and their `-h` prints the matching lines of the parent's usage; `flagUsage` matches usage lines word by word, so `pr comment view -h` finds its own line.
- **Per-command plumbing (`cmd/bbs/util.go`):**
  - `newFlags` gives every command `--json`, `--raw`, `--insecure` and `--ca-file`.
  - `parse` accepts flags and positionals in any order, stops at `--`, and returns every flag error except `-h` as a usage error. A value flag followed by a word that looks like a flag (`-x`, `--x`; not `- item`, `-1` or `-`) is a usage error (write `--flag=-x`), and an unknown `--repo`/`-R` gets a hint to pass PROJ/repo as the first positional.
  - `pageFlags` adds `--limit` (default 25, 0 = all) and `--start`. `allFlags` (`pr.go`) is the same with default 0, for lists that show everything by default.
  - `common.client()` loads config and builds the HTTP client.
  - `applyFlag(fs, c)` (`apply.go`) adds `--apply` to every `(write)` command: without it the command does its reads, sends no POST, PUT or DELETE and prints one `would ... (add --apply)` line via `c.would`. No-ops go through `prNoop` (`nothing to do: ...` on stderr) and skips through `warn`. Every `(write)` usage line shows `[--apply]`.
  - Output goes through `emitList`/`printTSV`/`kv`, and `prune` builds the `--json` output.
- **Repo argument:**
  - `repoArg` and `repoArgN(pos, n)` treat a positional as `PROJ/repo` only when there are n+1 positionals. Otherwise the repo comes from `git remote get-url origin` (`inferRepo`/`parseRemote`).
  - Because of this, branch-like values go in flags (`--at`, `--branch`, `--from`, `--to`), never positionals.
  - Exception: `pr approve|unapprove|needs-work|merge|decline` take `ID...`, so there a first positional containing `/` is `PROJ/repo` and every other positional must be a PR id (`prBatch`; anything else is a usage error before any request).
- **`internal/client`:**
  - `Get`, `GetPaged` (follows `nextPageStart`, 100 per page, up to `--limit`), `GetText` (`/raw/`), `GetPlain`, `GetBytes` (the body untouched plus the response headers, `Accept: */*`; `attachment get`), `Post`, `Put` and `Delete`, plus `Raw` (`api get|post|put|delete`) and `ReadPost` (a POST that only reads, used by `search`).
  - `GetPlain` fetches text diffs and must send exactly `Accept: text/plain`, or the server returns JSON or 406.
  - Errors decode to `error: bitbucket: HTTP <code>: msg`, HTML 404s get friendlier messages (including `comment #C not found in PR N`), a 401 without a JSON message reads as a rejected token naming its source, any 3xx is an error naming the redirect target (no request follows redirects), and `NNN Unknown Reason` HTML pages read as the status text. `Error.Exceptions` holds the `exceptionName`s, and `Client.TokenFrom` (from `Config.TokenFrom`) names the token source for `Username()`.
  - `detect.go` finds the `/git` context path and caches it in `cache.json`, next to the config file.
- **`internal/config`:** reads `BITBUCKET_URL`, `BITBUCKET_TOKEN`, `BITBUCKET_INSECURE`, `BITBUCKET_CA_FILE` and `BITBUCKET_CONFIG` (a file path) from the environment, or from `~/.config/bitbucket-cli/config.json`. It deliberately never loads `.env`. `LogPath()` gives the usage log: `BBS_LOG_FILE` when non-empty, else `bbs.log` next to the config file (`""` = logging off). `BBS_LOG=off|all` switches logging off or to log successes too.
  - **Token precedence:** `BITBUCKET_TOKEN` > a token in `config.json` > the macOS keychain (`keychain.go`: service `bitbucket-cli`, account = `Origin(URL)`, written through `security -i` on stdin; the package var `config.Keychain` is nil off darwin and tests replace it). The keychain is read only when `config.json` has `"token_in_keychain": true` and no env/file token exists. A `BITBUCKET_URL` (or `check --url`) naming another origin than the saved URL never gets the saved token, file or keychain. `Config.TokenFrom` is `BITBUCKET_TOKEN`, `stdin`, `keychain (bitbucket-cli)` or the config path. Tests stay off the real keychain: `login_test.go` has an `init` that sets `config.Keychain = nil` (not a `TestMain`: the live suite has its own), and keychain tests install a fake.
  - `login --token-stdin`, `check [--token-stdin]` and `logout` (`cmd/bbs/login.go`) manage that state. They write local files and the keychain, not the server, so they are not `(write)` and have no `--apply`; `login` and `logout` are in `liveDenied`. The token is read from stdin only: bbs logs argv, so there is no `--token VALUE`.

### Server quirks that shape the code

Details are in the ADR PATTERNS section.

- **Commit diffs:** commit changes and diffs need `since=<first parent>`, or a merge commit comes back empty (a single-parent commit does not need it as of 10.2.9, but the code always sends it).
- **Compare:** the compare API's `from`/`to` are inverted; `compare` swaps them so the CLI keeps git's meaning. The API returns JSON only, so `compare --diff` is rendered client-side in `commit.go`.
- **Attachments:** downloads work with a token (`GET .../attachments/{id}` returns the file with its own Content-Type; `.../metadata` gave 404 on 10.2.9). Uploads are not possible with a token: the 10.2 spec has no upload endpoint, and the web UI's `POST /projects/KEY/repos/slug/attachments` (personal repos: `/users/SLUG/repos/slug/attachments`) accepts only a browser session, because the server ignores the token outside `/rest/`. So bbs has no upload, and the skill sends the user to the browser. Don't add a session-cookie workaround.
- **PR comments:** inline anchors come from each activity's `commentAnchor` (as of 10.2.9 the comment object also carries an equal `anchor`, which the code does not read). All activity pages are fetched, because threads span pages.

## Output contract

The skill documents this contract to agents, so any change to it is user-facing.

- **Default output:** lean TSV with one header line, or `key: value` lines.
  - Dates are `YYYY-MM-DD` and hashes are 11 characters.
  - **Status lines go to stderr, in every mode:** stdout carries records only, so `| grep` or `| cut` never drops or mangles a status line. That covers the more-hint, `no results`, `nothing to do` and `warning`.
  - A truncated list prints `(more: --start N)` on stderr, where N is the server's `nextPageStart` unchanged. Never truncate silently. Two variants: `compare`'s two-list default names the mode (`(more: --commits --start N)`), and `pr comments`, which always fetches every activity so threads stay whole, caps root threads on the client (`(more: N threads, --limit 0)`).
- **Empty results:** in text mode stdout is empty (no header line), stderr is exactly `no results` and the exit code is 0 (when stdout still has data and only one part is empty, stderr says `no results: PART`: `commit view` with no files gives `no results: files`, the default `compare` gives `no results: commits` or `no results: files`; both empty is a bare `no results`), through the one helper `noResults()` (`util.go`). `--json` and `--raw` print `[]` with a silent stderr. `(file has N lines)` and `(binary, N bytes)` are not empty results. A `--path` with no diff keeps its hint line.
- **`--json` and `--raw`:** `--json` is pruned and `--raw` is the server's data, not a rebuilt shape (except `file cat`, `pr diff --stat` and `compare --stat`, which have no server JSON form and give the same as `--json`). An empty list is `[]`, never `{}`.
- **Exit codes:** 1 for API errors, 2 for usage errors. Usage errors print a single line, not the full help.

## Tests

- **Fake servers:** unit tests run `run([]string{...})` in-process via `capture`/`runOut` (`captureBoth`/`runBoth` in `util_test.go` also return stderr) against one of three httptest servers.
  - `newFake` in `code_test.go` is keyed by path. A `text:` body is served only to `Accept: text/plain`; `text:\x00` does the reverse.
  - `prServer` in `pr_test.go` is keyed by `"METHOD path"` and records request bodies, which is how the write commands are checked.
  - `prSeqServer` in `pr_test.go`, for multi-step writes (GET → PUT → GET …): a FIFO of responses per `"METHOD path"` (the last one repeats) and an ordered log of method, path, query and body.
  - All three set `BITBUCKET_URL`, `BITBUCKET_TOKEN` and a temporary `BITBUCKET_CONFIG`, which also keeps the context-path cache out of `~`.
  - Tests that run the real `main()` (`runMainHelper` in `usage_test.go`) also set `HOME`, `BITBUCKET_CONFIG`, `BBS_LOG_FILE=` and `BBS_LOG=`, so the usage log never reaches the real `~`. Log tests set `BBS_LOG_FILE` to a temp file and `logInTests = true` (`logFile` helper): `logRun` is a no-op under `go test` otherwise, and `TestHelperMain` sets it for the child.
- **Write tests:** a test that checks what a write sends must pass `--apply`. `TestContractWriteDryRun` (`contract_test.go`) derives the write leaves from the `(write)` usage lines and needs a valid invocation for each in `dryArgs`, so a new write command needs an entry there.
- **Drift tests:** `cmd/bbs/drift_test.go` reads the dispatch code with `go/ast` and fails when the top-level help, every level's `-h`, each leaf's flags, `SKILL.md` and the `Environment:` line disagree with it or with each other (offline; `-h` runs with no credentials and no config, so it must not load config or call the server). A new command or flag therefore needs its usage line and a `SKILL.md` mention, and a new env var needs both the `Environment:` line and the skill.
- **Live suite:** `cmd/bbs/live_test.go` (build tag `live`) builds the binary once and runs it with a temporary config from a neutral working directory. A guard refuses write subcommands: `liveDenied` and `liveRefused` (which allows exactly `pr comment view`) live in the untagged `liveguard_test.go`, so `TestLiveRefused` runs in the normal suite. Mark a new write subcommand's usage line `(write)` and add it to `liveDenied`; `TestLiveGuardDeniesWrites` fails if a `(write)` subcommand is missing.

## Keep in sync when behaviour changes

- `skill/bitbucket-cli/` (`SKILL.md` plus `references/*.md`): the skill reaches sessions through the bitbucket-cli Claude Code plugin, built from this directory by `scripts/package-macos.sh` and installed by Bitbucket Setup.app, so a skill change needs a `VERSION` bump and a rebuilt package or plugin update to take effect. `SKILL.md` stays small (its byte budget is pinned in `skill_structure_test.go`); long rows and edge cases go in `references/`, each linked from `SKILL.md`. It records measured output, not assumptions; check claims against the live server.
- Before editing the skill, check `bbs log --group --kind unknown` and `--kind usage` for wording that agents get wrong.
- `README.md` (the cn-cli-dev `cli-new` README template): a new command or flag goes in the same commit; `TestDriftDocFlagsAreRegistered` scans it, so another program's flag needs an allowlist entry; "For colleagues" must match Bitbucket Setup and the `.dmg` README.txt in `scripts/package-macos.sh`.
- `docs/ADR.md` and the index ADR copy (it is at its 8000-character limit, so condense when adding).
- `CHANGELOG.md` and `VERSION` (the `## X.Y.Z (unreleased)` section until the release PR dates it).
- Try the change with `go run ./cmd/bbs`; the installed `bbs` comes from the `.pkg`.
