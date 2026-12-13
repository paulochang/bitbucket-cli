package main

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Write subcommands that must never be invoked by the live suite. This file has
// no build tag so TestLiveRefused runs in the normal suite.
var liveDenied = map[string]bool{
	"create": true, "comment": true, "approve": true, "unapprove": true,
	"needs-work": true, "merge": true, "decline": true,
	"thread": true, // pr thread reopen|resolve
	// pr task reopen|resolve. The guard matches any argv token, so a live search
	// for the bare word "task" would be refused (the default BBS_LIVE_SEARCH,
	// PimRestApiImpl, is unaffected).
	"task": true,
	// pr reviewer add|remove. The value of --role is skipped by liveRefused, so
	// the read-only `pr list --role reviewer` stays allowed.
	"reviewer": true,
	// pr reaction add|remove. As with "task", a bare argv token "reaction" is refused too.
	"reaction": true,
	// pr edit. Like "task", a bare argv token "edit" is refused too (a live
	// search for the word "edit" would be; the default BBS_LIVE_SEARCH is unaffected).
	"edit": true,
	// api post|put|delete. `api get` stays allowed. As with "task", a bare argv
	// token "post", "put" or "delete" is refused too.
	"post": true, "put": true, "delete": true,
	// build required add|edit|delete and repo default-tasks add|edit|delete (see liveReadGroups).
	// As with "task", a bare argv token "add" is refused too.
	"add": true,
}

// liveReadGroups are write groups whose bare form is a read: `build required` and
// `repo default-tasks` list, so the group word must stay allowed and only the leaf
// words (add, edit, delete) are denied. TestLiveGuardDeniesWrites checks the leaves
// of these groups instead of the group word.
var liveReadGroups = map[string]bool{"required": true, "default-tasks": true}

// liveRefused reports whether the live suite must refuse to run args: any token
// that is a denied write subcommand, except the read-only `pr comment view`.
func liveRefused(args []string) bool {
	if len(args) >= 3 && args[0] == "pr" && args[1] == "comment" && args[2] == "view" {
		args = args[3:]
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--role" || a == "-role" { // its value (author|reviewer|participant) is not a subcommand
			i++
			continue
		}
		if liveDenied[a] {
			return true
		}
	}
	return false
}

func TestLiveRefused(t *testing.T) {
	for _, c := range []struct {
		args    []string
		refused bool
	}{
		{[]string{"pr", "comment", "view", "P/r", "9", "5"}, false},
		{[]string{"pr", "comment", "view", "P/r", "9", "5", "--json"}, false},
		{[]string{"pr", "comments", "P/r", "9"}, false},
		{[]string{"pr", "comment", "P/r", "9", "--body", "x"}, true},
		{[]string{"pr", "comment"}, true},
		{[]string{"pr", "comment", "edit", "P/r", "9", "5"}, true},
		{[]string{"pr", "comment", "delete", "P/r", "9", "5"}, true},
		{[]string{"pr", "edit", "P/r", "9", "--title", "x"}, true},
		{[]string{"pr", "thread", "resolve", "P/r", "9", "5"}, true},
		{[]string{"pr", "task", "resolve", "P/r", "9", "5"}, true},
		{[]string{"pr", "reviewer", "add", "P/r", "9", "u"}, true},
		{[]string{"pr", "reviewer", "remove", "P/r", "9", "u"}, true},
		{[]string{"pr", "reaction", "add", "P/r", "9", "5", "heart"}, true},
		{[]string{"pr", "reaction", "remove", "P/r", "9", "5", "heart"}, true},
		{[]string{"build", "required", "P/r"}, false},
		{[]string{"build", "required", "P/r", "--json"}, false},
		{[]string{"build", "required", "add", "P/r", "--key", "k", "--ref", "any"}, true},
		{[]string{"build", "required", "edit", "P/r", "7", "--ref", "any"}, true},
		{[]string{"build", "required", "delete", "P/r", "7"}, true},
		{[]string{"repo", "merge-queue", "P/r"}, false},
		{[]string{"repo", "default-tasks", "P/r"}, false},
		{[]string{"repo", "default-tasks", "--project", "P"}, false},
		{[]string{"repo", "default-tasks", "add", "P/r", "--description", "d"}, true},
		{[]string{"repo", "default-tasks", "edit", "P/r", "3", "--description", "d"}, true},
		{[]string{"repo", "default-tasks", "delete", "P/r", "3"}, true},
		{[]string{"pr", "list", "--role", "reviewer"}, false},
		{[]string{"pr", "list", "--role=reviewer"}, false},
		{[]string{"pr", "list", "-role", "reviewer", "--state", "ALL"}, false},
		{[]string{"pr", "merge", "P/r", "9"}, true},
		{[]string{"pr", "comment", "view", "comment"}, true},
		{[]string{"api", "get", "/projects"}, false},
		{[]string{"api", "get", "/projects?limit=2", "--max-bytes", "100"}, false},
		{[]string{"api", "post", "/projects/P/repos/r/x", "--body", "{}"}, true},
		{[]string{"api", "put", "/projects/P/repos/r/x"}, true},
		{[]string{"api", "delete", "/projects/P/repos/r/x"}, true},
	} {
		if got := liveRefused(c.args); got != c.refused {
			t.Errorf("%v: refused=%v, want %v", c.args, got, c.refused)
		}
	}
}

// ---- playground guard ----
//
// The playground suite (playground_test.go, build tag playground) is the only code that writes to the
// server, and only to one personal repo. This guard has no build tag so TestPlaygroundGuardRefusesOtherRepos
// runs in the normal suite, and it is written to refuse before any request: every bbs and git call of
// the suite passes through it first.

const defaultPlaygroundRepo = "~alice.example/bbs-playground"

// playgroundBranchPrefix starts every branch the suite pushes or deletes.
const playgroundBranchPrefix = "bbs-pg-"

// playgroundRepo is the one repo the playground suite may touch: BBS_PLAYGROUND_REPO, else the default.
func playgroundRepo() string {
	if r := os.Getenv("BBS_PLAYGROUND_REPO"); r != "" {
		return r
	}
	return defaultPlaygroundRepo
}

var (
	playgroundRepoRe = regexp.MustCompile(`^~[\w.-]+/[\w.-]+$`)
	// repoLike is how a PROJ/repo positional looks. A value with a slash (a branch like feat/x, a file in a
	// directory) looks the same, so the suite passes only slash-free branches, files and texts: the guard
	// cannot tell them apart and refuses them.
	repoLike = regexp.MustCompile(`^~?[\w.-]+/[\w.-]+$`)
	// playgroundAPIRe is anchored: an optional /rest/NAME/VERSION prefix, then the repo.
	playgroundAPIRe = regexp.MustCompile(`^(/rest/[^/]+/[^/]+)?/projects/(~?[\w.-]+)/repos/([\w.-]+)(/|$)`)
	digitsRe        = regexp.MustCompile(`^\d+$`)
)

// playgroundRepoOK reports whether repo may be the playground: a repo of a personal project (~USER/slug),
// so a typo or a stray BBS_PLAYGROUND_REPO can never point the suite at a team repo.
func playgroundRepoOK(repo string) bool { return playgroundRepoRe.MatchString(repo) }

// playgroundOwnerOK reports whether repo belongs to the user the token authenticates as (~USER/slug), so
// BBS_PLAYGROUND_REPO cannot name somebody else's personal repo.
func playgroundOwnerOK(repo, username string) bool {
	owner, _, _ := strings.Cut(repo, "/")
	return username != "" && strings.EqualFold(owner, "~"+username)
}

func playgroundUnescape(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// playgroundAPIRefused checks `api METHOD PATH` (args after "api"): PATH is the only positional (plus
// --max-bytes N on get), and it is the playground's repo path or exactly the emoticon search.
func playgroundAPIRefused(args []string, repo string) string {
	if len(args) < 2 {
		return "api needs a method and a path"
	}
	switch args[0] {
	case "get":
		if len(args) != 2 && !(len(args) == 4 && args[2] == "--max-bytes" && digitsRe.MatchString(args[3])) {
			return "api get takes only a path and --max-bytes N"
		}
	case "post", "put", "delete":
		if len(args) != 2 {
			return "api " + args[0] + " takes only a path"
		}
	default:
		return "unknown api method " + args[0]
	}
	raw := args[1]
	if strings.HasPrefix(raw, "-") || strings.ContainsAny(raw, "\\#") || strings.Contains(raw, "://") || strings.HasPrefix(raw, "//") {
		return "unsafe api path " + raw
	}
	pathPart, _, _ := strings.Cut(raw, "?")
	path := playgroundUnescape(pathPart)
	if path != playgroundUnescape(path) { // double-encoded
		return "unsafe api path " + raw
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return "unsafe api path " + raw
		}
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." || seg == "." {
			return "unsafe api path " + raw
		}
	}
	if path == "/rest/emoticons/latest/search" {
		return ""
	}
	m := playgroundAPIRe.FindStringSubmatch(path)
	if m == nil {
		return "api path names no repo: " + raw
	}
	if !strings.EqualFold(m[2]+"/"+m[3], repo) {
		return "api path is for another repo: " + raw
	}
	return ""
}

// playgroundRefused reports why the bbs call args must not run ("" = allowed): every call names the
// playground repo explicitly (a PROJ/repo token, or the repo of an `api` path), and no other
// repo-like token or value, --project, --repo or -R (in any spelling) appears. Only `me` and the
// emoticon search need no repo.
func playgroundRefused(args []string, repo string) string {
	if len(args) == 0 {
		return "no arguments"
	}
	if len(args) == 1 && args[0] == "me" {
		return ""
	}
	if args[0] == "api" {
		return playgroundAPIRefused(args[1:], repo)
	}
	found := false
	check := func(v string) string {
		if repoLike.MatchString(v) {
			if !strings.EqualFold(v, repo) {
				return "refusing " + v + ": not the playground " + repo
			}
			found = true
		}
		return ""
	}
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "-") && a != "-" {
			name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
			switch name {
			case "project", "repo", "R":
				return "refusing " + a + ": the repo is a positional and must be the playground"
			}
			if hasVal {
				if why := check(val); why != "" {
					return why
				}
			}
			continue
		}
		if why := check(a); why != "" {
			return why
		}
	}
	if !found {
		return "no explicit playground repo " + repo + " in the arguments"
	}
	return ""
}

// playgroundGitURL is the clone URL of the playground on the server at base (BITBUCKET_URL).
func playgroundGitURL(base, repo string) string {
	return strings.TrimRight(base, "/") + "/scm/" + repo + ".git"
}

// The argv of every git call of the playground suite, built here so the suite and the guard tests use
// the same lists (the guard accepts exactly these shapes).
func pgCloneArgs(base, repo, dir string) []string {
	return []string{"clone", "-q", "--depth", "1", playgroundGitURL(base, repo), dir}
}
func pgLsFilesArgs() []string { return []string{"ls-files"} }
func pgCheckoutArgs(branch, base string) []string {
	return []string{"checkout", "-q", "-b", branch, "origin/" + base}
}
func pgAddArgs() []string { return []string{"add", "-A"} }
func pgCommitArgs(branch string) []string {
	return []string{"commit", "-q", "-m", "bbs playground " + branch}
}
func pgPushArgs(branch string) []string       { return []string{"push", "-q", "origin", branch} }
func pgPushDeleteArgs(branch string) []string { return []string{"push", "origin", "--delete", branch} }

func playgroundBranchOK(b string) bool {
	return strings.HasPrefix(b, playgroundBranchPrefix) && !strings.ContainsAny(b, ":/ \t") && !strings.HasPrefix(b, "-")
}

// playgroundGitRefused reports why the git call args must not run ("" = allowed). It accepts only the
// exact shapes of the pg*Args builders: clone of the playground URL with -q --depth 1, push of a
// bbs-pg-* branch (or its deletion) to origin, and the local ls-files, checkout -b, add -A and commit.
func playgroundGitRefused(args []string, base, repo string) string {
	if len(args) == 0 {
		return "no arguments"
	}
	url := playgroundGitURL(base, repo)
	switch args[0] {
	case "clone":
		if len(args) == 6 && args[1] == "-q" && args[2] == "--depth" && args[3] == "1" && args[4] == url &&
			!strings.Contains(args[5], "://") && !strings.HasPrefix(args[5], "-") {
			return ""
		}
		return "clone only as: clone -q --depth 1 " + url + " DIR"
	case "push":
		switch {
		case len(args) == 4 && args[1] == "-q" && args[2] == "origin" && playgroundBranchOK(args[3]):
			return ""
		case len(args) == 4 && args[1] == "origin" && args[2] == "--delete" && playgroundBranchOK(args[3]):
			return ""
		}
		return "push only to origin, one " + playgroundBranchPrefix + "* branch"
	case "checkout":
		if len(args) == 5 && args[1] == "-q" && args[2] == "-b" && playgroundBranchOK(args[3]) &&
			strings.HasPrefix(args[4], "origin/") && !strings.HasPrefix(args[4], "origin/-") {
			return ""
		}
	case "add":
		if len(args) == 2 && args[1] == "-A" {
			return ""
		}
	case "commit":
		if len(args) == 4 && args[1] == "-q" && args[2] == "-m" && strings.HasPrefix(args[3], "bbs playground "+playgroundBranchPrefix) {
			return ""
		}
	case "ls-files":
		if len(args) == 1 {
			return ""
		}
	}
	return "git " + strings.Join(args, " ") + " is not an allowed call"
}

func TestPlaygroundGuardRefusesOtherRepos(t *testing.T) {
	const pg = defaultPlaygroundRepo
	api := "/rest/merge-queue/latest/projects/~alice.example/repos/bbs-playground/settings"
	for _, c := range []struct {
		args    []string
		refused bool
	}{
		{[]string{"me"}, false},
		{[]string{"pr", "view", pg, "1"}, false},
		{[]string{"pr", "view", "~ALICE.EXAMPLE/BBS-PLAYGROUND", "1"}, false},
		{[]string{"pr", "create", pg, "--from", "bbs-pg-x1", "--title", "a b/c d", "--apply"}, false},
		{[]string{"pr", "comment", pg, "1", "--body", "see a/b", "--file", "pg-x.txt", "--line", "3-6", "--apply"}, false},
		{[]string{"build", "required", "add", pg, "--key", "k", "--ref", "branch:main", "--apply"}, false},
		{[]string{"repo", "default-tasks", "add", pg, "--description", "d", "--apply"}, false},
		{[]string{"api", "get", api}, false},
		{[]string{"api", "get", "/rest/emoticons/latest/search?query=thumbs"}, false},
		{[]string{"api", "get", "/projects/%7Ealice.example/repos/bbs-playground/pull-requests/1"}, false},
		// another repo, or none
		{[]string{"pr", "view", "ACME/acme-site", "1"}, true},
		{[]string{"pr", "view", "~alice.example/other", "1"}, true},
		{[]string{"pr", "view", "~other/bbs-playground", "1"}, true},
		{[]string{"pr", "view", "1"}, true},
		{[]string{"pr", "merge", "1", "2", "--apply"}, true},
		{[]string{"repo", "list"}, true},
		{[]string{"repo", "list", "--project", "ACME"}, true},
		{[]string{"repo", "default-tasks", "--project", "ACME"}, true},
		{[]string{"repo", "default-tasks", pg, "--project", "ACME"}, true},
		{[]string{"repo", "default-tasks", "--project=ACME", pg}, true},
		{[]string{"pr", "list", pg, "-R", "ACME/acme-site"}, true},
		{[]string{"project", "list"}, true},
		{[]string{"serverinfo"}, true},
		{[]string{"me", "extra"}, true},
		{[]string{"build", "required", "add", "ACME/acme-site", "--key", "k", "--ref", "any", "--apply"}, true},
		{[]string{"compare", pg, "--from", "a", "--to", "ACME/acme-site"}, true},
		{[]string{"pr", "list", pg, "--from", "feat/x"}, true}, // a slash-value cannot be told from a repo
		{[]string{"pr", "comment", pg, "1", "--file", "dir/x.txt", "--line", "3"}, true},
		{[]string{"api", "get", "/rest/api/1.0/projects/ACME/repos/acme-site/pull-requests"}, true},
		{[]string{"api", "post", "/projects/ACME/repos/x/pull-requests/1/merge"}, true},
		{[]string{"api", "get", "/rest/emoticons/latest/search"}, false},
		{[]string{"api", "get", "/rest/other/latest/x"}, true},
		{[]string{"api", "get", "/application-properties"}, true},
		{[]string{"api", "get", "/projects/~alice.example/repos/bbs-playground/../../ACME/repos/x"}, true},
		{[]string{"api", "get", "/projects/~alice.example/repos/bbs-playground/%2e%2e/x"}, true},
		{[]string{"api", "get", "https://example.com/projects/~alice.example/repos/bbs-playground"}, true},
		{[]string{"api", "get"}, true},
		{nil, true},
	} {
		if got := playgroundRefused(c.args, pg) != ""; got != c.refused {
			t.Errorf("%v: refused=%v (%s), want %v", c.args, got, playgroundRefused(c.args, pg), c.refused)
		}
	}
	// the repo itself: only a personal repo can be the playground
	for repo, ok := range map[string]bool{pg: true, "~someone/else": true, "ACME/acme-site": false, "~x": false, "": false, "~a/b/c": false} {
		if playgroundRepoOK(repo) != ok {
			t.Errorf("playgroundRepoOK(%q) = %v, want %v", repo, !ok, ok)
		}
	}
	t.Setenv("BBS_PLAYGROUND_REPO", "")
	if playgroundRepo() != pg {
		t.Errorf("default repo = %q", playgroundRepo())
	}
	t.Setenv("BBS_PLAYGROUND_REPO", "~me/other")
	if playgroundRepo() != "~me/other" {
		t.Errorf("override = %q", playgroundRepo())
	}
	// a pinned repo other than the playground is refused too
	if playgroundRefused([]string{"pr", "view", pg, "1"}, "~me/other") == "" {
		t.Error("pg is not the pinned repo")
	}
}

func TestPlaygroundGitGuard(t *testing.T) {
	const base, pg = "https://host/git/", defaultPlaygroundRepo
	good := playgroundGitURL(base, pg)
	if good != "https://host/git/scm/~alice.example/bbs-playground.git" {
		t.Fatal(good)
	}
	// the exact argument lists the suite builds are allowed
	br := playgroundBranchPrefix + "x1-a"
	for _, args := range [][]string{
		pgCloneArgs(base, pg, "/tmp/d/clone"), pgLsFilesArgs(), pgCheckoutArgs(br, "main"), pgAddArgs(),
		pgCommitArgs(br), pgPushArgs(br), pgPushDeleteArgs(br),
	} {
		if why := playgroundGitRefused(args, base, pg); why != "" {
			t.Errorf("%v refused: %s", args, why)
		}
	}
	for _, args := range [][]string{
		{"clone", "https://host/git/scm/ACME/acme-site.git", "dir"},
		{"clone", "-q", "--depth", "1", "https://host/git/scm/ACME/acme-site.git", "dir"},
		{"clone", "-q", "--depth", "1", good, "https://evil/x.git"},
		{"clone", "-q", "--depth", "1", good, "-oProxyCommand=x"},
		{"clone", "-c", "core.sshCommand=x", "-q", "--depth", "1", good, "dir"},
		{"clone", "--config", "x=y", "-q", "--depth", "1", good, "dir"},
		{"clone", "--upload-pack=x", "-q", "--depth", "1", good, "dir"},
		{"clone", "--template=/x", "-q", "--depth", "1", good, "dir"},
		{"clone", "dir"},
		{"push", "origin", "main"},
		{"push", "-q", "origin", "main"},
		{"push", "origin", "--delete", "main"},
		{"push", "-q", "https://host/git/scm/ACME/x.git", br},
		{"push", "-q", "origin", br + ":main"},
		{"push", "-q", "origin", "bbs-pg-a/b"},
		{"push", "--force", "-q", "origin", br},
		{"push", "-q", "origin", "--delete", br},
		{"push"},
		{"checkout", "-q", "-b", br, "https://evil/x"},
		{"checkout", "main"},
		{"add", "f.txt"},
		{"commit", "-q", "-m", "x"},
		{"config", "core.hooksPath", "/x"},
		{"rev-parse", "HEAD"},
		{"fetch", "origin"},
		{"remote", "set-url", "origin", "x"},
		nil,
	} {
		if playgroundGitRefused(args, base, pg) == "" {
			t.Errorf("%v allowed", args)
		}
	}
}

func TestPlaygroundOwnerOK(t *testing.T) {
	for _, c := range []struct {
		repo, user string
		ok         bool
	}{
		{defaultPlaygroundRepo, "alice.example", true},
		{"~ALICE.example/x", "alice.EXAMPLE", true},
		{"~someone/else", "alice.example", false},
		{"~alice.example2/x", "alice.example", false},
		{"ACME/acme-site", "alice.example", false},
		{defaultPlaygroundRepo, "", false},
	} {
		if got := playgroundOwnerOK(c.repo, c.user); got != c.ok {
			t.Errorf("%q as %q: %v, want %v", c.repo, c.user, got, c.ok)
		}
	}
}

// the bbs argument lists the suite builds are allowed, and the odd spellings of the repo flags are not
func TestPlaygroundFlagSpellings(t *testing.T) {
	const pg = defaultPlaygroundRepo
	for _, args := range [][]string{
		{"api", "get", "/rest/merge-queue/latest/projects/~alice.example/repos/bbs-playground/settings", "--max-bytes", "100"},
		{"api", "get", "/rest/emoticons/latest/search?query=thumbs"},
		{"pr", "comment", pg, "1", "--body=see this", "--apply"},
	} {
		if why := playgroundRefused(args, pg); why != "" {
			t.Errorf("%v refused: %s", args, why)
		}
	}
	for _, args := range [][]string{
		{"repo", "default-tasks", pg, "-project", "ACME"},
		{"repo", "default-tasks", pg, "-project=ACME"},
		{"repo", "default-tasks", pg, "--project=ACME"},
		{"pr", "list", pg, "--repo=ACME/acme-site"},
		{"pr", "list", pg, "-R=ACME/acme-site"},
		{"pr", "list", pg, "--from=ACME/acme-site"},
		{"api", "get", "/rest/emoticons/latest/search/../../x"},
		{"api", "get", "/rest/emoticons/latest/searchx"},
		{"api", "get", "/x/rest/api/1.0/projects/~alice.example/repos/bbs-playground"},
		{"api", "get", "/projects/~alice.example/repos/bbs-playground2/x"},
		{"api", "get", "/projects/~alice.example/repos/bbs-playground/x", "--body", "{}"},
		{"api", "get", "/projects/~alice.example/repos/bbs-playground/x", "--max-bytes"},
		{"api", "post", "/projects/~alice.example/repos/bbs-playground/x", "--body", "{}"},
		{"api", "get", "/projects/%7Ealice.example/repos/bbs-playground/%252e%252e/x"},
		{"api", "head", "/projects/~alice.example/repos/bbs-playground"},
	} {
		if playgroundRefused(args, pg) == "" {
			t.Errorf("%v allowed", args)
		}
	}
}
