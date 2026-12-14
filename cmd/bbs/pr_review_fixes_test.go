package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

// Regression tests for the code-review fixes of the comment, thread and task commands.

func TestPrWhich2CanonicalIDs(t *testing.T) {
	for _, id := range []string{"010", "+10", "#010"} {
		_, done := prSeqServer(t, thRoutes(false, seqResp{200, `{"id":10,"version":3,"threadResolved":true}`}))
		out, err := thRun("resolve", "P/r", "9", id)
		done()
		if err != nil || out != "resolved #10\n" {
			t.Fatalf("%s: %q %v", id, out, err)
		}
	}
	_, _, cid, err := prWhich2([]string{"P/r", "009", "0012"})
	if err != nil || cid != "12" {
		t.Fatal(cid, err)
	}
	if _, id, err := prWhich([]string{"P/r", "+9"}); err != nil || id != "9" {
		t.Fatal(id, err)
	}
}

func TestPrErrorsKeepClientError(t *testing.T) {
	status := func(err error) int {
		var ae *client.Error
		if !errors.As(err, &ae) {
			return 0
		}
		return ae.Status
	}
	t.Run("diagnosed resolved thread", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"POST " + roBase + "/comments":   {{400, `<html><body>Bad Request</body></html>`}},
			"GET " + roBase + "/comments/11": {{200, roComment(11, 1, true)}},
			"GET " + roBase + "/activities":  {{200, cvActivities(roRootWithReply(true))}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--body", "x", "--apply")
		want := "thread #10 is resolved; reopen it with bbs pr thread reopen or pass --reopen"
		if err == nil || err.Error() != want || status(err) != 400 || logKind(err) != "api" {
			t.Fatalf("%v %d", err, status(err))
		}
	})
	t.Run("stale version", func(t *testing.T) {
		_, done := prSeqServer(t, thRoutes(false, seqResp{409, `{"errors":[{"message":"stale"}]}`}))
		defer done()
		_, err := thRun("resolve", "P/r", "9", "10")
		if err == nil || err.Error() != "comment #10 changed since it was read; run again" || status(err) != 409 {
			t.Fatalf("%v %d", err, status(err))
		}
	})
	t.Run("forbidden", func(t *testing.T) {
		_, done := prSeqServer(t, thRoutes(false, seqResp{403, `{"errors":[{"message":"no way"}]}`}))
		defer done()
		_, err := thRun("resolve", "P/r", "9", "10")
		if err == nil || err.Error() != "can't resolve thread #10: no way" || status(err) != 403 {
			t.Fatalf("%v %d", err, status(err))
		}
	})
	t.Run("comment not found", func(t *testing.T) {
		_, done := prServer(t, map[string]string{"GET " + prPath + "/9/comments/99": roComment(99, 1, false)})
		defer done()
		_, err := cvRun(t, "P/r", "9", "99")
		if err == nil || err.Error() != "comment #99 not found in PR 9" || status(err) != 404 {
			t.Fatalf("%v %d", err, status(err))
		}
	})
}

func TestPrCommentRootNotFoundKinds(t *testing.T) {
	act := prPath + "/9/activities"
	t.Run("PR named by the server", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, roComment(10, 1, false)}}, "GET " + act: {{404,
			`{"errors":[{"message":"Pull request 9 does not exist","exceptionName":"com.atlassian.bitbucket.pull.NoSuchPullRequestException"}]}`}}})
		defer done()
		_, err := cvRun(t, "P/r", "9", "10")
		if err == nil || err.Error() != "bitbucket: HTTP 404: Pull request 9 does not exist" {
			t.Fatal(err)
		}
	})
	t.Run("repository named by the server", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, roComment(10, 1, false)}}, "GET " + act: {{404,
			`{"errors":[{"message":"Repository P/r does not exist","exceptionName":"com.atlassian.bitbucket.repository.NoSuchRepositoryException"}]}`}}})
		defer done()
		_, err := cvRun(t, "P/r", "9", "10")
		if err == nil || !strings.Contains(err.Error(), "Repository P/r does not exist") {
			t.Fatal(err)
		}
	})
	t.Run("bare 404 and the PR is gone", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + act:    {{404, `<html><body>Not Found</body></html>`}},
			"GET " + roBase: {{404, `<html><body>Not Found</body></html>`}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "10", "--reopen", "--body", "x", "--apply")
		if err == nil || err.Error() != "bitbucket: HTTP 404: PR 9 not found in P/r" {
			t.Fatal(err)
		}
		if got := roSeq(*reqs); got != "GET /activities, GET " {
			t.Fatal(got)
		}
	})
	t.Run("bare 404 and the PR exists: the comment is missing", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + act:    {{404, `<html><body>Not Found</body></html>`}},
			"GET " + roBase: {{200, `{"id":9}`}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "10", "--reopen", "--body", "x", "--apply")
		if err == nil || err.Error() != "comment #10 not found in PR 9" {
			t.Fatal(err)
		}
	})
	t.Run("JSON 404 without exception: the comment is missing", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, roComment(10, 1, false)}}})
		defer done()
		_, err := cvRun(t, "P/r", "9", "10")
		if err == nil || err.Error() != "comment #10 not found in PR 9" {
			t.Fatal(err)
		}
		if find(*reqs, "GET", roBase) != nil {
			t.Fatal("the PR must not be probed when the server gave a message")
		}
	})
}

func TestPrCommentViewKeepsIndent(t *testing.T) {
	cm := `{"id":10,"version":1,"text":"    code\r\n  more  \r\n\r\n","author":{"name":"al"},"threadResolved":false,"permittedOperations":{"editable":true}}`
	_, done := prServer(t, map[string]string{
		"GET " + prPath + "/9/comments/10": cm,
		"GET " + prPath + "/9/activities":  cvActivities(cm),
	})
	defer done()
	out, err := cvRun(t, "P/r", "9", "10")
	if err != nil || !strings.HasSuffix(out, "\n\n    code\n  more\n") {
		t.Fatalf("%v %q", err, out)
	}
	// --json carries the server's text untouched
	out, err = cvRun(t, "P/r", "9", "10", "--json")
	if err != nil || !strings.Contains(out, `"text":"    code\r\n  more  \r\n\r\n"`) {
		t.Fatalf("%v %q", err, out)
	}
}

func TestPrCommentNeedsBody(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
	}{
		{"pr comment", []string{"pr", "comment", "P/r", "9"}},
		{"pr comment edit", []string{"pr", "comment", "edit", "P/r", "9", "10"}},
	} {
		err := run(c.args)
		if !errors.As(err, new(usageError)) || err.Error() != c.name+" needs --body or --body-file" {
			t.Fatalf("%v: %v", c.args, err)
		}
	}
}

func TestPrCommentDispatch(t *testing.T) {
	for _, w := range []string{"help"} {
		out, err := runOutErr("pr", "comment", w, "--apply")
		if err != nil || strings.Count(out, "\n") != 4 || !strings.HasPrefix(out, "pr comment [PROJ/repo] ID") ||
			!strings.Contains(out, "\npr comment view ") || !strings.Contains(out, "\npr comment edit ") {
			t.Fatalf("%s: %v %q", w, err, out)
		}
	}
	// -h and --help go to the comment handler's flag set: its own line only
	for _, w := range []string{"-h", "--help"} {
		out, _ := runOutErr("pr", "comment", w, "--apply")
		if !strings.HasPrefix(out, "pr comment [PROJ/repo] ID") || strings.Contains(out, "pr comment view") {
			t.Fatalf("%s: %q", w, out)
		}
	}
	// a word that is no subcommand is the comment handler's business
	err := run([]string{"pr", "comment", "frobnicate"})
	if !errors.As(err, new(usageError)) || errors.As(err, new(unknownError)) {
		t.Fatalf("%v", err)
	}
	// a plain comment still posts, and the other dispatch users are untouched
	reqs, done := prServer(t, map[string]string{"POST " + prPath + "/9/comments": `{"id":5}`})
	defer done()
	if out := runOut(t, "pr", "comment", "P/r", "9", "--body", "x", "--apply"); out != "commented #5\n" {
		t.Fatalf("%q", out)
	}
	if find(*reqs, "POST", prPath+"/9/comments") == nil {
		t.Fatal(*reqs)
	}
	if err := run([]string{"pr", "thread", "frobnicate"}); !errors.As(err, new(unknownError)) {
		t.Fatalf("%v", err)
	}
}

// runOutErr runs the command and returns its stdout and error.
func runOutErr(args ...string) (string, error) {
	var err error
	out := capture(func() { err = run(args) })
	return out, err
}

func TestDispatchOr(t *testing.T) {
	var got []string
	def := func(a []string) error { got = a; return nil }
	m := subs{"sub": func(a []string) error { got = append([]string{"sub"}, a...); return nil }}
	for _, c := range []struct{ args, want string }{
		{"sub x", "sub x"}, {"P/r 9 --body x", "P/r 9 --body x"}, {"", ""}, {"-h", "-h"},
	} {
		got = nil
		if err := dispatchOr("zz", m, def, strings.Fields(c.args)); err != nil || strings.Join(got, " ") != c.want {
			t.Fatalf("%q: %v %q", c.args, err, got)
		}
	}
}

func TestPrDraftComment(t *testing.T) {
	draft := `{"id":10,"version":0,"text":"draft","author":{"name":"al"},"state":"PENDING","threadResolved":false,"permittedOperations":{"editable":true}}`
	t.Run("view shows it without the activity lookup", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, draft}}})
		defer done()
		out, _, err := roRun("pr", "comment", "view", "P/r", "9", "10")
		if err != nil || !strings.Contains(out, "id: 10\n") || !strings.Contains(out, "state: PENDING\n") || !strings.HasSuffix(out, "\n\ndraft\n") {
			t.Fatalf("%v %q", err, out)
		}
		if roSeq(*reqs) != "GET /comments/10" {
			t.Fatal(roSeq(*reqs))
		}
	})
	t.Run("view --json", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, draft}}})
		defer done()
		out, _, err := roRun("pr", "comment", "view", "P/r", "9", "10", "--json")
		if err != nil || !strings.Contains(out, `"state":"PENDING"`) {
			t.Fatalf("%v %q", err, out)
		}
	})
	for _, c := range []struct{ group, sub string }{{"thread", "resolve"}, {"thread", "reopen"}, {"task", "resolve"}, {"task", "reopen"}} {
		t.Run(c.group+" "+c.sub+" says draft, not not-found", func(t *testing.T) {
			reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, draft}}})
			defer done()
			_, _, err := roRun("pr", c.group, c.sub, "P/r", "9", "10")
			if err == nil || !errors.As(err, new(usageError)) || err.Error() != "#10 is a draft comment; publish the review first" {
				t.Fatal(err)
			}
			if roSeq(*reqs) != "GET /comments/10" {
				t.Fatal(roSeq(*reqs))
			}
		})
	}
}

// A review of your own PR is a message-less 400 on the server (observed on a live server), so
// the author on the PR read is compared with the token's user before any PUT.
func TestPrReviewOwnPR(t *testing.T) {
	own := strings.Replace(wmPR("9", "OPEN"), `"name":"al","slug":"al"`, `"name":"Alice.Example","slug":"alice.example"`, 1)
	usersGet := seqResp{200, `{"values":[{"name":"alice.example","slug":"alice.example"}],"isLastPage":true}`}
	t.Run("single id, every review verb, no PUT", func(t *testing.T) {
		for _, sub := range []string{"approve", "unapprove", "needs-work"} {
			reqs, done := prSeqServer(t, map[string][]seqResp{
				"GET /rest/api/1.0/users": {usersGet},
				"GET " + prPath + "/9":    {{200, own}},
			})
			out, _, err := roRun("pr", sub, "P/r", "9", "--apply")
			done()
			if err == nil || exitOf(err) != 1 || out != "" || err.Error() != "you are the author; you can't review your own PR" {
				t.Fatalf("%s: %q %v", sub, out, err)
			}
			if find(*reqs, "PUT", prPath+"/9/participants/alice.example") != nil {
				t.Fatalf("%s sent a PUT: %v", sub, *reqs)
			}
		}
	})
	t.Run("dry run refuses too", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"GET /rest/api/1.0/users": {usersGet}, "GET " + prPath + "/9": {{200, own}}})
		defer done()
		out, _, err := roRun("pr", "approve", "P/r", "9")
		if err == nil || out != "" {
			t.Fatalf("%q %v", out, err)
		}
	})
	t.Run("batch: the other ids still run, exit 1", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET /rest/api/1.0/users":                          {usersGet},
			"GET " + prPath + "/9":                             {{200, own}},
			"GET " + prPath + "/10":                            {{200, wmPR("10", "OPEN")}},
			"PUT " + prPath + "/10/participants/alice.example": {{200, `{"approved":true}`}},
		})
		defer done()
		out, errOut, err := roRun("pr", "approve", "P/r", "9", "10", "--apply")
		if err == nil || exitOf(err) != 1 || out != "approved #10\n" ||
			!strings.Contains(errOut, "error: #9: you are the author; you can't review your own PR\n") || !strings.Contains(err.Error(), "1 of 2 failed") {
			t.Fatalf("%q %q %v", out, errOut, err)
		}
		if find(*reqs, "PUT", prPath+"/9/participants/alice.example") != nil || find(*reqs, "PUT", prPath+"/10/participants/alice.example") == nil {
			t.Fatal(*reqs)
		}
	})
}
