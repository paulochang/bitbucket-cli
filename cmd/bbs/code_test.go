package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestRepoArgN(t *testing.T) {
	// explicit repo + a path that itself contains a slash
	p, s, rest, err := repoArgN([]string{"zeta/x", "src/main.go"}, 1)
	if err != nil || p != "zeta" || s != "x" || !reflect.DeepEqual(rest, []string{"src/main.go"}) {
		t.Fatal(p, s, rest, err)
	}
	// wrong first arg when n+1 given
	if _, _, _, err := repoArgN([]string{"README.md", "x"}, 1); err == nil {
		t.Error("README.md is not a repo spec")
	}
	// too many / too few
	if _, _, _, err := repoArgN([]string{"a/b", "c", "d"}, 1); err == nil {
		t.Error("too many")
	}
	if _, _, _, err := repoArgN([]string{"a", "b"}, 0); err == nil {
		t.Error("too many for n=0")
	}
	// n+0 infers from git: "src/main.go" must NOT be read as a repo
	_, _, rest, err = repoArgN([]string{"src/main.go"}, 1)
	if err == nil && !reflect.DeepEqual(rest, []string{"src/main.go"}) {
		t.Fatal(rest)
	}
	// unchanged legacy behaviour
	p, s, rest, err = repoArg([]string{"zeta/x", "42"})
	if err != nil || p != "zeta" || s != "x" || !reflect.DeepEqual(rest, []string{"42"}) {
		t.Fatal(p, s, rest, err)
	}
}

func TestParseLines(t *testing.T) {
	for in, want := range map[string][2]int{"2:5": {2, 5}, "3:": {3, 0}, ":4": {1, 4}, "7": {7, 7}} {
		lo, hi, err := parseLines(in)
		if err != nil || lo != want[0] || hi != want[1] {
			t.Errorf("%s -> %d %d %v", in, lo, hi, err)
		}
	}
	for _, bad := range []string{"0:3", "5:2", "a:b", "-1"} {
		if _, _, err := parseLines(bad); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
	if got := sliceLines("a\nb\nc\n", 2, 0, false); got != "b\nc\n" {
		t.Errorf("%q", got)
	}
	if got := sliceLines("a\nb\nc\n", 2, 99, true); got != "2\tb\n3\tc\n" {
		t.Errorf("%q", got)
	}
	if got := sliceLines("a\n", 5, 0, false); got != "" {
		t.Errorf("%q", got)
	}
}

func TestIsBinary(t *testing.T) {
	if isBinary("hello\n") || !isBinary("ab\x00cd") {
		t.Fatal("binary detection")
	}
	if isBinary(strings.Repeat("a", 9000) + "\x00") {
		t.Fatal("only the first 8 KB is inspected")
	}
}

func TestGlobMatcher(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"*.go", "cmd/bbs/main.go", true},
		{"*.go", "main.go.txt", false},
		{"main", "cmd/Main.go", true},
		{"cmd/*.go", "cmd/main.go", true},
		{"cmd/*.go", "cmd/bbs/main.go", false},
		{"cmd/**/*.go", "cmd/bbs/main.go", true},
		{"**/hooks/*", "a/b/hooks/x.sh", true},
		{"?.md", "a.md", true},
		{"[ab].md", "c.md", false},
	}
	for _, c := range cases {
		m, err := globMatcher(c.pat)
		if err != nil {
			t.Fatal(err)
		}
		if m(c.path) != c.want {
			t.Errorf("%q vs %q = %v", c.pat, c.path, !c.want)
		}
	}
}

func TestRenderDiff(t *testing.T) {
	in := `{"diffs":[{"source":{"toString":"src://a.txt"},"destination":{"toString":"dst://a.txt"},
	"hunks":[{"context":"func x","sourceLine":3,"sourceSpan":2,"destinationLine":3,"destinationSpan":2,
	"segments":[{"type":"CONTEXT","lines":[{"line":"keep"}]},{"type":"REMOVED","lines":[{"line":"old"}]},{"type":"ADDED","lines":[{"line":"new"}]}]}]},
	{"source":null,"destination":{"toString":"new.txt"},"hunks":[{"sourceLine":0,"sourceSpan":0,"destinationLine":1,"destinationSpan":1,"segments":[{"type":"ADDED","lines":[{"line":"x"}]}]}]}],"truncated":false}`
	var d diffResp
	if err := json.Unmarshal([]byte(in), &d); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	n := renderDiff(&sb, d)
	want := "--- a/a.txt\n+++ b/a.txt\n@@ -3,2 +3,2 @@ func x\n keep\n-old\n+new\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1,1 @@\n+x\n"
	if n != 2 || sb.String() != want {
		t.Fatalf("%d\n%q\nwant\n%q", n, sb.String(), want)
	}
}

func TestCleanHit(t *testing.T) {
	got := cleanHit("class <em>Foo</em> &lt;T&gt; = &#x27;x&#x27; &amp; &lt;em&gt;")
	if got != "class Foo <T> = 'x' & <em>" {
		t.Fatalf("%q", got)
	}
}

// fakeServer serves canned responses by URL path and records requests.
type fakeServer struct {
	mu   sync.Mutex
	reqs []string
	body []byte
}

func newFake(t *testing.T, routes map[string]string) *fakeServer {
	t.Helper()
	noGitRepo(t)
	f := &fakeServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Encode())
		if r.Method == "POST" {
			f.body, _ = readAll(r)
		}
		f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/application-properties") {
			w.Header().Set("X-AUSERNAME", "tester")
			w.Write([]byte("{}"))
			return
		}
		if b, ok := routes[r.URL.Path]; ok {
			// "text:BODY" is served only to Accept: text/plain (else 406);
			// "text:\x00JSON" is the reverse: text is 406, JSON served otherwise.
			if strings.HasPrefix(b, "text:") {
				b = b[5:]
				plain := r.Header.Get("Accept") == "text/plain"
				if strings.HasPrefix(b, "\x00") == plain {
					w.WriteHeader(406)
					return
				}
				if plain {
					w.Header().Set("Content-Type", "text/plain")
				}
				b = strings.TrimPrefix(b, "\x00")
			}
			w.Write([]byte(b))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(t.TempDir(), "c.json"))
	return f
}

func readAll(r *http.Request) ([]byte, error) {
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return []byte(sb.String()), nil
		}
	}
}

func (f *fakeServer) saw(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}

const rb = "/rest/api/1.0/projects/P/repos/r"

func runOut(t *testing.T, name string, args ...string) string {
	t.Helper()
	var err error
	out := capture(func() { err = run(append([]string{name}, args...)) })
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return out
}

func TestFileCat(t *testing.T) {
	f := newFake(t, map[string]string{
		rb + "/raw/src/main.go": "l1\nl2\nl3\n",
		rb + "/raw/bin.dat":     "ab\x00cd",
	})
	if out := runOut(t, "file", "cat", "P/r", "src/main.go", "--at", "dev", "--lines", "2:3"); out != "l2\nl3\n" {
		t.Fatalf("%q", out)
	}
	if !f.saw("at=dev") {
		t.Error("--at not sent")
	}
	if out := runOut(t, "file", "cat", "P/r", "src/main.go"); out != "l1\nl2\nl3\n" {
		t.Fatalf("%q", out)
	}
	if out := runOut(t, "file", "cat", "P/r", "bin.dat"); out != "(binary, 5 bytes)\n" {
		t.Fatalf("%q", out)
	}
	if err := run([]string{"file", "cat", "P/r", "nope"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("%v", err)
	}
}

func TestFileLsAndFind(t *testing.T) {
	f := newFake(t, map[string]string{
		rb + "/browse":    `{"children":{"values":[{"path":{"name":"src"},"type":"DIRECTORY"},{"path":{"name":"a.md"},"type":"FILE","size":12}],"isLastPage":true}}`,
		rb + "/files":     `{"values":["a.md","src/x.go","src/y/z.go"],"isLastPage":true}`,
		rb + "/files/src": `{"values":["x.go","y/z.go"],"isLastPage":true}`,
	})
	if out := runOut(t, "file", "ls", "P/r"); out != "src/\na.md\n" {
		t.Fatalf("%q", out)
	}
	if out := runOut(t, "file", "ls", "P/r", "-l"); out != "src/\na.md\t12\n" {
		t.Fatalf("%q", out)
	}
	if out := runOut(t, "file", "ls", "P/r", "src", "-r"); out != "src/x.go\nsrc/y/z.go\n" {
		t.Fatalf("%q", out)
	}
	if out, se, _ := runBoth("file", "ls", "P/r", "-r", "--limit", "2"); out != "a.md\nsrc/x.go\n" || se != "(more: --start 2)\n" {
		t.Fatalf("%q %q", out, se)
	}
	if out := runOut(t, "file", "find", "P/r", "*.go"); out != "src/x.go\nsrc/y/z.go\n" {
		t.Fatalf("%q", out)
	}
	if out := runOut(t, "file", "find", "P/r", "*.go", "--start", "1"); out != "src/y/z.go\n" {
		t.Fatalf("%q", out)
	}
	if !f.saw("/browse?") {
		t.Error("browse not used")
	}
}

func TestCommitViewUsesFirstParent(t *testing.T) {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	f := newFake(t, map[string]string{
		rb + "/commits/" + id:                `{"id":"` + id + `","author":{"name":"bob"},"authorTimestamp":1700000000000,"message":"subj\n\nbody","parents":[{"id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},{"id":"cccccccccccccccccccccccccccccccccccccccc"}]}`,
		rb + "/commits/" + id + "/changes":   `{"values":[{"type":"MODIFY","path":{"toString":"a.go"}},{"type":"MOVE","path":{"toString":"n.go"},"srcPath":{"toString":"o.go"}}],"isLastPage":true}`,
		rb + "/commits/" + id + "/diff":      "text:diff --git src://a.go dst://a.go\n--- src://a.go\n+++ dst://a.go\n@@ -1 +1 @@\n-x\n+y\n",
		rb + "/commits/" + id + "/diff/j.go": "text:\x00" + `{"diffs":[{"source":{"toString":"a.go"},"destination":{"toString":"a.go"},"hunks":[{"sourceLine":1,"sourceSpan":1,"destinationLine":1,"destinationSpan":1,"segments":[{"type":"REMOVED","lines":[{"line":"x"}]},{"type":"ADDED","lines":[{"line":"y"}]}]}]}]}`,
	})
	out := runOut(t, "commit", "view", "P/r", id)
	for _, w := range []string{"commit: " + id[:11] + "\n", "date: 2023-11-14", "author: bob", "parents: bbbbbbbbbbb ccccccccccc", "message:\nsubj\n\nbody", "MODIFY a.go", "MOVE n.go (from o.go)"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
	if !f.saw("/changes?limit=25&since=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb") {
		t.Errorf("since not first parent: %v", f.reqs)
	}
	if out := runOut(t, "commit", "diff", "P/r", id, "--context", "1"); out != "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n" {
		t.Fatalf("%q", out)
	}
	// text unavailable (406): fall back to the JSON renderer
	if out := runOut(t, "commit", "diff", "P/r", id, "--path", "j.go"); out != "--- a/a.go\n+++ b/a.go\n@@ -1,1 +1,1 @@\n-x\n+y\n" {
		t.Fatalf("%q", out)
	}
	if !f.saw("contextLines=1&since=bbbb") {
		t.Errorf("%v", f.reqs)
	}
}

func TestCommitListAndFlags(t *testing.T) {
	f := newFake(t, map[string]string{
		rb + "/commits": `{"values":[{"id":"1234567890abcdef","authorTimestamp":1700000000000,"author":{"displayName":"Ann"},"message":"first line\nsecond"}],"isLastPage":true}`,
	})
	out := runOut(t, "commit", "list", "P/r", "--branch", "dev", "--since", "v1", "--path", "src/", "--no-merges")
	if !strings.HasPrefix(out, "HASH\tDATE\tAUTHOR\tMESSAGE\n1234567890a\t") || !strings.HasSuffix(out, "\tAnn\tfirst line\n") {
		t.Fatalf("%q", out)
	}
	for _, w := range []string{"until=dev", "since=v1", "path=src", "merges=exclude"} {
		if !f.saw(w) {
			t.Errorf("missing %s in %v", w, f.reqs)
		}
	}
}

func TestCompareOrientation(t *testing.T) {
	f := newFake(t, map[string]string{
		rb + "/compare/commits": `{"values":[],"isLastPage":true}`,
		rb + "/compare/changes": `{"values":[{"type":"ADD","path":{"toString":"n.txt"}}],"isLastPage":true}`,
		rb + "/compare/diff":    `{"diffs":[{"source":null,"destination":{"toString":"n.txt"},"hunks":[{"segments":[{"type":"ADDED","lines":[{"line":"a"},{"line":"b"}]}]}]}]}`,
	})
	out := runOut(t, "compare", "P/r", "--from", "main", "--to", "feat", "--stat")
	if out != "+2 -0 n.txt\n1 files, +2 -0\n" {
		t.Fatalf("%q", out)
	}
	// the API's `from` is the tip and `to` the base
	if !f.saw("contextLines=0&from=feat&to=main") {
		t.Errorf("%v", f.reqs)
	}
	if err := run([]string{"compare", "P/r", "--from", "a"}); err == nil {
		t.Error("--to required")
	}
}

func TestBranchTagBuild(t *testing.T) {
	const id = "dddddddddddddddddddddddddddddddddddddddd"
	f := newFake(t, map[string]string{
		rb + "/branches":                       `{"values":[{"displayId":"main","latestCommit":"` + id + `","isDefault":true},{"displayId":"dev","latestCommit":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}],"isLastPage":true}`,
		rb + "/tags":                           `{"values":[],"isLastPage":true}`,
		rb + "/commits":                        `{"values":[{"id":"` + id + `"}],"isLastPage":true}`,
		"/rest/build-status/1.0/commits/" + id: `{"values":[{"state":"SUCCESSFUL","key":"K","name":"N","dateAdded":1700000000000,"url":"http://ci/1"}],"isLastPage":true}`,
	})
	if out := runOut(t, "branch", "list", "P/r", "--filter", "m"); out != "NAME\tCOMMIT\nmain*\tdddddddddd"+"d\ndev\teeeeeeeeeee\n" {
		t.Fatalf("%q", out)
	}
	if !f.saw("orderBy=MODIFICATION") || !f.saw("filterText=m") {
		t.Errorf("%v", f.reqs)
	}
	if out, se, _ := runBoth("tag", "list", "P/r"); out != "" || se != "no results\n" {
		t.Fatalf("%q %q", out, se)
	}
	out := runOut(t, "build", "status", "P/r", "feature/x") // a ref: resolved through /commits?until=
	if !strings.Contains(out, "SUCCESSFUL\tK\tN\t") || !strings.HasSuffix(out, "\thttp://ci/1\n") || !f.saw("until=feature%2Fx") {
		t.Fatalf("%q %v", out, f.reqs)
	}
}

func TestSearch(t *testing.T) {
	f := newFake(t, map[string]string{
		"/rest/search/latest/search": `{"code":{"count":7,"isLastPage":false,"nextStart":2,"values":[{"file":"a/b.go","hitCount":1,"repository":{"slug":"r","project":{"key":"P"}},
		"hitContexts":[[{"line":1,"text":"ctx"},{"line":2,"text":"x := &lt;<em>foo</em>&gt;"}]]}]}}`,
	})
	out, se, _ := runBoth("search", "foo", "bar", "--project", "p", "--repo", "P/r", "--ext", ".go", "--limit", "2", "--start", "0")
	if out != "P/r:a/b.go\n  2: x := <foo>\n(7 files)\n" || se != "(more: --start 2)\n" {
		t.Fatalf("%q %q", out, se)
	}
	var body struct {
		Query    string
		Entities map[string]map[string]any
		Limits   map[string]int
	}
	json.Unmarshal(f.body, &body)
	if body.Query != "foo bar project:p repo:P/r ext:go" || body.Limits["primary"] != 2 {
		t.Fatalf("%s", f.body)
	}
	if err := run([]string{"search", "x", "--repo", "bad"}); err == nil {
		t.Error("bad --repo")
	}
	if err := run([]string{"search"}); err == nil {
		t.Error("missing query")
	}
}

func TestEscPathAndCleanPath(t *testing.T) {
	if escPath("a b/c#d") != "a%20b/c%23d" {
		t.Fatal(escPath("a b/c#d"))
	}
	for in, want := range map[string]string{".": "", "/": "", "./a/": "a", "a/b": "a/b"} {
		if cleanPath(in) != want {
			t.Errorf("%q -> %q", in, cleanPath(in))
		}
	}
	_ = url.Values{}
	_ = os.Stdout
}

// Shape measured live on 10.2.9. A merge commit needs since=<first parent> (ADR); the code always sends it.
func TestCommitDiffShortstat(t *testing.T) {
	f := newFake(t, map[string]string{
		rb + "/commits/abcdef1":                         `{"id":"abcdef1","parents":[{"id":"p1"}]}`,
		rb + "/commits/abc0001":                         `{"id":"abc0001","parents":[{"id":"first1"},{"id":"second2"}]}`,
		rb + "/commits/abcdef1/diff-stats-summary":      `{"filesChanged":2,"totalDeletions":9,"totalInsertions":45}`,
		rb + "/commits/abc0001/diff-stats-summary":      summaryBody,
		rb + "/commits/abcdef1/diff-stats-summary/a.go": `{"filesChanged":1,"totalDeletions":0,"totalInsertions":3}`,
	})
	out, se, err := runBoth("commit", "diff", "P/r", "abcdef1", "--shortstat")
	if err != nil || out != "2 files, +45 -9\n" || se != "" || !f.saw("/commits/abcdef1/diff-stats-summary?since=p1") {
		t.Fatalf("%q %q %v %v", out, se, err, f.reqs)
	}
	out, _, err = runBoth("commit", "diff", "P/r", "abc0001", "--shortstat")
	if err != nil || out != "6 files, +72 -19\n" || !f.saw("/commits/abc0001/diff-stats-summary?since=first1") {
		t.Fatalf("%q %v %v", out, err, f.reqs)
	}
	out, _, err = runBoth("commit", "diff", "P/r", "abcdef1", "--shortstat", "--path", "a.go", "--json")
	if err != nil || out != `{"files":1,"added":3,"deleted":0}`+"\n" || !f.saw("/commits/abcdef1/diff-stats-summary/a.go?since=p1") {
		t.Fatalf("%q %v %v", out, err, f.reqs)
	}
	out, _, err = runBoth("commit", "diff", "P/r", "abcdef1", "--shortstat", "--raw")
	if err != nil || out != `{"filesChanged":2,"totalDeletions":9,"totalInsertions":45}`+"\n" {
		t.Fatalf("%q %v", out, err)
	}
	if _, _, err := runBoth("commit", "diff", "P/r", "abcdef1", "--shortstat", "--context", "1"); !isUsage(err) {
		t.Fatalf("want usage error: %v", err)
	}
}

// Shapes of the required-builds plugin as recorded on the playground (~alice.example/bbs-playground, 10.2.9, admin token).
const reqCond = "/rest/required-builds/latest/projects/P/repos/r/conditions"

func TestBuildRequired(t *testing.T) {
	newFake(t, map[string]string{reqCond: `{"values":[
	{"id":1,"buildParentKeys":["bbs-ci","lint"],"refMatcher":{"id":"refs/heads/main","displayId":"main","type":{"id":"BRANCH"}},"exemptRefMatcher":{"id":"refs/heads/hotfix","displayId":"refs/heads/hotfix","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":false},
	{"id":2,"buildParentKeys":["ci"],"refMatcher":{"id":"release/*","displayId":"release/*","type":{"id":"PATTERN"}},"requiredForPullRequest":false,"requiredForMergeQueue":true},
	{"id":3,"buildParentKeys":["ci"],"refMatcher":{"id":"production","displayId":"Production","type":{"id":"MODEL_BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":true},
	{"id":4,"buildParentKeys":["ci"],"refMatcher":{"id":"ANY_REF_MATCHER_ID","displayId":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"requiredForPullRequest":true,"requiredForMergeQueue":true}
	],"isLastPage":true}`})
	want := "ID\tKEYS\tREF\tEXEMPT\tPR\tQUEUE\n" +
		"1\tbbs-ci,lint\tbranch:main\tbranch:hotfix\ttrue\tfalse\n" +
		"2\tci\tpattern:release/*\t\tfalse\ttrue\n" +
		"3\tci\tmodel:production\t\ttrue\ttrue\n" +
		"4\tci\tany\t\ttrue\ttrue\n"
	if out := runOut(t, "build", "required", "P/r"); out != want {
		t.Fatalf("%q\nwant %q", out, want)
	}
	if out := runOut(t, "build", "required", "P/r", "--json"); !strings.Contains(out, `"buildParentKeys":["bbs-ci","lint"]`) || !strings.HasPrefix(out, "[") {
		t.Fatalf("%q", out)
	}
	newFake(t, map[string]string{reqCond: `{"values":[],"isLastPage":true}`})
	if out, se, err := runBoth("build", "required", "P/r"); err != nil || out != "" || se != "no results\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	if out, se, _ := runBoth("build", "required", "P/r", "--json"); out != "[]\n" || se != "" {
		t.Fatalf("%q %q", out, se)
	}
}
