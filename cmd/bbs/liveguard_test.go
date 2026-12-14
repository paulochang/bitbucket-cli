package main

import (
	"encoding/json"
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
	// login and logout write the user's keychain item and config file, not the
	// server, but the live suite must never overwrite them either (`check` is a read).
	"login": true, "logout": true,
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
		{[]string{"login", "--token-stdin"}, true},
		{[]string{"logout"}, true},
		{[]string{"check", "--json"}, false},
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
// runs in the normal suite, and it is written to refuse before any request: every bbs call (and the browse PUT) of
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
	case "post", "delete":
		return playgroundBranchWriteRefused(args[0], args[1:], repo)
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
	if len(args) == 1 && (args[0] == "me" || args[0] == "serverinfo") {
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

// The argv of the branch writes of the playground suite, built here so the suite and the guard tests
// use the same lists (the guard accepts exactly these shapes). The branches go through REST because
// git push is not available on every server.
func pgBranchesPath(repo string) string {
	return "/rest/branch-utils/latest/projects/" + strings.Replace(repo, "/", "/repos/", 1) + "/branches"
}
func pgBranchCreateArgs(repo, name, start string) []string {
	return []string{"api", "post", pgBranchesPath(repo), "--body", `{"name":"` + name + `","startPoint":"refs/heads/` + start + `"}`, "--apply"}
}
func pgBranchDeleteArgs(repo, name string) []string {
	return []string{"api", "delete", pgBranchesPath(repo), "--body", `{"name":"refs/heads/` + name + `"}`, "--apply"}
}

func playgroundBranchOK(b string) bool {
	return strings.HasPrefix(b, playgroundBranchPrefix) && !strings.ContainsAny(b, ":/ \t\"\\") && !strings.HasPrefix(b, "-")
}

var (
	playgroundBranchUtilsRe = regexp.MustCompile(`^/rest/branch-utils/latest/projects/(~?[\w.-]+)/repos/([\w.-]+)/branches$`)
	playgroundBrowseRe      = regexp.MustCompile(`^/rest/api/latest/projects/(~?[\w.-]+)/repos/([\w.-]+)/browse/([\w.-]+)$`)
)

// playgroundBrowseRefused checks the path of the one direct HTTP call of the suite, the multipart
// PUT that commits a root-level file to a branch (`bbs api` cannot send multipart).
func playgroundBrowseRefused(path, repo string) string {
	m := playgroundBrowseRe.FindStringSubmatch(path)
	if m == nil {
		return "not a browse path of a root-level file: " + path
	}
	if !strings.EqualFold(m[1]+"/"+m[2], repo) {
		return "browse path is for another repo: " + path
	}
	return ""
}

// playgroundBranchWriteRefused checks `api post|delete` on the branches of the playground: exactly
// `PATH --body {"name":...} --apply`, and the name is a bbs-pg-* branch (post: with an optional
// startPoint of a refs/heads/ ref; delete: refs/heads/bbs-pg-*).
func playgroundBranchWriteRefused(method string, rest []string, repo string) string {
	if len(rest) != 4 || rest[1] != "--body" || rest[3] != "--apply" {
		return "api " + method + " takes only PATH --body JSON --apply"
	}
	if m := playgroundBranchUtilsRe.FindStringSubmatch(playgroundUnescape(rest[0])); m == nil || !strings.EqualFold(m[1]+"/"+m[2], repo) {
		return "api " + method + " only on the playground's branch-utils branches: " + rest[0]
	}
	var b struct {
		Name       string `json:"name"`
		StartPoint string `json:"startPoint"`
	}
	dec := json.NewDecoder(strings.NewReader(rest[2]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return "bad branch body: " + err.Error()
	}
	name := b.Name
	if method == "delete" {
		if !strings.HasPrefix(name, "refs/heads/") || b.StartPoint != "" {
			return "delete body must be {name: refs/heads/" + playgroundBranchPrefix + "*}"
		}
		name = strings.TrimPrefix(name, "refs/heads/")
	} else if b.StartPoint != "" && (!strings.HasPrefix(b.StartPoint, "refs/heads/") || strings.ContainsAny(b.StartPoint, " \\")) {
		return "startPoint must be a refs/heads/ ref"
	}
	if !playgroundBranchOK(name) {
		return "branch name must be " + playgroundBranchPrefix + "* without slashes: " + name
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
		{[]string{"serverinfo", "x"}, true},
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

func TestPlaygroundBranchWrites(t *testing.T) {
	const pg = defaultPlaygroundRepo
	br := playgroundBranchPrefix + "x1-a"
	for _, args := range [][]string{pgBranchCreateArgs(pg, br, "main"), pgBranchDeleteArgs(pg, br), {"serverinfo"}} {
		if why := playgroundRefused(args, pg); why != "" {
			t.Errorf("%v refused: %s", args, why)
		}
	}
	path := pgBranchesPath(pg)
	if path != "/rest/branch-utils/latest/projects/~alice.example/repos/bbs-playground/branches" {
		t.Fatal(path)
	}
	for _, args := range [][]string{
		pgBranchCreateArgs(pg, "main", "main"),
		pgBranchDeleteArgs(pg, "main"),
		pgBranchCreateArgs("ACME/acme-site", br, "main"),
		pgBranchDeleteArgs("~other/x", br),
		pgBranchCreateArgs(pg, br+"/x", "main"),
		pgBranchCreateArgs(pg, br, "main\" "),
		{"api", "post", path, "--body", `{"name":"` + br + `"}`}, // no --apply
		{"api", "post", path, "--body", `{"name":"` + br + `","force":true}`},
		{"api", "post", path, "--body", `{"name":"` + br + `","startPoint":"https://x/y"}`},
		{"api", "delete", path, "--body", `{"name":"` + br + `"}`, "--apply"},
		{"api", "delete", path, "--body", `{"name":"refs/heads/` + br + `","startPoint":"refs/heads/main"}`, "--apply"},
		{"api", "post", path + "/x", "--body", `{"name":"` + br + `"}`, "--apply"},
		{"api", "put", path, "--body", `{"name":"` + br + `"}`, "--apply"},
		{"api", "post", "/rest/api/latest/projects/~alice.example/repos/bbs-playground/pull-requests/1/merge", "--body", "{}", "--apply"},
		{"api", "post", path, "--body-file", "-", "--apply"},
	} {
		if playgroundRefused(args, pg) == "" {
			t.Errorf("%v allowed", args)
		}
	}
	for path, ok := range map[string]bool{
		"/rest/api/latest/projects/~alice.example/repos/bbs-playground/browse/pg-x1-a.txt": true,
		"/rest/api/latest/projects/~ALICE.example/repos/bbs-playground/browse/README.md":   true,
		"/rest/api/latest/projects/~alice.example/repos/bbs-playground/browse/dir/a.txt":   false,
		"/rest/api/latest/projects/~alice.example/repos/bbs-playground/browse/..%2fa":      false,
		"/rest/api/latest/projects/~alice.example/repos/bbs-playground/browse/a?x=1":       false,
		"/rest/api/latest/projects/~alice.example/repos/bbs-playground/browse/":            false,
		"/rest/api/latest/projects/ACME/repos/acme-site/browse/a.txt":                    false,
		"/rest/api/latest/projects/~alice.example/repos/other/browse/a.txt":                false,
		"/rest/api/1.0/projects/~alice.example/repos/bbs-playground/browse/a.txt":          false,
		"/x/rest/api/latest/projects/~alice.example/repos/bbs-playground/browse/a.txt":     false,
	} {
		if got := playgroundBrowseRefused(path, pg) == ""; got != ok {
			t.Errorf("%s: allowed=%v, want %v", path, got, ok)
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
