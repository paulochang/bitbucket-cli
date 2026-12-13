package main

import (
	"encoding/json"
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

// cdComment builds the GET response of a comment with n replies.
func cdComment(version, replies int, deletable bool) string {
	rs := []any{}
	for i := 0; i < replies; i++ {
		rs = append(rs, map[string]any{"id": 20 + i})
	}
	b, _ := json.Marshal(map[string]any{
		"id": 10, "version": version, "text": "old", "comments": rs,
		"permittedOperations": map[string]any{"deletable": deletable},
	})
	return string(b)
}

func cdRun(args ...string) (string, error) {
	var err error
	out := capture(func() { err = run(append(append([]string{"pr", "comment", "delete"}, args...), "--apply")) })
	return out, err
}

func TestPrCommentDeleteHappy(t *testing.T) {
	for _, v := range []int{0, 3} {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + ceCm:    {{200, cdComment(v, 0, true)}},
			"DELETE " + ceCm: {{204, ``}},
		})
		out, err := cdRun("P/r", "9", "10")
		done()
		if err != nil {
			t.Fatal(err)
		}
		if out != "deleted #10\n" {
			t.Fatalf("%q", out)
		}
		if got := ceMethods(*reqs); got != "GET,DELETE" {
			t.Fatalf("order %s", got)
		}
		del := find(*reqs, "DELETE", ceCm)
		if want := "version=" + string(rune('0'+v)); del.query != want {
			t.Fatalf("query %q want %q", del.query, want)
		}
	}
}

func TestPrCommentDeleteJSON(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + ceCm:    {{200, cdComment(1, 0, true)}},
		"DELETE " + ceCm: {{204, ``}},
	})
	defer done()
	out, err := cdRun("P/r", "9", "10", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || m["ok"] != true || len(m) != 1 {
		t.Fatalf("%q", out)
	}
}

func TestPrCommentDeleteRefusals(t *testing.T) {
	for name, tc := range map[string]struct{ resp, want string }{
		"replies":       {cdComment(0, 2, true), "can't delete #10: it has 2 replies"},
		"one reply":     {cdComment(0, 1, true), "can't delete #10: it has 1 reply"},
		"not deletable": {cdComment(0, 0, false), "can't delete #10: you may not delete it (only its author or a repo admin can)"},
		"no version":    {`{"id":10,"permittedOperations":{"deletable":true}}`, "version"},
	} {
		t.Run(name, func(t *testing.T) {
			reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + ceCm: {{200, tc.resp}}})
			defer done()
			_, err := cdRun("P/r", "9", "10")
			if err == nil || errors.As(err, new(usageError)) || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
			if ceMethods(*reqs) != "GET" {
				t.Fatal(ceMethods(*reqs))
			}
		})
	}
}

func TestPrCommentDeleteResolvedNotRefused(t *testing.T) {
	cm := strings.Replace(cdComment(0, 0, true), `"id":10`, `"id":10,"threadResolved":true`, 1)
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + ceCm:    {{200, cm}},
		"DELETE " + ceCm: {{204, ``}},
	})
	defer done()
	if _, err := cdRun("P/r", "9", "10"); err != nil {
		t.Fatal(err)
	}
	if ceMethods(*reqs) != "GET,DELETE" {
		t.Fatal(ceMethods(*reqs))
	}
}

func TestPrCommentDeleteErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		resp  seqResp
		exact string
		as    int
	}{
		"409 stale": {seqResp{409, `{"errors":[{"message":"version mismatch","exceptionName":"com.atlassian.bitbucket.CommentOutOfDateException"}]}`},
			"comment #10 changed since it was read; run again", 409},
		"500 untouched":   {seqResp{500, `{"errors":[{"message":"boom"}]}`}, "bitbucket: HTTP 500: boom", 500},
		"403 server text": {seqResp{403, `{"errors":[{"message":"nope"}]}`}, "can't delete #10: nope", 403},
	} {
		t.Run(name, func(t *testing.T) {
			_, done := prSeqServer(t, map[string][]seqResp{
				"GET " + ceCm:    {{200, cdComment(2, 0, true)}},
				"DELETE " + ceCm: {tc.resp},
			})
			defer done()
			_, err := cdRun("P/r", "9", "10")
			if err == nil || err.Error() != tc.exact {
				t.Fatalf("%v", err)
			}
			var ae *client.Error
			if !errors.As(err, &ae) || ae.Status != tc.as {
				t.Fatalf("status %v", err)
			}
		})
	}
}

func TestPrCommentDeleteUsage(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{})
	defer done()
	for name, args := range map[string][]string{
		"bad pr id":    {"P/r", "x", "10"},
		"bad comment":  {"P/r", "9", "x"},
		"zero comment": {"P/r", "9", "0"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := cdRun(args...); !errors.As(err, new(usageError)) {
				t.Fatalf("%v", err)
			}
		})
	}
	var err error
	capture(func() { err = run([]string{"pr", "comment", "P/r", "9", "delete"}) })
	if !errors.As(err, new(usageError)) || !strings.Contains(err.Error(), `"delete" is a subcommand and goes first`) {
		t.Fatalf("%v", err)
	}
}

func TestPrCommentDeleteHelp(t *testing.T) {
	var err error
	out := capture(func() { err = run([]string{"pr", "comment", "delete", "-h"}) })
	if err != nil && err != flag.ErrHelp {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "pr comment delete [PROJ/repo] ID COMMENT_ID") || !strings.Contains(out, "(write)") {
		t.Fatalf("%q", out)
	}
}

// roReplyDeletable is reply 11 of root 10 as the single-comment GET shows it: deletable, no replies.
func roReplyDeletable(resolved bool) string {
	return `{"id":11,"version":1,"threadResolved":` + map[bool]string{true: "true", false: "false"}[resolved] +
		`,"comments":[],"permittedOperations":{"deletable":true}}`
}

// The server answers a delete inside a resolved thread with a message-less 400 (observed on the playground).
func TestPrCommentDeleteResolved(t *testing.T) {
	html400 := seqResp{400, `<html><body>Bad Request</body></html>`}
	t.Run("diagnosis", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/comments/11":    {{200, roReplyDeletable(true)}},
			"DELETE " + roBase + "/comments/11": {html400},
			"GET " + roBase + "/activities":     {{200, cvActivities(roRootWithReply(true))}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "delete", "P/r", "9", "11", "--apply")
		want := "thread #10 is resolved; reopen it with bbs pr thread reopen or pass --reopen"
		if err == nil || err.Error() != want || errors.As(err, new(usageError)) || !errors.As(err, new(*client.Error)) {
			t.Fatal(err)
		}
		if got := roSeq(*reqs); got != "GET /comments/11, DELETE /comments/11, GET /comments/11, GET /activities" {
			t.Fatal(got)
		}
	})
	t.Run("open thread keeps the original error", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/comments/11":    {{200, roReplyDeletable(false)}},
			"DELETE " + roBase + "/comments/11": {html400},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "delete", "P/r", "9", "11", "--apply")
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "resolved") {
			t.Fatal(err)
		}
	})
	routes := func(del seqResp) map[string][]seqResp {
		return map[string][]seqResp{
			"GET " + roBase + "/comments/11":    {{200, roReplyDeletable(true)}},
			"GET " + roBase + "/comments/10":    {{200, roComment(10, 3, false)}},
			"GET " + roBase + "/activities":     {{200, cvActivities(roRootWithReply(true))}},
			"PUT " + roBase + "/comments/10":    {{200, `{"id":10}`}},
			"DELETE " + roBase + "/comments/11": {del},
		}
	}
	t.Run("reopen sequence", func(t *testing.T) {
		reqs, done := prSeqServer(t, routes(seqResp{204, ``}))
		defer done()
		out, errOut, err := roRun("pr", "comment", "delete", "P/r", "9", "11", "--reopen", "--apply")
		if err != nil {
			t.Fatal(err)
		}
		if out != "reopened #10\nresolved #10\ndeleted #11\n" || errOut != "" {
			t.Fatalf("%q / %q", out, errOut)
		}
		// the root is looked up once to plan the steps and once by withThreadOpen
		want := "GET /comments/11, GET /activities, GET /activities, PUT /comments/10, DELETE /comments/11, GET /comments/10, PUT /comments/10"
		if got := roSeq(*reqs); got != want {
			t.Fatal(got)
		}
		puts := roPuts(*reqs)
		if b := roBody(t, puts[0]); len(b) != 2 || b["version"] != float64(3) || b["threadResolved"] != false {
			t.Fatal(puts[0].body)
		}
		if b := roBody(t, puts[1]); len(b) != 2 || b["version"] != float64(3) || b["threadResolved"] != true {
			t.Fatal(puts[1].body)
		}
		if del := find(*reqs, "DELETE", roBase+"/comments/11"); del.query != "version=1" {
			t.Fatal(del.query)
		}
	})
	t.Run("delete fails, the thread is resolved again", func(t *testing.T) {
		reqs, done := prSeqServer(t, routes(seqResp{500, `{"errors":[{"message":"boom"}]}`}))
		defer done()
		out, _, err := roRun("pr", "comment", "delete", "P/r", "9", "11", "--reopen", "--apply")
		if err == nil || !strings.Contains(err.Error(), "boom") || strings.Contains(out, "deleted") {
			t.Fatal(out, err)
		}
		if n := len(roPuts(*reqs)); n != 2 {
			t.Fatalf("%d PUTs", n)
		}
	})
	t.Run("open thread sends only the delete", func(t *testing.T) {
		r := routes(seqResp{204, ``})
		r["GET "+roBase+"/comments/11"] = []seqResp{{200, roReplyDeletable(false)}}
		reqs, done := prSeqServer(t, r)
		defer done()
		out, _, err := roRun("pr", "comment", "delete", "P/r", "9", "11", "--reopen", "--apply")
		if err != nil || out != "deleted #11\n" || len(roPuts(*reqs)) != 0 {
			t.Fatal(out, err, roSeq(*reqs))
		}
	})
	t.Run("dry run is one line", func(t *testing.T) {
		reqs, done := prSeqServer(t, routes(seqResp{204, ``}))
		defer done()
		out, _, err := roRun("pr", "comment", "delete", "P/r", "9", "11", "--reopen")
		if err != nil || out != "would reopen #10, delete #11 on #9, resolve #10 again (add --apply)\n" {
			t.Fatalf("%q %v", out, err)
		}
		if len(roPuts(*reqs)) != 0 || find(*reqs, "DELETE", roBase+"/comments/11") != nil {
			t.Fatal(roSeq(*reqs))
		}
	})
}
