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
	repoLike         = regexp.MustCompile(`^~?[\w.-]+/[\w.-]+$`)
	playgroundAPIRe  = regexp.MustCompile(`/projects/([^/?#]+)/repos/([^/?#]+)`)
	playgroundEmoRe  = regexp.MustCompile(`^/rest/emoticons/latest/search(\?|$)`)
	playgroundGitCmd = map[string]bool{"checkout": true, "add": true, "commit": true, "config": true, "rev-parse": true, "ls-files": true, "show": true}
)

// playgroundRepoOK reports whether repo may be the playground: a repo of a personal project (~USER/slug),
// so a typo or a stray BBS_PLAYGROUND_REPO can never point the suite at a team repo.
func playgroundRepoOK(repo string) bool { return playgroundRepoRe.MatchString(repo) }

func playgroundUnescape(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// playgroundRefused reports why the bbs call args must not run ("" = allowed): every call names the
// playground repo explicitly (a first-class PROJ/repo token, or the repo of an `api` path), and no
// other repo-like token, --project, --repo or -R appears. Only `me` and the emoticon search need no repo.
func playgroundRefused(args []string, repo string) string {
	if len(args) == 0 {
		return "no arguments"
	}
	if len(args) == 1 && args[0] == "me" {
		return ""
	}
	if args[0] == "api" {
		if len(args) < 3 {
			return "api needs a method and a path"
		}
		path := args[2]
		if strings.Contains(path, "..") || strings.Contains(strings.ToLower(path), "%2e") || strings.Contains(path, "\\") || strings.Contains(path, "://") {
			return "unsafe api path " + path
		}
		if playgroundEmoRe.MatchString(path) {
			return ""
		}
		m := playgroundAPIRe.FindStringSubmatch(path)
		if m == nil {
			return "api path names no repo: " + path
		}
		if !strings.EqualFold(playgroundUnescape(m[1])+"/"+playgroundUnescape(m[2]), repo) {
			return "api path is for another repo: " + path
		}
		return ""
	}
	found := false
	for _, a := range args[1:] {
		switch {
		case a == "--project" || strings.HasPrefix(a, "--project=") || a == "--repo" || strings.HasPrefix(a, "--repo=") || a == "-R" || strings.HasPrefix(a, "-R="):
			return "refusing " + a + ": the repo is a positional and must be the playground"
		case strings.HasPrefix(a, "-"):
		case repoLike.MatchString(a):
			if !strings.EqualFold(a, repo) {
				return "refusing " + a + ": not the playground " + repo
			}
			found = true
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

// playgroundGitRefused reports why the git call args must not run ("" = allowed): clone only of the
// playground URL, push only to origin of a bbs-pg-* branch (create or delete), everything else local.
func playgroundGitRefused(args []string, base, repo string) string {
	if len(args) == 0 {
		return "no arguments"
	}
	switch args[0] {
	case "clone":
		want := playgroundGitURL(base, repo)
		for _, a := range args[1:] {
			if strings.Contains(a, "://") && a != want {
				return "clone of " + a + ", not the playground"
			}
		}
		for _, a := range args[1:] {
			if a == want {
				return ""
			}
		}
		return "clone without the playground URL"
	case "push":
		rest := args[1:]
		if len(rest) == 3 && rest[1] == "--delete" {
			rest = []string{rest[0], rest[2]}
		}
		if len(rest) != 2 || rest[0] != "origin" || !strings.HasPrefix(rest[1], playgroundBranchPrefix) || strings.ContainsAny(rest[1], ":/ ") {
			return "push only to origin, one " + playgroundBranchPrefix + "* branch"
		}
		return ""
	}
	if !playgroundGitCmd[args[0]] {
		return "git " + args[0] + " is not allowed"
	}
	return ""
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
	for _, c := range []struct {
		args    []string
		refused bool
	}{
		{[]string{"clone", "-q", "--depth", "1", good, "dir"}, false},
		{[]string{"clone", "https://host/git/scm/ACME/acme-site.git", "dir"}, true},
		{[]string{"clone", good, "https://evil/x.git"}, true},
		{[]string{"clone", "dir"}, true},
		{[]string{"push", "origin", "bbs-pg-abc"}, false},
		{[]string{"push", "origin", "--delete", "bbs-pg-abc"}, false},
		{[]string{"push", "origin", "main"}, true},
		{[]string{"push", "origin", "--delete", "main"}, true},
		{[]string{"push", "https://host/git/scm/ACME/x.git", "bbs-pg-abc"}, true},
		{[]string{"push", "origin", "bbs-pg-abc:main"}, true},
		{[]string{"push", "origin", "bbs-pg-a/b"}, true},
		{[]string{"push", "--force", "origin", "bbs-pg-abc"}, true},
		{[]string{"push"}, true},
		{[]string{"checkout", "-q", "-b", "bbs-pg-abc", "origin/main"}, false},
		{[]string{"add", "f.txt"}, false},
		{[]string{"commit", "-q", "-m", "x"}, false},
		{[]string{"fetch", "origin"}, true},
		{[]string{"remote", "set-url", "origin", "x"}, true},
		{nil, true},
	} {
		if got := playgroundGitRefused(c.args, base, pg) != ""; got != c.refused {
			t.Errorf("%v: refused=%v, want %v", c.args, got, c.refused)
		}
	}
}
