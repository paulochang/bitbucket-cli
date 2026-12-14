package main

// Write model tests (theme 3): partial failure of --reopen, empty --message and
// --strategy, nothing-to-do and warning forms, batch PR ids.

import (
	"errors"
	"strings"
	"testing"
)

// Prevents: a --reopen write that landed but could not re-resolve its thread ending in a bare
// error: the agent would retry and post twice. The error must say the write landed and give the command.
func TestReopenResolveAgainFailureSaysDoNotRetry(t *testing.T) {
	boom := seqResp{500, `{"errors":[{"message":"boom"}]}`}
	t.Run("comment", func(t *testing.T) {
		routes := roReplyRoutes(seqResp{200, `{"id":12,"version":0}`}, seqResp{200, roComment(10, 3, false)})
		routes["PUT "+roBase+"/comments/10"] = []seqResp{{200, `{"id":10}`}, boom}
		reqs, done := prSeqServer(t, routes)
		defer done()
		out, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--apply")
		want := "commented #12, but resolving thread #10 again failed: bitbucket: HTTP 500: boom; do not retry, run bbs pr thread resolve P/r 9 10 --apply"
		if err == nil || err.Error() != want || exitOf(err) != 1 {
			t.Fatalf("got %v, want %q", err, want)
		}
		if !strings.Contains(out, "commented #12\n") {
			t.Fatalf("the result line must still be printed: %q", out)
		}
		if n := len(*reqs); n == 0 {
			t.Fatal("no requests")
		}
	})
	t.Run("comment edit", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/activities": {{200, cvActivities(roRootWithReply(true))}},
			"GET " + roBase + "/comments/10": {
				{200, roComment(10, 3, true)}, {200, roComment(10, 3, false)}, {200, roComment(10, 4, false)}},
			"PUT " + roBase + "/comments/10": {{200, `{"id":10}`}, {200, `{"id":10,"version":4}`}, boom},
		})
		defer done()
		out, _, err := roRun("pr", "comment", "edit", "P/r", "9", "10", "--reopen", "--body", "new", "--apply")
		want := "edited #10, but resolving thread #10 again failed: bitbucket: HTTP 500: boom; do not retry, run bbs pr thread resolve P/r 9 10 --apply"
		if err == nil || err.Error() != want || exitOf(err) != 1 {
			t.Fatalf("got %v, want %q", err, want)
		}
		if !strings.Contains(out, "edited #10 (version 4)\n") {
			t.Fatalf("the result line must still be printed: %q", out)
		}
	})
}

// Prevents: `pr merge --message ""` or `--strategy ""` being dropped silently and the merge going out without them.
func TestMergeEmptyMessageStrategyIsUsageError(t *testing.T) {
	srv := newCountServer(t)
	for _, args := range [][]string{
		{"pr", "merge", "P/r", "9", "--message", "", "--apply"},
		{"pr", "merge", "P/r", "9", "--message=", "--apply"},
		{"pr", "merge", "P/r", "9", "--strategy", "", "--apply"},
		{"pr", "merge", "P/r", "9", "--strategy=", "--apply"},
	} {
		strictCase(t, srv, args...)
		if _, _, err := runChecked(args...); err == nil || !strings.Contains(err.Error(), "can't be empty") {
			t.Errorf("%v: got %v", args, err)
		}
	}
}

// wmPR is a PR with the given state, reviewers bob and the author al.
func wmPR(id, state string) string {
	return `{"id":` + id + `,"version":2,"state":"` + state + `","title":"T","description":"d","draft":false,` +
		`"author":{"user":{"name":"al","slug":"al"}},` +
		`"toRef":{"id":"refs/heads/main","displayId":"main","repository":{"slug":"r","project":{"key":"P"}}},` +
		`"reviewers":[{"user":{"name":"bob","slug":"bob"}}]}`
}

// Prevents: a no-op printing on stdout (where an agent reads it as a result) instead of `nothing to do: ...` on stderr.
func TestNothingToDoGoesToStderr(t *testing.T) {
	check := func(t *testing.T, args []string, wantErr string) {
		t.Helper()
		out, errOut, err := roRun(args...)
		if err != nil || out != "" || errOut != wantErr+"\n" {
			t.Fatalf("%v: out %q, stderr %q, err %v; want stderr %q only", args, out, errOut, err, wantErr)
		}
	}
	t.Run("pr edit unchanged", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}})
		defer done()
		check(t, []string{"pr", "edit", "P/r", "9", "--title", "T", "--apply"}, "nothing to do: #9 unchanged")
		if find(*reqs, "PUT", roBase) != nil {
			t.Fatal("PUT sent")
		}
	})
	t.Run("thread already resolved", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/comments/10": {{200, roComment(10, 1, true)}},
			"GET " + roBase + "/activities":  {{200, cvActivities(roComment(10, 1, true))}},
		})
		defer done()
		check(t, []string{"pr", "thread", "resolve", "P/r", "9", "10", "--apply"}, "nothing to do: #10 already resolved")
	})
	t.Run("task already open", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/comments/12": {{200, `{"id":12,"version":1,"severity":"BLOCKER","state":"OPEN"}`}},
		})
		defer done()
		check(t, []string{"pr", "task", "reopen", "P/r", "9", "12", "--apply"}, "nothing to do: #12 already open")
	})
	t.Run("reviewer already, author, not a reviewer", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}})
		defer done()
		check(t, []string{"pr", "reviewer", "add", "P/r", "9", "bob", "--apply"}, "nothing to do: bob already a reviewer")
		check(t, []string{"pr", "reviewer", "add", "P/r", "9", "al", "--apply"}, "nothing to do: al is the author")
		check(t, []string{"pr", "reviewer", "remove", "P/r", "9", "zed", "--apply"}, "nothing to do: zed not a reviewer")
		for _, r := range *reqs {
			if r.method != "GET" {
				t.Fatalf("write sent: %v", r)
			}
		}
	})
	for _, c := range []struct{ sub, state, want string }{
		{"merge", "MERGED", "nothing to do: #9 already merged"},
		{"decline", "DECLINED", "nothing to do: #9 already declined"},
	} {
		for _, apply := range []bool{true, false} {
			t.Run(c.sub+" "+c.state, func(t *testing.T) {
				reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", c.state)}}})
				defer done()
				args := []string{"pr", c.sub, "P/r", "9"}
				if apply {
					args = append(args, "--apply")
				}
				check(t, args, c.want)
				for _, r := range *reqs {
					if r.method != "GET" {
						t.Fatalf("write sent: %v", r)
					}
				}
			})
		}
	}
}

// Prevents: skipped users being announced as plain stdout lines that look like results.
func TestSkippedIsAWarningOnStderr(t *testing.T) {
	src := `{"id":8,"reviewers":[{"user":{"name":"carl","slug":"carl","active":false}},{"user":{"name":"alice.example","slug":"alice.example"}}]}`
	t.Run("pr create", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + prPath + "/8":                                {{200, src}},
			"GET /rest/api/1.0/projects/P/repos/r/default-branch": {{200, `{"id":"refs/heads/main"}`}},
			"POST " + prPath:                                      {{200, `{"id":20}`}},
		})
		defer done()
		_, errOut, err := roRun("pr", "create", "P/r", "--from", "f", "--title", "T", "--reviewers-from", "8", "--apply")
		if err != nil || !strings.Contains(errOut, "warning: skipped carl (inactive)\n") || !strings.Contains(errOut, "warning: skipped alice.example (author)\n") {
			t.Fatalf("%q %v", errOut, err)
		}
		_ = reqs
	})
	t.Run("reviewer add --from-pr", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase:                    {{200, wmPR("9", "OPEN")}},
			"GET " + prPath + "/8":             {{200, src}},
			"POST " + roBase + "/participants": {{200, `{"user":{"name":"x"}}`}},
		})
		defer done()
		out, errOut, err := roRun("pr", "reviewer", "add", "P/r", "9", "--from-pr", "8", "--apply")
		if err != nil || !strings.Contains(errOut, "warning: skipped carl (inactive)\n") || strings.Contains(out, "skipped") {
			t.Fatalf("%q %q %v", out, errOut, err)
		}
	})
}

// Prevents: batch PR ids being parsed as a single id, a failure stopping the rest, or a bad id sending requests.
func TestBatchPRIds(t *testing.T) {
	t.Run("two ids, one fails: both attempted, exit 1", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + prPath + "/9":                             {{200, wmPR("9", "OPEN")}},
			"GET " + prPath + "/10":                            {{200, wmPR("10", "OPEN")}},
			"PUT " + prPath + "/9/participants/alice.example":  {{200, `{"approved":true}`}},
			"PUT " + prPath + "/10/participants/alice.example": {{404, `{"errors":[{"message":"no PR 10"}]}`}},
			"GET /rest/api/1.0/users":                          {{200, `{"values":[{"name":"alice.example","slug":"alice.example"}],"isLastPage":true}`}},
		})
		defer done()
		out, errOut, err := roRun("pr", "approve", "P/r", "10", "9", "--apply")
		if err == nil || exitOf(err) != 1 {
			t.Fatalf("want exit 1, got %v", err)
		}
		if out != "approved #9\n" || !strings.Contains(errOut, "error: #10: bitbucket: HTTP 404: no PR 10\n") {
			t.Fatalf("out %q stderr %q", out, errOut)
		}
		if find(*reqs, "PUT", prPath+"/10/participants/alice.example") == nil || find(*reqs, "PUT", prPath+"/9/participants/alice.example") == nil {
			t.Fatalf("both ids must be attempted: %v", *reqs)
		}
	})
	t.Run("repo plus two ids, dry run per id", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + prPath + "/9":  {{200, wmPR("9", "OPEN")}},
			"GET " + prPath + "/10": {{200, wmPR("10", "OPEN")}},
		})
		defer done()
		out, _, err := roRun("pr", "merge", "P/r", "9", "10")
		if err != nil || out != "would merge #9 into main (add --apply)\nwould merge #10 into main (add --apply)\n" {
			t.Fatalf("%q %v", out, err)
		}
		for _, r := range *reqs {
			if r.method != "GET" {
				t.Fatalf("write sent: %v", r)
			}
		}
	})
	t.Run("non-numeric id is a usage error with no request", func(t *testing.T) {
		srv := newCountServer(t)
		for _, sub := range []string{"approve", "unapprove", "needs-work", "merge", "decline"} {
			strictCase(t, srv, "pr", sub, "P/r", "9", "abc")
			strictCase(t, srv, "pr", sub, "P/r", "9", "P/r2")
			strictCase(t, srv, "pr", sub, "9", "x/y")
		}
	})
}

var _ = errors.New

// Prevents: a multi-step dry run printing several lines or sending a write: it is one line naming every step.
func TestDryRunMultiStepLines(t *testing.T) {
	t.Run("comment --reopen on a resolved thread", func(t *testing.T) {
		reqs, done := prSeqServer(t, roReplyRoutes(seqResp{200, `{"id":12}`}, seqResp{200, roComment(10, 3, false)}))
		defer done()
		out, errOut, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x")
		want := "would reopen #10, reply to #11 on #9: 1 char, resolve #10 again (add --apply)\n"
		if err != nil || out != want || errOut != "" {
			t.Fatalf("%q %q %v", out, errOut, err)
		}
		for _, r := range *reqs {
			if r.method != "GET" {
				t.Fatalf("write sent: %v", r)
			}
		}
	})
	t.Run("reviewers add: several users, one line", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}})
		defer done()
		out, errOut, err := roRun("pr", "reviewer", "add", "P/r", "9", "a", "bob", "c")
		if err != nil || out != "would add reviewers a, c to #9 (add --apply)\n" || errOut != "nothing to do: bob already a reviewer\n" {
			t.Fatalf("%q %q %v", out, errOut, err)
		}
		for _, r := range *reqs {
			if r.method != "GET" {
				t.Fatalf("write sent: %v", r)
			}
		}
	})
	t.Run("edit names the fields", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}})
		defer done()
		out, _, err := roRun("pr", "edit", "P/r", "9", "--title", "New", "--description", "e", "--draft")
		if err != nil || out != "would edit #9: title, description, draft state (add --apply)\n" {
			t.Fatalf("%q %v", out, err)
		}
	})
	t.Run("json", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}})
		defer done()
		out, errOut, err := roRun("pr", "merge", "P/r", "9", "--json")
		if err != nil || out != `{"dryRun":true,"would":"merge #9 into main"}`+"\n" || errOut != "dry run: add --apply to write\n" {
			t.Fatalf("%q %q %v", out, errOut, err)
		}
	})
}

// Prevents: a multi-step or batch dry run sending a write through a path the one-argument table misses.
func TestDryRunVariantsSendNoWrites(t *testing.T) {
	editRoutes := map[string][]seqResp{
		"GET " + roBase + "/activities": {{200, cvActivities(roRootWithReply(true))}},
		"GET " + roBase + "/comments/10": {
			{200, roComment(10, 3, true)}, {200, roComment(10, 3, false)}, {200, roComment(10, 4, false)}},
	}
	for _, c := range []struct {
		name   string
		routes map[string][]seqResp
		args   []string
	}{
		{"comment reply reopen", roReplyRoutes(seqResp{200, `{"id":12}`}, seqResp{200, roComment(10, 3, false)}),
			[]string{"pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x"}},
		{"comment edit reopen", editRoutes, []string{"pr", "comment", "edit", "P/r", "9", "10", "--reopen", "--body", "new"}},
		{"create reviewers-from", map[string][]seqResp{
			"GET " + rvSrc: {{200, rvSrcBody(rvUser("a", "a"), rvUser("c", "c"))}},
			"GET /rest/api/1.0/projects/P/repos/r/default-branch": {{200, `{"id":"refs/heads/main"}`}},
		}, []string{"pr", "create", "P/r", "--from", "f", "--title", "T", "--reviewers-from", "93", "--reviewer", "z"}},
		{"reviewer add from-pr", map[string][]seqResp{
			"GET " + rvPR:  {{200, rvPRBody("me")}},
			"GET " + rvSrc: {{200, rvSrcBody(rvUser("a", "a"))}},
		}, []string{"pr", "reviewer", "add", "P/r", "9", "--from-pr", "93"}},
		{"merge two ids", map[string][]seqResp{
			"GET " + prPath + "/9":  {{200, wmPR("9", "OPEN")}},
			"GET " + prPath + "/10": {{200, wmPR("10", "OPEN")}},
		}, []string{"pr", "merge", "P/r", "9", "10"}},
		{"edit two fields", map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}},
			[]string{"pr", "edit", "P/r", "9", "--title", "t", "--description", "d"}},
		{"json", map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", "OPEN")}}},
			[]string{"pr", "decline", "P/r", "9", "--json"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, c.routes)
			defer done()
			out, errOut, err := roRun(c.args...)
			if err != nil || out == "" || !strings.Contains(out, "--apply") && !strings.Contains(errOut, "--apply") {
				t.Fatalf("out %q stderr %q err %v", out, errOut, err)
			}
			for _, r := range *reqs {
				if r.method != "GET" {
					t.Fatalf("write sent: %v", r)
				}
			}
		})
	}
}

// Prevents: merging a declined PR (or declining a merged one) reaching the server, in a dry run or not.
func TestMergeDeclineCrossState(t *testing.T) {
	for _, c := range []struct{ sub, state, want string }{
		{"merge", "DECLINED", "#9 is declined; cannot merge"},
		{"decline", "MERGED", "#9 is merged; cannot decline"},
	} {
		for _, apply := range []bool{false, true} {
			reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase: {{200, wmPR("9", c.state)}}})
			args := []string{"pr", c.sub, "P/r", "9"}
			if apply {
				args = append(args, "--apply")
			}
			out, _, err := roRun(args...)
			done()
			if err == nil || err.Error() != c.want || exitOf(err) != 1 || out != "" {
				t.Errorf("%v: out %q err %v; want exit 1 %q", args, out, err, c.want)
			}
			for _, r := range *reqs {
				if r.method != "GET" {
					t.Errorf("%v: write sent: %v", args, r)
				}
			}
		}
	}
}

// Prevents: a command that calls applyFlag without being (write), or a (write) leaf without --apply at runtime.
func TestApplyFlagOnlyOnWriteCommands(t *testing.T) {
	writes := map[string]bool{}
	for _, p := range writeLeaves(t) {
		writes[p] = true
	}
	for _, p := range sortedKeys(codeInventory(t).paths) {
		reg, _ := registeredFlags(t, p)
		if reg["--apply"] != writes[p] {
			t.Errorf("`bbs %s`: has --apply = %v but (write) = %v", p, reg["--apply"], writes[p])
		}
	}
}
