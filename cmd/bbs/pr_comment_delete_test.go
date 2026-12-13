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
