# bbs

`bbs` is a small program you run in the Terminal to work with a self-hosted Bitbucket Data Center server: pull requests (PRs), code review, files, commits, branches and build status. A program like this is called a command-line tool, or CLI: you type a command, press Enter, and it prints the answer as text.

People can use it directly. Claude Code can use it too, through a skill called `bitbucket-cli` that comes with the installer. A skill is a short set of instructions that tells the agent when and how to use a tool. The default output is kept short (plain tab-separated tables and `key: value` lines, with Bitbucket's extra fields left out) so it is quick to read and cheap for the agent to process. Add `--json` to any command when a program needs exact values instead of a table.

Exit codes: 0 means it worked, 1 means the work failed (for example the server said no), and 2 means the command line was wrong.

It talks to Bitbucket Data Center 10.2.9 (its REST API, the web interface programs use). Bitbucket Cloud (bitbucket.org) is not supported, and other server versions are not tested.

## What you can do with it

Most commands take the repository as `PROJ/repo` (project key, then repository name) as the first argument. Leave it out inside a git clone and `bbs` reads it from the `origin` remote.

Check who you are logged in as, and list what you can see:

```
bbs me
bbs project list
bbs repo list --project PROJ
```

List pull requests, then look at one (its details, comments and diff):

```
bbs pr list PROJ/repo --state OPEN
bbs pr view PROJ/repo 42
bbs pr comments PROJ/repo 42
bbs pr diff PROJ/repo 42 --stat
```

See your own review queue across all repositories:

```
bbs pr list --role reviewer
```

Read a file someone attached to a PR comment. In the comment text an attachment is a link such as `attachment:2037/5`; pass that link, or the whole markdown link, or just the number after the slash. `--output` saves it to a file instead:

```
bbs attachment get PROJ/repo attachment:2037/5
bbs attachment get PROJ/repo 5 --output report.html
```

`bbs` can't upload an attachment. Bitbucket accepts uploads only from a logged-in browser, not with an access token, so drag the file into the comment box in Bitbucket instead.

Read a file or a folder of a remote repository without cloning it, and search the code:

```
bbs file ls PROJ/repo src --at main
bbs file cat PROJ/repo README.md --lines 1:40
bbs search "TODO" --project PROJ
```

Look at branches, commits and the difference between two branches:

```
bbs branch list PROJ/repo --filter release
bbs commit list PROJ/repo --branch main --limit 10
bbs compare PROJ/repo --from main --to feature/login --stat
```

Check the build status of a commit:

```
bbs build status PROJ/repo main
```

Reply to a comment on a PR, or approve it (both are writes, see Safety below):

```
bbs pr comment PROJ/repo 42 --body "Looks good." --reply 1001 --apply
bbs pr approve PROJ/repo 42 --apply
```

The program works in two layers. The commands above are hand-written and print short output; use them when one exists. For anything else there is a generic layer: `bbs api get` reads any REST path of the server, and `bbs api post`, `bbs api put` and `bbs api delete` change data. There is no built-in index of endpoints, so you need to know the path (it can be written as `/rest/...` or relative to `/rest/api/1.0`):

```
bbs api get /projects/PROJ/repos
bbs api get "/projects/PROJ/repos/repo/pull-requests?state=OPEN" --max-bytes 0
```

`bbs api get` prints the body as the server sent it and stops after 64 KB with a note on stderr; `--max-bytes 0` prints everything. `bbs api post PATH`, `bbs api put PATH` and `bbs api delete PATH` are dry runs until you add `--apply` (see Safety); the JSON body comes from `--body` or `--body-file`. To let Claude Code read freely but ask before any write, allow only the read command in `.claude/settings.json` and never `Bash(bbs api:*)`:

```
{ "permissions": { "allow": ["Bash(bbs api get:*)"] } }
```

`bbs help` lists every command, and `bbs help <command>` (or `bbs <command> -h`) lists the flags of one command. Lists show 25 rows by default; add `--limit 0` for all of them. If more exist, `(more: --start N)` is printed on stderr.

Every run that fails is also written to a small local log (arguments with `--body`, `--description`, `--title` and `--message` values hidden, plus the error). Read it, grouped by how often each error happened (`unknown` means a command or flag `bbs` did not recognise):

```
bbs log --group --kind unknown
```

## Safety

Reading is always safe. Commands that change something are `pr create`, `pr edit`, `pr comment`, `pr comment edit`, `pr comment delete`, `pr thread`, `pr task`, `pr reviewer add|remove`, `pr reaction add|remove`, `pr approve`, `pr unapprove`, `pr needs-work`, `pr merge`, `pr decline`, `repo default-tasks add|edit|delete` and `build required add|edit|delete`, all with `--apply`, plus `api post`, `api put`, `api delete`, and `login` and `logout` (which change only your own saved login, not the server). Run them only when you mean to. The skill follows the same rule: the agent asks before it writes.

The server write commands are dry runs (a rehearsal that sends nothing) until you add `--apply`. A dry run reads what it needs and shows what it would do. Nothing is written until you add `--apply`:

```
bbs pr merge PROJ/repo 42
bbs pr merge PROJ/repo 42 --apply
```

The first line prints `would merge ...` (add `--apply` to do it); the second does it. A write that would change nothing (the PR is already merged, the reviewer is already added) prints `nothing to do: ...` on stderr and exits 0.

Status lines such as `no results`, `warning:` and the `(more: ...)` hint are printed on stderr (a separate channel for notes, so `| grep` only sees the data). An empty list prints nothing on stdout and `no results` on stderr.

When you give several PR ids, a failure on one is reported and the rest still run (exit 1 at the end).

Some writes are refused even with `--apply`, for example approving your own PR. `pr merge --bypass-queue` needs repository admin rights.

`attachment get --output FILE` changes nothing on the server. It writes the file on your disk all at once (never half a file), readable only by you, and never over an existing file unless you add `--force`.

The write commands are tested with fake servers in the normal test suite. In addition, the maintainer has run these with `--apply` against a throwaway personal repository on a real server, using a local test suite that is not part of this repository and cleans up after itself: `pr create`, `pr comment` (replies, inline and multi-line comments), `pr comment edit` and `delete`, `pr reaction add|remove`, `pr task` and `pr thread` (resolve and reopen), `pr edit`, `pr merge`, `pr decline` and one `api post` (to create branches). With an admin token it also ran `build required add|edit|delete`, `repo default-tasks add|edit|delete` and `pr merge --bypass-queue`.

Never run against a real server: `pr reviewer add|remove`, a successful `pr approve`, `unapprove` or `needs-work` (the suite only checks that your own PR is refused), `api put` and `api delete`, and `api post` for anything but creating branches. The first real use of those may fail in ways the tests did not catch. Run the dry run first and tell the maintainer if something looks wrong.

## Getting started

### For colleagues (macOS)

Download the installer, `bbs-VERSION.dmg`, from the latest release on the [GitHub Releases page](https://github.com/paulochang/bitbucket-cli/releases/latest). Open it and run the `.pkg` inside. It installs three things: the `bbs` command (one program for Apple Silicon and Intel Macs), an app called Bitbucket Setup in Applications, and the Claude Code plugin files. Bitbucket Setup opens by itself when the installer finishes.

If macOS says the installer "can't be opened" or "Apple could not verify" it, click Done, then open System Settings > Privacy & Security, scroll down, click "Open Anyway" next to the installer's name, and open it again.

Bitbucket Setup needs macOS 15 or later; you can open it again from Applications at any time. It asks for two things.

- The URL of your Bitbucket server, starting with `https://` (for example `https://bitbucket.example.com/git`). It is filled in when a login is already saved or the installer came with a default server.
- An HTTP access token. An access token is a long password made for programs. You create it in Bitbucket: profile picture > Manage account > HTTP access tokens > Create token. Read permission is the minimum; add repository write to let `bbs` act on pull requests. The app shows these steps next to the field.

Click Check, then Save. Bitbucket Setup checks the token before it saves it, shows who you are, the server version and where the token came from, and keeps the token in your macOS keychain (macOS's built-in password store). It also has a Claude Code section where you can install or update the `bitbucket-cli` plugin. Start a new Claude Code session afterwards. Then open Terminal (Applications > Utilities > Terminal) and try `bbs me`, or `bbs check` to see which server and user your saved login uses (it only reads).

If your network checks traffic with its own certificate (a TLS proxy), the tool may fail with a certificate error. Point it at the proxy's certificate file with `--ca-file`, or, for a quick test only, skip the check with `--insecure`.

If `bbs` is not found, open a new Terminal window. If `bbs` runs a different program, another one comes first on your `PATH` (the list of folders the Terminal searches for programs); `which -a bbs` shows which.

Never paste a token into a chat. Bitbucket Setup is the place for it.

To uninstall, run these in Terminal (the `marketplace` is where Claude Code gets the plugin) (leave out the first two lines if you never installed the plugin):

```
claude plugin uninstall bitbucket-cli@bitbucket-cli-marketplace
claude plugin marketplace remove bitbucket-cli-marketplace
sudo rm /usr/local/bin/bbs
sudo rm -rf /usr/local/share/bitbucket-cli
sudo rm -rf "/Applications/Bitbucket Setup.app"
sudo pkgutil --forget io.github.paulochang.bitbucket-cli
security delete-generic-password -s bitbucket-cli
rm -rf ~/.config/bitbucket-cli
```

(The ids above are the defaults. An installer built with other `PKG_ID` or `PLUGIN_MARKETPLACE` settings prints its own in the `README.txt` inside the `.dmg`.)

### Logging in from the Terminal

If you prefer the Terminal, save the login with `bbs login --url https://bitbucket.example.com/git --token-stdin`. It reads the token from standard input (paste it, then press Ctrl-D), so the token never appears in your shell history. It checks the token first, then saves the URL in the config file and the token in the keychain (or, if that fails, the config file). `bbs check` shows the saved login, and `bbs logout` deletes the saved token (the URL stays).

The token is taken from the first of these that exists: the `BITBUCKET_TOKEN` environment variable, a token in the config file, the keychain. A `BITBUCKET_URL` that names another server than the saved one never gets the saved token.

### For developers

You need Go (the version in `go.mod`). The code uses only Go's standard library. From the repository root:

```
go build ./... && go vet ./... && go vet -tags live ./...   # compile and lint, including the opt-in live suite
gofmt -l .                                                 # gofmt should print nothing
go test ./...                                              # all tests, fully offline
go run ./cmd/bbs pr list PROJ/repo                         # try your change without installing it
```

Install `bbs` only from the `.pkg` (see above), not with `go install`: a copy in `~/go/bin` usually comes first on `PATH` and hides the installed one.

The normal tests never contact a real server. They use local fake servers, and any new test should do the same. A separate live suite only reads from a real server; it is off unless you ask for it, and it refuses every write command:

```
BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/
```

To run against a real server, set the environment variables `BITBUCKET_URL` and `BITBUCKET_TOKEN` (for example `export BITBUCKET_URL=https://bitbucket.example.com/git`), or run `bbs login` once; the live suite needs both in the environment. The tool never reads a `.env` file itself. The other settings are `BITBUCKET_INSECURE` and `BITBUCKET_CA_FILE` (the TLS exceptions above), `BITBUCKET_CONFIG` (a path to the config file instead of `~/.config/bitbucket-cli/config.json`), `BBS_LOG_FILE` (where the usage log goes; empty turns it off) and `BBS_LOG` (`off` disables the usage log, `all` also logs successful runs).

Building the installer needs Xcode's `swiftc`. Running `scripts/package-macos.sh` (it reads the version from the `VERSION` file) produces the `.pkg` and `.dmg` in `dist/`, plus `bitbucket-cli-VERSION.plugin` and `bitbucket-cli-skill-VERSION.zip` for a manual upload to the Claude app. Without the signing settings the script still builds, unsigned. All settings are environment variables, and all are optional:

- `TEAM_ID`: use only that team's signing identities.
- `NOTARY_PROFILE`: a profile saved with `xcrun notarytool store-credentials`; with it the `.pkg` and `.dmg` are notarized (checked by Apple).
- `APP_IDENTITY` and `INSTALLER_IDENTITY`: override the signing identities the script finds in the keychain.
- `BITBUCKET_SERVER_URL`: an https server (default empty); Bitbucket Setup's prefilled URL and the installer text.
- `PKG_ID`: default `io.github.paulochang.bitbucket-cli`.
- `PLUGIN_MARKETPLACE`: default `bitbucket-cli-marketplace`; the plugin id is `bitbucket-cli@` plus it.
- `PLUGIN_OWNER`: default `bitbucket-cli`; owner and author in the plugin manifests.

The script stamps the server and plugin id into the app's Info.plist (`BitbucketDefaultServerURL`, `BitbucketPluginID`). After you edit `macos/AppIcon.svg`, run `scripts/make-icon.sh` to rebuild `AppIcon.icns` (it needs `rsvg-convert`, from Homebrew's `librsvg`).

Claude Code picks up a changed skill only when the version number is higher, so raise `VERSION` (and add an entry to `CHANGELOG.md`) whenever a file under `skill/bitbucket-cli/` (`SKILL.md` or `references/`) changes. The release PR sets the date in the `CHANGELOG.md` heading (`## X.Y.Z (YYYY-MM-DD)`).

After it is merged, run `scripts/release.sh --dry-run` and then `scripts/release.sh` on a clean `main` that equals `origin/main` (with `TEAM_ID` and `NOTARY_PROFILE` to sign and notarize). It checks `VERSION`, `CHANGELOG.md` and the tags, tags `vX.Y.Z` and builds the installer, but never pushes or publishes. Push the tag (`git push origin vX.Y.Z`) and publish a GitHub release with only the new `dist/bbs-X.Y.Z.dmg`, with the `CHANGELOG.md` section as its notes; the script prints the `gh release create` command for that.

## How the code is laid out

- `cmd/bbs` has the commands and everything printed to the screen, one file per command group, and the tests, including the checks that keep the code, the help and the skill in agreement.
- `internal/client` is the only code that makes HTTP requests. It turns server errors into short messages and finds the server's context path (such as `/git`).
- `internal/config` loads settings from the config file and environment variables, and stores the token in the macOS keychain.
- `macos` has the Bitbucket Setup app (a single SwiftUI file), its icon (`AppIcon.svg`, built into `AppIcon.icns`) and the installer's `postinstall` script.
- `skill/bitbucket-cli` is the source of the Claude Code skill: `SKILL.md` plus `references/` with the detail it loads on demand.
- `scripts` has the packaging script (`package-macos.sh`), the release script (`release.sh`), the icon build (`make-icon.sh`) and the tests of the release and postinstall scripts.
- `cmd/bbs/testdata` holds sample output used by the tests.
- `docs` has `ADR.md` (the design decisions and what the server was observed to do) and older plans and audit notes.

`CLAUDE.md` describes the conventions in detail, and `docs/ADR.md` explains why the commands behave the way they do.

## Why a CLI

Agents and people work with Bitbucket all day, and a web page is slow to read and impossible to script. An MCP server is the other common way to give an agent a tool, but it runs as a separate process and loads many tool descriptions up front. With a CLI the agent runs `bbs` like any shell command and loads only the skill. A small command that prints short, predictable text lets an agent review a PR or find a file in one cheap call, and lets a person do the same from the Terminal.
