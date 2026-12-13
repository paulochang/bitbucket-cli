package main

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ceCm = prPath + "/9/comments/10"

// ceComment builds the GET response of a comment.
func ceComment(version int, editable, resolved bool) string {
	b, _ := json.Marshal(map[string]any{
		"id": 10, "version": version, "text": "old", "threadResolved": resolved,
		"permittedOperations": map[string]any{"editable": editable},
	})
	return string(b)
}

func ceRun(args ...string) (string, error) {
	var err error
	out := capture(func() { err = run(append(append([]string{"pr", "comment", "edit"}, args...), "--apply")) })
	return out, err
}

func ceMethods(reqs []prReq) string {
	var s []string
	for _, r := range reqs {
		if r.path != "/rest/api/1.0/application-properties" {
			s = append(s, r.method)
		}
	}
	return strings.Join(s, ",")
}

func TestPrCommentEditHappy(t *testing.T) {
	for _, v := range []int{0, 2} {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + ceCm: {{200, ceComment(v, true, false)}},
			"PUT " + ceCm: {{200, `{"id":10,"version":` + string(rune('0'+v+1)) + `}`}},
		})
		out, err := ceRun("P/r", "9", "10", "--body", `new "text" & <x>`)
		done()
		if err != nil {
			t.Fatal(err)
		}
		if want := "edited #10 (version " + string(rune('0'+v+1)) + ")\n"; out != want {
			t.Fatalf("%q want %q", out, want)
		}
		if got := ceMethods(*reqs); got != "GET,PUT" {
			t.Fatalf("order %s", got)
		}
		put := find(*reqs, "PUT", ceCm)
		var body map[string]any
		if err := json.Unmarshal([]byte(put.body), &body); err != nil {
			t.Fatal(err)
		}
		if body["text"] != `new "text" & <x>` || len(body) != 2 {
			t.Fatalf("body %s", put.body)
		}
		if !strings.Contains(put.body, `"version":`+string(rune('0'+v))) { // a JSON number, 0 included
			t.Fatalf("version in %s", put.body)
		}
	}
}

func TestPrCommentEditJSONAndBodyFile(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + ceCm: {{200, ceComment(1, true, false)}},
		"PUT " + ceCm: {{200, `{"id":10,"version":2}`}},
	})
	defer done()
	f := filepath.Join(t.TempDir(), "b.txt")
	os.WriteFile(f, []byte("from `file`\n"), 0o600)
	out, err := ceRun("P/r", "9", "10", "--body-file", f, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"version": 2`) && !strings.Contains(out, `"version":2`) {
		t.Fatalf("%q", out)
	}
	if put := find(*reqs, "PUT", ceCm); put == nil || !strings.Contains(put.body, "from `file`") || strings.Contains(put.body, `\n`) {
		t.Fatalf("%+v", put)
	}
}

func TestPrCommentEditRefusals(t *testing.T) {
	t.Run("not editable", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + ceCm: {{200, ceComment(0, false, false)}}})
		defer done()
		_, err := ceRun("P/r", "9", "10", "--body", "x")
		if err == nil || err.Error() != "can't edit #10: only its author can" || errors.As(err, new(usageError)) {
			t.Fatal(err)
		}
		if ceMethods(*reqs) != "GET" {
			t.Fatal(ceMethods(*reqs))
		}
	})
	t.Run("resolved thread", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + ceCm: {{200, ceComment(0, true, true)}}})
		defer done()
		_, err := ceRun("P/r", "9", "10", "--body", "x")
		want := "thread is resolved, so its comments can't be edited; reopen it with bbs pr thread reopen or pass --reopen"
		if err == nil || err.Error() != want {
			t.Fatal(err)
		}
		if ceMethods(*reqs) != "GET" {
			t.Fatal(ceMethods(*reqs))
		}
	})
	t.Run("no version", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + ceCm: {{200, `{"id":10,"permittedOperations":{"editable":true}}`}}})
		defer done()
		_, err := ceRun("P/r", "9", "10", "--body", "x")
		if err == nil || !strings.Contains(err.Error(), "version") {
			t.Fatal(err)
		}
		if ceMethods(*reqs) != "GET" {
			t.Fatal(ceMethods(*reqs))
		}
	})
}

func TestPrCommentEditPutErrors(t *testing.T) {
	cases := []struct {
		name  string
		resp  seqResp
		want  string // substring of the error
		not   string // must be absent
		exact string // when set, the whole error
	}{
		{name: "409 stale", resp: seqResp{409, `{"errors":[{"message":"version mismatch","exceptionName":"com.atlassian.bitbucket.CommentOutOfDateException"}]}`},
			exact: "comment #10 changed since it was read; run again"},
		{name: "409 archived by exception", resp: seqResp{409, `{"errors":[{"message":"This pull request is closed.","exceptionName":"com.atlassian.bitbucket.pull.PullRequestArchivedException"}]}`},
			exact: "bitbucket: HTTP 409: This pull request is closed."},
		{name: "409 archived by message", resp: seqResp{409, `{"errors":[{"message":"The repository is archived."}]}`},
			exact: "bitbucket: HTTP 409: The repository is archived."},
		{name: "401 permission json", resp: seqResp{401, `{"errors":[{"message":"Only the author can edit this comment.","exceptionName":"com.atlassian.bitbucket.AuthorisationException"}]}`},
			want: "can't edit #10: only its author can: Only the author can edit this comment.", not: "token rejected"},
		{name: "403 permission json", resp: seqResp{403, `{"errors":[{"message":"nope"}]}`},
			exact: "can't edit #10: only its author can: nope"},
		{name: "401 html", resp: seqResp{401, `<html><body>Unauthorized</body></html>`},
			want: "forbidden: the token for alice.example lacks permission", not: "token rejected"},
		{name: "500 untouched", resp: seqResp{500, `{"errors":[{"message":"boom"}]}`},
			exact: "bitbucket: HTTP 500: boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, done := prSeqServer(t, map[string][]seqResp{
				"GET " + ceCm: {{200, ceComment(0, true, false)}},
				"PUT " + ceCm: {tc.resp},
			})
			defer done()
			_, err := ceRun("P/r", "9", "10", "--body", "x")
			if err == nil || errors.As(err, new(usageError)) {
				t.Fatalf("%v", err)
			}
			if tc.exact != "" && err.Error() != tc.exact {
				t.Fatalf("%q", err)
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%q lacks %q", err, tc.want)
			}
			if tc.not != "" && strings.Contains(err.Error(), tc.not) {
				t.Fatalf("%q has %q", err, tc.not)
			}
		})
	}
}

func TestPrCommentEditUsage(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{})
	defer done()
	f := filepath.Join(t.TempDir(), "b.txt")
	os.WriteFile(f, []byte("x"), 0o600)
	for name, args := range map[string][]string{
		"no body":      {"P/r", "9", "10"},
		"both bodies":  {"P/r", "9", "10", "--body", "a", "--body-file", f},
		"bad pr id":    {"P/r", "x", "10", "--body", "a"},
		"bad comment":  {"P/r", "9", "x", "--body", "a"},
		"zero comment": {"P/r", "9", "0", "--body", "a"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ceRun(args...)
			if !errors.As(err, new(usageError)) {
				t.Fatalf("%v", err)
			}
		})
	}
	// a positional "edit" after flags is a hint, not a PR id
	var err error
	capture(func() { err = run([]string{"pr", "comment", "P/r", "9", "--body", "a", "edit"}) })
	if !errors.As(err, new(usageError)) || !strings.Contains(err.Error(), "subcommand") {
		t.Fatalf("%v", err)
	}
}

func TestPrCommentEditHelp(t *testing.T) {
	var err error
	out := capture(func() { err = run([]string{"pr", "comment", "edit", "-h"}) })
	if err != nil && err != flag.ErrHelp {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "pr comment edit [PROJ/repo] ID COMMENT_ID (--body B | --body-file PATH|-)") || !strings.Contains(out, "(write)") {
		t.Fatalf("%q", out)
	}
}
