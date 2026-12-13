package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type prReq struct{ method, path, query, body string }

// prServer serves canned JSON by "METHOD path" and records every request.
func prServer(t *testing.T, routes map[string]string) (*[]prReq, func()) {
	t.Helper()
	noGitRepo(t)
	var reqs []prReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reqs = append(reqs, prReq{r.Method, r.URL.Path, r.URL.RawQuery, string(b)})
		if r.URL.Path == "/rest/api/1.0/application-properties" {
			w.Header().Set("X-AUSERNAME", "alice.example")
			w.Write([]byte(`{}`))
			return
		}
		if body, ok := routes[r.Method+" "+r.URL.Path]; ok {
			if strings.HasPrefix(body, "text:") {
				w.Header().Set("Content-Type", "text/plain")
				body = body[5:]
			}
			w.Write([]byte(body))
			return
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"errors":[{"message":"no route"}]}`))
	}))
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
	return &reqs, srv.Close
}

const prPath = "/rest/api/1.0/projects/P/repos/r/pull-requests"

func find(reqs []prReq, method, path string) *prReq {
	for i := range reqs {
		if reqs[i].method == method && reqs[i].path == path {
			return &reqs[i]
		}
	}
	return nil
}

func TestPrRewriteAndStat(t *testing.T) {
	d := "diff --git src://a.txt dst://a.txt\nindex 1..2 100644\n--- src://a.txt\n+++ dst://a.txt\n@@ -1,2 +1,2 @@\n-old\n+new\n ctx\n--- not a header\ndiff --git src://b dst://b2\n--- /dev/null\n+++ dst://b2\n@@ -0,0 +1 @@\n+x\n"
	out := prRewriteDiff(d)
	if !strings.Contains(out, "diff --git a/a.txt b/a.txt\n") || !strings.Contains(out, "--- a/a.txt\n+++ b/a.txt\n") || !strings.Contains(out, "--- /dev/null\n+++ b/b2") {
		t.Fatal(out)
	}
	if strings.Contains(out, "src://") || strings.Contains(out, "dst://") {
		t.Fatal(out)
	}
	want := "+1 -2 a.txt\n+1 -0 b2\n2 files, +2 -2\n"
	if got := prDiffStat(out); got != want {
		t.Fatalf("%q", got)
	}
}

func TestPrListRepoAndDashboard(t *testing.T) {
	item := `{"id":7,"title":"T","state":"OPEN","draft":true,"updatedDate":1781280768647,"author":{"user":{"name":"al"}},
	"fromRef":{"displayId":"f"},"toRef":{"displayId":"main","repository":{"slug":"r","project":{"key":"P"}}},
	"reviewers":[{"user":{"name":"a"},"status":"APPROVED"},{"user":{"name":"b"},"status":"NEEDS_WORK"},{"user":{"name":"c"},"status":"UNAPPROVED"}]}`
	// list items carry properties by default (10.2); isQueued marks a PR waiting in the merge queue
	queued := `{"id":8,"title":"Q","state":"OPEN","draft":false,"properties":{"isQueued":true},"fromRef":{"displayId":"g"},"toRef":{"displayId":"main"}}`
	both := `{"id":10,"title":"QD","state":"OPEN","draft":true,"properties":{"isQueued":true},"fromRef":{"displayId":"h"},"toRef":{"displayId":"main"}}`
	notQueued := `{"id":11,"title":"N","state":"OPEN","draft":false,"properties":{"isQueued":false},"fromRef":{"displayId":"i"},"toRef":{"displayId":"main"}}`
	page := `{"values":[` + queued + `,` + both + `,` + notQueued + `,` + item + `],"isLastPage":true}`
	reqs, done := prServer(t, map[string]string{"GET " + prPath: page, "GET /rest/api/1.0/dashboard/pull-requests": page})
	defer done()
	out := capture(func() {
		if err := prList([]string{"P/r", "--state", "all", "--author", "al", "--at", "main"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "7\tal\tOPEN\tf>main\t1/3ok,1nw\t") || !strings.HasSuffix(out, "\t[draft] T\n") {
		t.Fatalf("%q", out)
	}
	for _, w := range []string{"\t[queued] Q\n", "\t[queued] [draft] QD\n", "\tN\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("list lacks %q: %q", w, out)
		}
	}
	if strings.Contains(out, "[queued] N") || strings.Contains(out, "[queued] T") {
		t.Errorf("queued marker on a PR that is not queued: %q", out)
	}
	q := (*reqs)[len(*reqs)-1].query
	for _, w := range []string{"state=ALL", "username.1=al", "role.1=AUTHOR", "at=refs%2Fheads%2Fmain"} {
		if !strings.Contains(q, w) {
			t.Errorf("query %q lacks %s", q, w)
		}
	}
	out = capture(func() {
		if err := prList([]string{"--role", "reviewer"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.HasPrefix(out, "ID\tREPO\tAUTHOR\tFROM>TO") || !strings.Contains(out, "7\tP/r\tal\tf>main") {
		t.Fatalf("%q", out)
	}
	if q := (*reqs)[len(*reqs)-1].query; !strings.Contains(q, "role=REVIEWER") || !strings.Contains(q, "state=OPEN") {
		t.Fatal(q)
	}
	if err := prList([]string{"P/r", "--role", "author"}); err == nil {
		t.Fatal("repo+role must be rejected")
	}
}

func TestPrViewAndComments(t *testing.T) {
	pr := `{"id":9,"version":3,"title":"Ti","state":"OPEN","draft":false,"description":"line1\nline2","createdDate":1781280768647,"updatedDate":1781280768647,
	"author":{"user":{"name":"me"}},"fromRef":{"displayId":"f"},"toRef":{"displayId":"main"},
	"reviewers":[{"user":{"name":"x"},"status":"APPROVED"}]}`
	acts := `{"isLastPage":true,"values":[
	{"action":"COMMENTED","commentAction":"DELETED","createdDate":1781280769000,"comment":{"id":3,"text":"gone","createdDate":1781280768000,"author":{"name":"x"}}},
	{"action":"APPROVED","createdDate":1781280768999,"user":{"name":"x"}},
	{"action":"COMMENTED","commentAction":"ADDED","createdDate":1781280768500,"comment":{"id":2,"text":"reply","createdDate":1781280768500,"author":{"name":"me"}}},
	{"action":"COMMENTED","commentAction":"ADDED","createdDate":1781280768100,"comment":{"id":1,"text":"first\nsecond","severity":"BLOCKER","state":"OPEN","createdDate":1781280768100,"author":{"name":"x"},
	  "anchor":{"path":"a/b.go","line":12},"comments":[{"id":2,"text":"reply","createdDate":1781280768500,"author":{"name":"me"}}]}},
	{"action":"COMMENTED","commentAction":"ADDED","createdDate":1781280768000,"comment":{"id":3,"text":"gone","createdDate":1781280768000,"author":{"name":"x"}}}
	]}`
	_, done := prServer(t, map[string]string{
		"GET " + prPath + "/9":            pr,
		"GET " + prPath + "/9/merge":      `{"canMerge":false,"conflicted":true,"vetoes":[{"summaryMessage":"needs build"}]}`,
		"GET " + prPath + "/9/activities": acts,
	})
	defer done()
	out := capture(func() {
		if err := prView([]string{"P/r", "9"}); err != nil {
			t.Fatal(err)
		}
	})
	for _, w := range []string{"pr: 9\n", "reviewers: x:APPROVED\n", "merge: blocked conflicted: needs build\n", "\n\nline1\nline2\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("view lacks %q in %q", w, out)
		}
	}
	out = capture(func() {
		if err := prComments([]string{"P/r", "#9"}); err != nil {
			t.Fatal(err)
		}
	})
	want := "#1 x 2026-06-12 a/b.go:12 TASK OPEN: first\n  second\n  #2 me 2026-06-12: reply\n"
	if out != want {
		t.Fatalf("\n got %q\nwant %q", out, want)
	}
	out = capture(func() { prComments([]string{"P/r", "9", "--all"}) })
	if !strings.Contains(out, "- 2026-06-12 APPROVED x\n") || strings.Count(out, "#2 ") != 1 {
		t.Fatalf("%q", out)
	}
}

func TestPrDiffPath(t *testing.T) {
	one := "diff --git src://src/a b.go dst://src/a b.go\n--- src://src/a b.go\n+++ dst://src/a b.go\n@@ -1 +1 @@\n-c\n+d\n"
	reqs, done := prServer(t, map[string]string{
		"GET " + prPath + "/9.diff":            "text:diff --git src://x dst://x\n",
		"GET " + prPath + "/9/diff/src/a b.go": "text:" + one,
	})
	defer done()
	out := capture(func() {
		if err := prDiff([]string{"P/r", "9", "--path", "src/a b.go", "--context", "1"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.HasPrefix(out, "diff --git a/src/a b.go b/src/a b.go\n--- a/src/a b.go\n+++ b/src/a b.go\n") {
		t.Fatalf("%q", out)
	}
	if r := (*reqs)[len(*reqs)-1]; r.query != "contextLines=1" || !strings.HasSuffix(r.path, "/9/diff/src/a b.go") {
		t.Fatal(r)
	}
	if out := capture(func() { prDiff([]string{"P/r", "9"}) }); !strings.HasPrefix(out, "diff --git a/x b/x\n") {
		t.Fatalf("%q", out)
	}
}

func TestPrChangesCommits(t *testing.T) {
	_, done := prServer(t, map[string]string{
		"GET " + prPath + "/9/changes": `{"isLastPage":true,"values":[{"type":"MODIFY","path":{"toString":"a"}},{"type":"MOVE","path":{"toString":"b"},"srcPath":{"toString":"c"}}]}`,
		"GET " + prPath + "/9/commits": `{"isLastPage":true,"values":[{"id":"0123456789abcdef","authorTimestamp":1781280768647,"author":{"name":"me"},"message":"hi\nbody"}]}`,
	})
	defer done()
	if out := capture(func() { prChanges([]string{"P/r", "9"}) }); out != "MODIFY a\nMOVE b (from c)\n" {
		t.Fatalf("%q", out)
	}
	if out := capture(func() { prCommits([]string{"P/r", "9"}) }); !strings.Contains(out, "0123456789a\t2026-06-12\tme\thi\n") {
		t.Fatalf("%q", out)
	}
}

func prBody(t *testing.T, r *prReq) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.body), &m); err != nil {
		t.Fatal(r.body, err)
	}
	return m
}

func TestPrCreate(t *testing.T) {
	reqs, done := prServer(t, map[string]string{
		"GET /rest/api/1.0/projects/P/repos/r/default-branch": `{"id":"refs/heads/develop"}`,
		"POST " + prPath: `{"id":12,"links":{"self":[{"href":"https://h/pull-requests/12"}]}}`,
	})
	defer done()
	out := capture(func() {
		if err := prCreate([]string{"P/r", "--from", "feature/x", "--title", "T", "--reviewer", "a", "--reviewer", "b", "--draft", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if out != "created #12 https://h/pull-requests/12\n" {
		t.Fatalf("%q", out)
	}
	b := prBody(t, find(*reqs, "POST", prPath))
	if b["fromRef"].(map[string]any)["id"] != "refs/heads/feature/x" || b["toRef"].(map[string]any)["id"] != "refs/heads/develop" ||
		b["draft"] != true || len(b["reviewers"].([]any)) != 2 || b["title"] != "T" {
		t.Fatal(b)
	}
	if err := prCreate([]string{"P/r", "--title", "T", "--apply"}); err == nil {
		t.Fatal("--from required")
	}
}

func TestPrComment(t *testing.T) {
	reqs, done := prServer(t, map[string]string{"POST " + prPath + "/9/comments": `{"id":345}`})
	defer done()
	out := capture(func() {
		if err := prComment([]string{"P/r", "9", "--body", "x", "--file", "a.go", "--line", "5", "--line-type", "removed", "--reply", "7", "--task", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if out != "commented #345\n" {
		t.Fatalf("%q", out)
	}
	b := prBody(t, find(*reqs, "POST", prPath+"/9/comments"))
	an := b["anchor"].(map[string]any)
	if b["severity"] != "BLOCKER" || b["parent"].(map[string]any)["id"] != float64(7) || an["lineType"] != "REMOVED" || an["fileType"] != "FROM" || an["line"] != float64(5) {
		t.Fatal(b)
	}
	if err := prComment([]string{"P/r", "9", "--body", "x", "--file", "a.go", "--apply"}); err == nil {
		t.Fatal("--file needs --line")
	}
}

func TestPrReviewMergeDecline(t *testing.T) {
	reqs, done := prServer(t, map[string]string{
		"GET /rest/api/1.0/users":                       `{"isLastPage":true,"values":[{"name":"alice.example","slug":"alice.example"}]}`,
		"PUT " + prPath + "/9/participants/alice.example": `{"status":"NEEDS_WORK"}`,
		"GET " + prPath + "/9":                          `{"id":9,"version":4}`,
		"POST " + prPath + "/9/merge":                   `{"state":"MERGED"}`,
		"POST " + prPath + "/9/decline":                 `{"state":"DECLINED"}`,
	})
	defer done()
	if out := capture(func() {
		if err := prReview("needs-work", "NEEDS_WORK", "needs-work", []string{"P/r", "9", "--apply"}); err != nil {
			t.Fatal(err)
		}
	}); out != "needs-work #9\n" {
		t.Fatalf("%q", out)
	}
	if b := prBody(t, find(*reqs, "PUT", prPath+"/9/participants/alice.example")); b["status"] != "NEEDS_WORK" || b["approved"] != false {
		t.Fatal(b)
	}
	if out := capture(func() {
		if err := prMerge([]string{"P/r", "9", "--strategy", "squash", "--message", "m", "--apply"}); err != nil {
			t.Fatal(err)
		}
	}); out != "merged #9\n" {
		t.Fatalf("%q", out)
	}
	m := find(*reqs, "POST", prPath+"/9/merge")
	if m.query != "version=4" || prBody(t, m)["strategyId"] != "squash" || prBody(t, m)["message"] != "m" {
		t.Fatal(m)
	}
	if out := capture(func() { prDecline([]string{"P/r", "9", "--apply"}) }); out != "declined #9\n" {
		t.Fatalf("%q", out)
	}
	if d := find(*reqs, "POST", prPath+"/9/decline"); d.query != "version=4" {
		t.Fatal(d)
	}
}

func TestPrCommentsActivityAnchor(t *testing.T) {
	acts := `{"isLastPage":true,"values":[
	{"action":"COMMENTED","commentAction":"EDITED","createdDate":2,"comment":{"id":1,"text":"edited  \nmore","createdDate":1,"threadResolved":true,"author":{"name":"x"}}},
	{"action":"COMMENTED","commentAction":"ADDED","createdDate":1,"commentAnchor":{"path":"s/A.java","line":7,"fileType":"FROM","orphaned":true},"comment":{"id":1,"text":"orig","createdDate":1,"author":{"name":"x"}}}
	]}`
	_, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": acts})
	defer done()
	out := capture(func() {
		if err := prComments([]string{"P/r", "9"}); err != nil {
			t.Fatal(err)
		}
	})
	want := "#1 x " + day(1) + " s/A.java:7 (old) (outdated) [resolved]: edited\n  more\n"
	if out != want {
		t.Fatalf("\n got %q\nwant %q", out, want)
	}
}

func TestHelpFlags(t *testing.T) {
	for _, a := range [][]string{{"pr", "--help"}, {"pr", "-h"}, {"help", "pr"}, {"pr", "diff", "-h"}, {"search", "-h"}} {
		var err error
		out := capture(func() { err = run(a) })
		if err != nil && err != flag.ErrHelp {
			t.Errorf("%v: %v", a, err)
		}
		if out == "" {
			t.Errorf("%v: %q", a, out)
		}
		if strings.Contains(out, "unknown") || strings.Contains(out, "Commands:") {
			t.Errorf("%v dumped full usage: %q", a, out)
		}
	}
	out := capture(func() { run([]string{"search", "-h"}) })
	if !strings.Contains(out, "--limit") || !strings.Contains(out, "files") {
		t.Errorf("%q", out)
	}
}

// Single-letter flags are listed with one dash, as the usage lines write them.
func TestHelpShortFlagsOneDash(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		want, deny []string
	}{
		{[]string{"file", "cat", "-h"}, []string{"\n  -n  ", "\n  --lines  "}, []string{"--n "}},
		{[]string{"file", "ls", "-h"}, []string{"\n  -r  ", "\n  -l  ", "\n  --at  "}, []string{"--r ", "--l "}},
	} {
		out := capture(func() { run(tc.args) })
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v: missing %q in %q", tc.args, w, out)
			}
		}
		for _, d := range tc.deny {
			if strings.Contains(out, d) {
				t.Errorf("%v: unexpected %q in %q", tc.args, d, out)
			}
		}
	}
}

// The top-level footer names every list whose --limit default isn't 25.
func TestUsageFooterLimitExceptions(t *testing.T) {
	u := buildUsage()
	for _, w := range []string{"file ls default to all", "file ls --recursive to 1000", "file find to 200", "0 = the server's default"} {
		if !strings.Contains(u, w) {
			t.Errorf("footer lacks %q", w)
		}
	}
}

func TestPrDiffEmptyPathHint(t *testing.T) {
	_, done := prServer(t, map[string]string{
		"GET " + prPath + "/9.diff":           "text:",
		"GET " + prPath + "/9/diff/.lsp.json": "text:",
	})
	defer done()
	out := capture(func() { prDiff([]string{"P/r", "9", "--path", ".lsp.json"}) })
	if out != "(no diff for .lsp.json; paths are repo-relative, see 'bbs pr changes')\n" {
		t.Fatalf("%q", out)
	}
	if out, se := captureBoth(func() { prDiff([]string{"P/r", "9"}) }); out != "" || se != "no results\n" {
		t.Fatalf("%q %q", out, se)
	}
}

func TestUnknownCommandOneLine(t *testing.T) {
	err := run([]string{"nosuch"})
	if err == nil || err.Error() != `unknown command "nosuch" (run 'bbs --help')` || !errors.As(err, new(unknownError)) {
		t.Fatalf("%v", err)
	}
	err = prMain([]string{"x"})
	if !errors.As(err, new(unknownError)) || !strings.HasPrefix(err.Error(), `unknown subcommand "x" for pr (approve|`) {
		t.Fatalf("%v", err)
	}
}

// stdinFrom swaps os.Stdin for a pipe that yields s, and restores it on cleanup.
func stdinFrom(t *testing.T, s string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(s)
	w.Close()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
}

func TestReadBody(t *testing.T) {
	special := "`code` $HOME \"q\" 'q' <x> \\n"
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := []struct {
		name         string
		inline, file string // file is a content string, written to disk; "-" = stdin; "<missing>" = no such file
		stdin        string
		required     bool
		want         string
		usage, fail  bool // usage = exit 2, fail = exit 1
	}{
		{name: "inline unchanged", inline: special + "\n", required: true, want: special + "\n"},
		{name: "file special chars", file: special, required: true, want: special},
		{name: "file strips one LF", file: "a\n", required: true, want: "a"},
		{name: "file strips one CRLF", file: "a\r\n", required: true, want: "a"},
		{name: "file keeps the second LF", file: "a\n\n", required: true, want: "a\n"},
		{name: "file keeps the second CRLF", file: "a\r\n\r\n", required: true, want: "a\r\n"},
		{name: "file keeps a lone CR", file: "a\r", required: true, want: "a\r"},
		{name: "file keeps spaces", file: "  a  \n", required: true, want: "  a  "},
		{name: "stdin", file: "-", stdin: special + "\n", required: true, want: special},
		{name: "both", inline: "a", file: "b", required: true, usage: true},
		{name: "neither required", required: true, usage: true},
		{name: "neither optional", want: ""},
		{name: "empty file", file: "", required: true, usage: true}, // replaced below by an empty file
		{name: "newline-only file", file: "\n", required: true, usage: true},
		{name: "empty stdin", file: "-", stdin: "", required: true, usage: true},
		{name: "missing file", file: "<missing>", required: true, fail: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := tc.file
			switch {
			case tc.name == "empty file":
				file = write("empty", "")
			case file == "<missing>":
				file = filepath.Join(dir, "nope")
			case file == "-":
				stdinFrom(t, tc.stdin)
			case file != "":
				file = write("body", tc.file)
			}
			need := ""
			if tc.required {
				need = "pr x"
			}
			got, err := readBody(tc.inline, file, "--body", "--body-file", need)
			var ue usageError
			switch {
			case tc.usage:
				if !errors.As(err, &ue) {
					t.Fatalf("want usage error, got %q, %v", got, err)
				}
			case tc.fail:
				if err == nil || errors.As(err, &ue) {
					t.Fatalf("want plain error, got %q, %v", got, err)
				}
			case err != nil || got != tc.want:
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestPrBodyFiles(t *testing.T) {
	reqs, done := prServer(t, map[string]string{
		"GET /rest/api/1.0/projects/P/repos/r/default-branch": `{"id":"refs/heads/develop"}`,
		"POST " + prPath:                 `{"id":12}`,
		"POST " + prPath + "/9/comments": `{"id":345}`,
	})
	defer done()
	special := "see `x` $HOME \"q\" <x>\nsecond line"
	dir := t.TempDir()
	f := filepath.Join(dir, "b.md")
	if err := os.WriteFile(f, []byte(special+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prComment([]string{"P/r", "9", "--body-file", f, "--apply"}); err != nil {
		t.Fatal(err)
	}
	if b := prBody(t, find(*reqs, "POST", prPath+"/9/comments")); b["text"] != special {
		t.Fatal(b)
	}
	if err := prCreate([]string{"P/r", "--from", "x", "--title", "T", "--description-file", f, "--apply"}); err != nil {
		t.Fatal(err)
	}
	if b := prBody(t, find(*reqs, "POST", prPath)); b["description"] != special {
		t.Fatal(b)
	}
	// --body-file - reads stdin.
	stdinFrom(t, "from stdin\n")
	if err := prComment([]string{"P/r", "9", "--body-file", "-", "--apply"}); err != nil {
		t.Fatal(err)
	}
	// Usage errors name the flags.
	err := prComment([]string{"P/r", "9", "--apply"})
	if !errors.As(err, new(usageError)) || err.Error() != "pr comment needs --body or --body-file" {
		t.Fatal(err)
	}
	if err := prComment([]string{"P/r", "9", "--body", "a", "--body-file", f, "--apply"}); !errors.As(err, new(usageError)) {
		t.Fatal(err)
	}
	if err := prCreate([]string{"P/r", "--from", "x", "--title", "T", "--description", "a", "--description-file", f, "--apply"}); !errors.As(err, new(usageError)) {
		t.Fatal(err)
	}
}

// seqResp is one canned response of prSeqServer.
type seqResp struct {
	status int
	body   string
}

// prSeqServer is prServer for stateful sequences. routes maps "METHOD path" to a
// FIFO of responses; the last entry repeats once the queue is used up. Requests
// are recorded in order (method, path, query, body) behind a mutex; read the
// returned slice after the command returned. Unrouted requests are 404 JSON.
// It sets BITBUCKET_URL, BITBUCKET_TOKEN and a temporary BITBUCKET_CONFIG.
func prSeqServer(t *testing.T, routes map[string][]seqResp) (*[]prReq, func()) {
	t.Helper()
	noGitRepo(t)
	var mu sync.Mutex
	var reqs []prReq
	next := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		reqs = append(reqs, prReq{r.Method, r.URL.Path, r.URL.RawQuery, string(b)})
		if r.URL.Path == "/rest/api/1.0/application-properties" {
			w.Header().Set("X-AUSERNAME", "alice.example")
			w.Write([]byte(`{}`))
			return
		}
		key := r.Method + " " + r.URL.Path
		seq := routes[key]
		if len(seq) == 0 {
			w.WriteHeader(404)
			w.Write([]byte(`{"errors":[{"message":"no route"}]}`))
			return
		}
		i := next[key]
		if i >= len(seq) {
			i = len(seq) - 1
		} else {
			next[key]++
		}
		if seq[i].status != 0 {
			w.WriteHeader(seq[i].status)
		}
		w.Write([]byte(seq[i].body))
	}))
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
	return &reqs, srv.Close
}

// Shapes measured live on 10.2.9 (diff-stats-summary is an empty schema in the spec).
const summaryBody = `{"filesChanged":6,"totalDeletions":19,"totalInsertions":72}`

func TestPrDiffShortstat(t *testing.T) {
	routes := map[string]string{
		"GET " + prPath + "/9/diff-stats-summary":            summaryBody,
		"GET " + prPath + "/9/diff-stats-summary/dir/a b.md": `{"filesChanged":1,"totalDeletions":5,"totalInsertions":10}`,
		"GET " + prPath + "/8/diff-stats-summary":            `{"filesChanged":0,"totalDeletions":0,"totalInsertions":0}`,
	}
	cases := []struct {
		name    string
		args    []string
		out     string
		errOut  string
		usage   bool
		wantReq string
	}{
		{"plain", []string{"pr", "diff", "P/r", "9", "--shortstat"}, "6 files, +72 -19\n", "", false, "/9/diff-stats-summary"},
		{"path", []string{"pr", "diff", "P/r", "9", "--shortstat", "--path", "dir/a b.md"}, "1 files, +10 -5\n", "", false, "/9/diff-stats-summary/dir/a b.md"},
		{"json", []string{"pr", "diff", "P/r", "9", "--shortstat", "--json"}, `{"files":6,"added":72,"deleted":19}` + "\n", "", false, ""},
		{"raw", []string{"pr", "diff", "P/r", "9", "--shortstat", "--raw"}, summaryBody + "\n", "", false, ""},
		{"zero", []string{"pr", "diff", "P/r", "8", "--shortstat"}, "", "no results\n", false, ""},
		{"zero json", []string{"pr", "diff", "P/r", "8", "--shortstat", "--json"}, `{"files":0,"added":0,"deleted":0}` + "\n", "", false, ""},
		{"with stat", []string{"pr", "diff", "P/r", "9", "--shortstat", "--stat"}, "", "", true, ""},
		{"with context", []string{"pr", "diff", "P/r", "9", "--shortstat", "--context", "1"}, "", "", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs, done := prServer(t, routes)
			defer done()
			out, errOut, err := runBoth(tc.args...)
			if tc.usage {
				if !isUsage(err) || len(*reqs) != 0 {
					t.Fatalf("want usage error before any request: %v %v", err, *reqs)
				}
				return
			}
			if err != nil || out != tc.out || errOut != tc.errOut {
				t.Fatalf("%q %q %v", out, errOut, err)
			}
			if tc.wantReq != "" {
				if r := (*reqs)[len(*reqs)-1]; r.path != prPath+tc.wantReq || r.query != "" {
					t.Fatal(r)
				}
			}
		})
	}
}

// Multi-line anchors are built from the 10.2 spec and the playground (no live data on the ACME server): **assumed, not
// verified live**. line/lineType are the LAST line of the range; multilineMarker{startLine,startLineType} is the first.
func TestPrCommentsMultiline(t *testing.T) {
	cases := []struct{ name, anchor, loc string }{
		{"single line", `{"path":"a.go","line":12,"lineType":"ADDED","fileType":"TO"}`, "a.go:12"},
		{"range added", `{"path":"a.go","line":15,"lineType":"ADDED","fileType":"TO","multilineMarker":{"startLine":10,"startLineType":"ADDED"},"multilineSpan":{"dstSpanStart":10,"dstSpanEnd":15}}`, "a.go:10-15"},
		{"range removed", `{"path":"a.go","line":15,"lineType":"REMOVED","fileType":"FROM","multilineMarker":{"startLine":10,"startLineType":"REMOVED"},"multilineSpan":{"srcSpanStart":10,"srcSpanEnd":15}}`, "a.go:10-15 (old)"},
		{"range context", `{"path":"a.go","line":15,"lineType":"CONTEXT","fileType":"TO","multilineMarker":{"startLine":10,"startLineType":"CONTEXT"}}`, "a.go:10-15"},
		{"mixed removed to added", `{"path":"a.go","line":15,"lineType":"ADDED","fileType":"TO","multilineMarker":{"startLine":12,"startLineType":"REMOVED"},"multilineSpan":{"srcSpanStart":12,"srcSpanEnd":14,"dstSpanStart":10,"dstSpanEnd":15}}`, "a.go:12(old)-15"},
		{"mixed added to removed", `{"path":"a.go","line":9,"lineType":"REMOVED","fileType":"FROM","multilineMarker":{"startLine":12,"startLineType":"ADDED"}}`, "a.go:12-9(old)"},
		{"orphaned range", `{"path":"a.go","line":15,"lineType":"ADDED","fileType":"TO","orphaned":true,"multilineMarker":{"startLine":10,"startLineType":"ADDED"}}`, "a.go:10-15 (outdated)"},
		{"start equals end", `{"path":"a.go","line":15,"lineType":"ADDED","fileType":"TO","multilineMarker":{"startLine":15,"startLineType":"ADDED"}}`, "a.go:15"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acts := `{"isLastPage":true,"values":[{"action":"COMMENTED","commentAction":"ADDED","createdDate":1,"commentAnchor":` + tc.anchor +
				`,"comment":{"id":1,"text":"hi","createdDate":1,"author":{"name":"x"}}}]}`
			_, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": acts})
			defer done()
			out := capture(func() {
				if err := prComments([]string{"P/r", "9"}); err != nil {
					t.Fatal(err)
				}
			})
			if want := "#1 x " + day(1) + " " + tc.loc + ": hi\n"; out != want {
				t.Fatalf("\n got %q\nwant %q", out, want)
			}
		})
	}
}

// Reactions are properties.reactions[] of {emoticon:{shortcut,url}, users:[...]} (measured live, ACME #4711).
const reactionsProps = `"properties":{"reactions":[` +
	`{"emoticon":{"shortcut":"thumbsup","url":"https://x/u.png"},"users":[{"name":"a"},{"name":"b"}]},` +
	`{"emoticon":{"shortcut":"heart","url":"https://x/h.png"},"users":[{"name":"c"}]}]}`

func TestPrCommentsReactions(t *testing.T) {
	acts := `{"isLastPage":true,"values":[{"action":"COMMENTED","commentAction":"ADDED","createdDate":1,"comment":{"id":1,"text":"hi","createdDate":1,"author":{"name":"x"},` + reactionsProps + `,
	"comments":[{"id":2,"text":"re","createdDate":1,"author":{"name":"y"},"properties":{"reactions":[]}},
	{"id":3,"text":"ok","createdDate":1,"author":{"name":"z"},"properties":{"reactions":[{"emoticon":{"shortcut":"tada"},"users":[{"name":"a"}]}]}}]}}]}`
	_, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": acts})
	defer done()
	out := capture(func() {
		if err := prComments([]string{"P/r", "9"}); err != nil {
			t.Fatal(err)
		}
	})
	d := day(1)
	want := "#1 x " + d + " [thumbsup 2, heart 1]: hi\n  #2 y " + d + ": re\n  #3 z " + d + " [tada 1]: ok\n"
	if out != want {
		t.Fatalf("\n got %q\nwant %q", out, want)
	}
}

// Shapes from the playground (~alice.example/bbs-playground, 10.2.9): the server needs
// multilineMarker AND multilineSpan; line/lineType stay the last line of the range.
func TestPrCommentMultilineBody(t *testing.T) {
	cases := []struct {
		name string
		args []string
		an   map[string]any
	}{
		{"added", []string{"--line", "10-15"},
			map[string]any{"path": "a.go", "line": 15.0, "lineType": "ADDED", "fileType": "TO", "diffType": "EFFECTIVE",
				"multilineMarker": map[string]any{"startLine": 10.0, "startLineType": "ADDED"},
				"multilineSpan":   map[string]any{"dstSpanStart": 10.0, "dstSpanEnd": 15.0}}},
		{"context", []string{"--line", "3-4", "--line-type", "context"},
			map[string]any{"path": "a.go", "line": 4.0, "lineType": "CONTEXT", "fileType": "TO", "diffType": "EFFECTIVE",
				"multilineMarker": map[string]any{"startLine": 3.0, "startLineType": "CONTEXT"},
				"multilineSpan":   map[string]any{"dstSpanStart": 3.0, "dstSpanEnd": 4.0}}},
		{"removed", []string{"--line", "10-15", "--line-type", "REMOVED"},
			map[string]any{"path": "a.go", "line": 15.0, "lineType": "REMOVED", "fileType": "FROM", "diffType": "EFFECTIVE",
				"multilineMarker": map[string]any{"startLine": 10.0, "startLineType": "REMOVED"},
				"multilineSpan":   map[string]any{"srcSpanStart": 10.0, "srcSpanEnd": 15.0}}},
		{"mixed", []string{"--line", "10-12", "--start-line-type", "REMOVED"},
			map[string]any{"path": "a.go", "line": 12.0, "lineType": "ADDED", "fileType": "TO", "diffType": "EFFECTIVE",
				"multilineMarker": map[string]any{"startLine": 10.0, "startLineType": "REMOVED"},
				"multilineSpan":   map[string]any{"srcSpanStart": 10.0, "srcSpanEnd": 10.0, "dstSpanStart": 12.0, "dstSpanEnd": 12.0}}},
		{"single", []string{"--line", "5"},
			map[string]any{"path": "a.go", "line": 5.0, "lineType": "ADDED", "fileType": "TO", "diffType": "EFFECTIVE"}},
		{"same start and end", []string{"--line", "5-5"},
			map[string]any{"path": "a.go", "line": 5.0, "lineType": "ADDED", "fileType": "TO", "diffType": "EFFECTIVE"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs, done := prServer(t, map[string]string{"POST " + prPath + "/9/comments": `{"id":345}`})
			defer done()
			args := append([]string{"comment", "P/r", "9", "--body", "x", "--file", "a.go", "--apply"}, tc.args...)
			if out := runOut(t, "pr", args...); out != "commented #345\n" {
				t.Fatalf("%q", out)
			}
			an := prBody(t, find(*reqs, "POST", prPath+"/9/comments"))["anchor"]
			if !reflect.DeepEqual(an, tc.an) {
				t.Fatalf("anchor %v\nwant %v", an, tc.an)
			}
		})
	}
	t.Run("dry run", func(t *testing.T) {
		reqs, done := prServer(t, nil)
		defer done()
		out := runOut(t, "pr", "comment", "P/r", "9", "--body", "x", "--file", "a.go", "--line", "10-12", "--start-line-type", "REMOVED")
		if out != "would comment on #9 at a.go:10(old)-12: 1 char (add --apply)\n" || find(*reqs, "POST", prPath+"/9/comments") != nil {
			t.Fatalf("%q", out)
		}
	})
}

func TestPrCommentLineUsage(t *testing.T) {
	for _, args := range [][]string{
		{"--file", "a.go", "--line", "15-10"},
		{"--file", "a.go", "--line", "a-b"},
		{"--file", "a.go", "--line", "5-"},
		{"--file", "a.go", "--line", "0-3"},
		{"--line", "10-15"},
		{"--file", "a.go", "--line", "5", "--start-line-type", "REMOVED"},
		{"--file", "a.go", "--line", "5-6", "--start-line-type", "bogus"},
	} {
		reqs, done := prServer(t, nil)
		_, _, err := runBoth(append([]string{"pr", "comment", "P/r", "9", "--body", "x", "--apply"}, args...)...)
		var ue usageError
		if !errors.As(err, &ue) || len(*reqs) != 0 {
			t.Errorf("%v: err %v, %d requests", args, err, len(*reqs))
		}
		done()
	}
}
