# Bitbucket Server specifics and known gaps

Purpose: server behaviour that explains odd results, and what is untested or unsupported. Assumes the rules in SKILL.md.

## Bitbucket Server specifics

- Users are usernames/slugs (`alice.example`); `me` and the review commands look up your slug with `/users?filter=<username>`, so they also work when the slug differs from the username; `bitbucket.system-user` posts automatic comments (e.g. stale-PR notices), which can look contradictory on an open PR.
- Error wording beyond SKILL.md: `bbs pr` without a subcommand lists the subcommands in its one-line usage error. A token's expiry is fixed at creation and can't be checked ahead; a 401 with a server message is a permission error and keeps its text. Bitbucket's `400 Unknown Reason` HTML pages read `HTTP 400: Bad Request` (any detail after the status line is kept). Missing objects read `comment #9 not found in PR N`, `PR 99999 not found in PROJ/repo` or `not found: PROJ/repo`.
- A subcommand's `-h` lists its flags, single-letter ones with one dash (`-n`, `-r`, `-l`); `bbs pr comment help` prints the plain, `view`, `edit` and `delete` lines.
- A removed reviewer stays a participant (`participants[]`, role `PARTICIPANT`), so `pr view` no longer lists them as a reviewer but the server remembers them. The PR's author can't be a reviewer.
- `bbs pr` has no `activities` or `update`: use `pr comments --all`, `pr edit`, and `pr view --raw` for the raw PR JSON.
- A ```suggestion fence in `--body-file` works as plain markdown; check it with `pr comment view`. There is no `--suggest` flag.
- `pr view` shows comment and task counts, read with `withProperties=true` (the plain single-PR GET has no `properties`); `pr comments` lists the comments and tasks themselves.

## Known gaps

- Write commands (and `api post|put|delete`) are covered by `httptest` tests and, since 0.2.0, verified against a live server in a personal repo only; the live suite refuses them. What needs another user (approvals after `pr edit`, a real reviewer DELETE, an inactive reviewer) or a shared project (project-level default-task writes) is untested.
- Untested live because the fixture repo lacks the data: `build status` and `tag list` with results (only an empty result was seen), and a user whose slug differs from the username (only `httptest`).
- No `branch list --details`.
- No attachment upload: a 10.2.9 server has no REST endpoint for it and ignores an HTTP access token outside `/rest/` (the browser upload is session-cookie only), so `bbs` can only read attachments (`attachment get`). The user attaches files in the browser.
- `compare --diff` is rendered client-side from JSON (the server returns 406 for text there) and omits "No newline at end of file"; `pr diff` and `commit diff` are the server's own text diff.
- `compare --stat` shows counts but not ADD/MODIFY types; plain `compare` shows types. When the server truncates the diff, the per-file lines are incomplete but the totals line comes from the server's `diff-stats-summary` (the note says so).
- A branch or tag whose name looks like a hex hash is treated as a commit hash.
