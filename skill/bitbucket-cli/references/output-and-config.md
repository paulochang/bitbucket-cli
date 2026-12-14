# Output conventions, configuration and usage log, full detail

Purpose: the detailed output rules, measured sizes, connection and error behaviour, and the usage log. Assumes the rules in SKILL.md.

## Output conventions

The PR REVIEW column reads `1/3ok,1nw` = approved/total reviewers plus needs-work count. Per-command default limits (the general default is 25, `0` = all): `pr changes`/`pr commits` and a plain `file ls` default to all, `file find` to 200, `file ls -r` to 1000; `search --limit` counts files, and `0` there means the server's default, not all. The server's `nextPageStart` can skip numbers, so pass it through as-is. The more-hint is on stderr for every list, in text and `--json`/`--raw` alike, including `file find`, `file ls`, `commit view`, `compare` and `search`. Partial empties: a commit with no files or one list of the default `compare` say `no results: files` / `no results: commits`. A `--path` with no diff keeps its hint line. `--title --draft` fails instead of setting the title to `--draft`; `--body "- item"` (a bullet) is fine.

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

## Connection and errors

The context path `/git` is auto-detected (root 302s to `/git/`) and cached in `~/.config/bitbucket-cli/cache.json` only after a probe succeeds, so a run with the VPN down caches nothing. No request follows a redirect: any 3xx is an error naming the target without its query (`error: bitbucket: HTTP 302: redirected to https://host/path`, exit 1), so a write is never replayed and the token never leaves the configured host. A 401 names where the token came from (`token from BITBUCKET_TOKEN` or `token from config file PATH`), never its value.

## Usage log

The log is `~/.config/bitbucket-cli/bbs.log` (override with `BBS_LOG_FILE`). Its `kind` is `unknown` (unknown command or subcommand), `usage` (bad flags or positionals), `api` (an HTTP error, with its status) or `error`. Redaction also replaces every word following a redacted value up to the next flag (unquoted text spills into positionals); the token is never in argv. `BBS_LOG=all` also logs successful runs (kind `ok`) and `-h` (kind `help`). Logging never changes output or exit code, and the file rotates to `bbs.log.1` above 1 MiB (under a lock on `bbs.log.lock`, so parallel runs are safe). Records are capped at 4000 bytes. Nothing is sent anywhere. Check `bbs log --group --kind unknown` and `--kind usage` before editing this skill.

## Saved login: `login`, `check`, `logout`

These write local state only (config file, macOS keychain), never the server, so they have no `--apply`. The token is read from stdin and never from argv (bbs logs argv).

- `printf %s "$TOKEN" | bbs login [--url URL] --token-stdin`: verifies the token first (the call `bbs me` makes; nothing is saved when it fails, exit 1), then saves the URL in `~/.config/bitbucket-cli/config.json` (0600) and the token in the keychain (service `bitbucket-cli`, account = the URL's scheme://host[:port]), marking `"token_in_keychain": true` and removing any token from the file. If the keychain fails, the token stays in the file and stderr says `warning: ...`. Stdout: `logged in as USER at URL (token in keychain)` or `(token in PATH)`. `--url` defaults to `BITBUCKET_URL`, else the saved URL; none is a usage error (exit 2), as is an empty stdin.
- `bbs check [--url URL] [--token-stdin] [--json]`: verifies without saving. Text: `url`, `user`, `name`, `version`, `token` (its source: `stdin`, `BITBUCKET_TOKEN`, `keychain (bitbucket-cli)` or the config file path). `--json` is one object `{"url","user","name","version","tokenSource"}`. A failure is `error: ...` on stderr, exit 1, nothing on stdout.
- `bbs logout`: deletes the keychain item and the token and marker of the config file (the URL stays); `nothing to do: no saved login` on stderr when nothing is saved.
- Token precedence: `BITBUCKET_TOKEN`, then a token in the config file, then the keychain (read only when the file has the marker). A `BITBUCKET_URL` (or `--url`) for another server than the saved one never gets the saved token, from file or keychain. A 401 names the source: `(token from keychain (bitbucket-cli))`.
