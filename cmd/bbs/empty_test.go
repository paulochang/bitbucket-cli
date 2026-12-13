package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// emptyServer answers every list with an empty page, every diff with an empty
// diff and every single commit with a bare one.
func emptyServer(t *testing.T) {
	t.Helper()
	noGitRepo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		plain := r.Header.Get("Accept") == "text/plain"
		switch {
		case strings.HasSuffix(p, "/application-properties"):
			w.Header().Set("X-AUSERNAME", "tester")
			w.Write([]byte("{}"))
		case (strings.Contains(p, "/diff") || strings.HasSuffix(p, ".diff")) && plain:
			w.Header().Set("Content-Type", "text/plain")
		case strings.Contains(p, "/diff"):
			w.Write([]byte(`{"diffs":[]}`))
		case strings.HasSuffix(p, "/commits/abcdef1234"):
			w.Write([]byte(`{"id":"abcdef1234","displayId":"abcdef1234","parents":[{"id":"def"}]}`))
		case strings.HasSuffix(p, "/search"):
			w.Write([]byte(`{"code":{"values":[],"count":0,"isLastPage":true}}`))
		default:
			w.Write([]byte(`{"values":[],"size":0,"isLastPage":true}`))
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(t.TempDir(), "c.json"))
	t.Setenv("BBS_LOG_FILE", filepath.Join(t.TempDir(), "bbs.log"))
	t.Setenv("BBS_LOG", "")
}

// Prevents: an empty result printing "(none)" / "(no diff)" or a header on stdout.
// Empty means empty stdout, "no results" on stderr and exit 0; --json stays "[]" and silent.
func TestEmptyResultsAreSilentOnStdout(t *testing.T) {
	emptyServer(t)
	cases := []struct {
		args []string
		json bool // --json prints a bare []
	}{
		{[]string{"project", "list"}, true},
		{[]string{"repo", "list"}, true},
		{[]string{"pr", "list", "P/r"}, true},
		{[]string{"pr", "changes", "P/r", "9"}, true},
		{[]string{"pr", "commits", "P/r", "9"}, true},
		{[]string{"pr", "comments", "P/r", "9"}, true},
		{[]string{"pr", "diff", "P/r", "9"}, false},
		{[]string{"pr", "diff", "P/r", "9", "--stat"}, false},
		{[]string{"branch", "list", "P/r"}, true},
		{[]string{"tag", "list", "P/r"}, true},
		{[]string{"commit", "list", "P/r"}, true},
		{[]string{"commit", "diff", "P/r", "abcdef1234"}, false},
		{[]string{"compare", "P/r", "--from", "a", "--to", "b"}, false},
		{[]string{"compare", "P/r", "--from", "a", "--to", "b", "--commits"}, true},
		{[]string{"compare", "P/r", "--from", "a", "--to", "b", "--files"}, true},
		{[]string{"compare", "P/r", "--from", "a", "--to", "b", "--stat"}, false},
		{[]string{"compare", "P/r", "--from", "a", "--to", "b", "--diff"}, false},
		{[]string{"file", "ls", "P/r"}, true},
		{[]string{"file", "find", "P/r", "zzz"}, true},
		{[]string{"search", "zzz"}, false},
		{[]string{"build", "status", "P/r", "abcdef1234"}, true},
		{[]string{"log"}, true},
		{[]string{"log", "--group"}, true},
	}
	for _, tc := range cases {
		name := strings.Join(tc.args, " ")
		out, errOut, err := runBoth(tc.args...)
		if err != nil || out != "" || errOut != "no results\n" {
			t.Errorf("bbs %s: stdout %q, stderr %q, err %v; want empty stdout, stderr \"no results\", exit 0", name, out, errOut, err)
		}
		if !tc.json {
			continue
		}
		for _, f := range []string{"--json", "--raw"} {
			out, errOut, err := runBoth(append(append([]string{}, tc.args...), f)...)
			if err != nil || out != "[]\n" || errOut != "" {
				t.Errorf("bbs %s %s: stdout %q, stderr %q, err %v; want [] and a silent stderr", name, f, out, errOut, err)
			}
		}
	}
}

// Prevents: commit view printing "(none)" for a commit with no changed files.
func TestEmptyChangesOfCommitView(t *testing.T) {
	emptyServer(t)
	out, errOut, err := runBoth("commit", "view", "P/r", "abcdef1234")
	if err != nil || strings.Contains(out, "(none)") || strings.HasSuffix(out, "\n\n") || errOut != "no results: files\n" {
		t.Errorf("stdout %q, stderr %q, err %v", out, errOut, err)
	}
}

// Prevents: a half-empty default compare saying a bare "no results" (reserved for empty stdout).
func TestCompareDefaultPartialEmpty(t *testing.T) {
	commit := `{"values":[{"id":"aaaaaaaaaaaaaaaa","authorTimestamp":0,"message":"m1","author":{"name":"x"}}],"isLastPage":true}`
	change := `{"values":[{"type":"ADD","path":{"toString":"n.txt"}}],"isLastPage":true}`
	empty := `{"values":[],"isLastPage":true}`
	for _, tc := range []struct{ name, commits, changes, stderr, stdout string }{
		{"only commits empty", empty, change, "no results: commits\n", "ADD n.txt\n"},
		{"only files empty", commit, empty, "no results: files\n", "HASH\tDATE\tAUTHOR\tMESSAGE\naaaaaaaaaaa\t\tx\tm1\n"},
		{"both empty", empty, empty, "no results\n", ""},
	} {
		newFake(t, map[string]string{rb + "/compare/commits": tc.commits, rb + "/compare/changes": tc.changes})
		out, errOut, err := runBoth("compare", "P/r", "--from", "a", "--to", "b")
		if err != nil || out != tc.stdout || errOut != tc.stderr {
			t.Errorf("%s: stdout %q, stderr %q, err %v; want %q, %q", tc.name, out, errOut, err, tc.stdout, tc.stderr)
		}
	}
}

// Prevents: the more-hint on stdout, where `| grep` or `| cut` drops or mangles it.
// Text and --json agree: stdout carries records only, stderr has the hint with N unchanged.
func TestMoreHintIsOnStderr(t *testing.T) {
	noGitRepo(t)
	row := `{"id":1,"name":"n","key":"K","slug":"s","displayId":"d","latestCommit":"c","authorTimestamp":0,"message":"m","author":{"name":"a"},"type":"ADD","path":{"toString":"p"},"project":{"key":"K"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/application-properties") {
			w.Header().Set("X-AUSERNAME", "tester")
			w.Write([]byte("{}"))
			return
		}
		v := row
		if strings.HasSuffix(r.URL.Path, "/files") {
			v = `"p"`
		}
		w.Write([]byte(`{"values":[` + v + `],"size":1,"isLastPage":false,"nextPageStart":7}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(t.TempDir(), "c.json"))
	t.Setenv("BBS_LOG_FILE", filepath.Join(t.TempDir(), "bbs.log"))
	for _, args := range [][]string{
		{"project", "list"}, {"repo", "list"}, {"pr", "list", "P/r"}, {"pr", "changes", "P/r", "9"},
		{"pr", "commits", "P/r", "9"}, {"branch", "list", "P/r"}, {"tag", "list", "P/r"},
		{"commit", "list", "P/r"}, {"compare", "P/r", "--from", "a", "--to", "b", "--commits"},
		{"compare", "P/r", "--from", "a", "--to", "b", "--files"}, {"build", "status", "P/r", "abcdef1234"},
		{"file", "ls", "P/r", "-r"},
	} {
		name := strings.Join(args, " ")
		want := "(more: --start 7)\n"
		if args[0] == "file" { // file ls -r pages by its own client-side cap: N is the next entry
			want = "(more: --start 1)\n"
		}
		for _, f := range []string{"", "--json"} {
			a := append(append([]string{}, args...), "--limit", "1")
			if f != "" {
				a = append(a, f)
			}
			out, errOut, err := runBoth(a...)
			if err != nil || strings.Contains(out, "(more:") || !strings.Contains(errOut, want) {
				t.Errorf("bbs %s %s: stdout %q, stderr %q, err %v; want no hint on stdout and %q on stderr", name, f, out, errOut, err, want)
			}
		}
	}
	// the default compare names the list that was cut
	out, errOut, err := runBoth("compare", "P/r", "--from", "a", "--to", "b", "--limit", "1")
	if err != nil || strings.Contains(out, "(more:") || errOut != "(more: --commits --start 7)\n(more: --files --start 7)\n" {
		t.Errorf("compare: stdout %q, stderr %q, err %v", out, errOut, err)
	}
}
