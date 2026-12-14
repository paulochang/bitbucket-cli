package main

import "testing"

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
