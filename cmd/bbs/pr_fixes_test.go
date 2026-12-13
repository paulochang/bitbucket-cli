package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// userServer serves a user whose slug differs from the username and records requests.
func userServer(t *testing.T, extra map[string]string) *[]prReq {
	t.Helper()
	var reqs []prReq
	noGitRepo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, prReq{r.Method, r.URL.Path, r.URL.RawQuery, ""})
		switch {
		case r.URL.Path == "/rest/api/1.0/application-properties":
			w.Header().Set("X-AUSERNAME", "John.Doe@corp.com")
			w.Write([]byte(`{}`))
		case r.URL.Path == "/rest/api/1.0/users":
			w.Write([]byte(`{"isLastPage":true,"values":[
				{"name":"john.doe@corp.com.other","slug":"other"},
				{"name":"john.doe@corp.com","slug":"john.doe_corp.com","displayName":"John"}]}`))
		case extra[r.Method+" "+r.URL.Path] != "":
			w.Write([]byte(extra[r.Method+" "+r.URL.Path]))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"errors":[{"message":"no route"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
	return &reqs
}

func TestSlugDiffersFromUsername(t *testing.T) {
	reqs := userServer(t, map[string]string{
		"GET " + prPath + "/9":                                `{"id":9,"version":1,"author":{"user":{"name":"al","slug":"al"}}}`,
		"PUT " + prPath + "/9/participants/john.doe_corp.com": `{"status":"APPROVED"}`,
	})
	if out := runOut(t, "me"); !strings.Contains(out, "slug: john.doe_corp.com") {
		t.Fatalf("%q", out)
	}
	if err := prReview("approve", "APPROVED", "approved", []string{"P/r", "9", "--apply"}); err != nil {
		t.Fatal(err)
	}
	if find(*reqs, "PUT", prPath+"/9/participants/john.doe_corp.com") == nil {
		t.Fatal(*reqs)
	}
}

func TestRepoViewDefaultBranchErrors(t *testing.T) {
	repo := "/rest/api/1.0/projects/P/repos/r"
	userServer(t, map[string]string{"GET " + repo: `{"slug":"r","name":"r","project":{"key":"P"}}`})
	// 404 from default-branch (empty repo) is fine
	if out := runOut(t, "repo", "view", "P/r"); !strings.Contains(out, "name: r") {
		t.Fatalf("%q", out)
	}
	noGitRepo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/default-branch") {
			w.WriteHeader(500)
			w.Write([]byte(`{"errors":[{"message":"boom"}]}`))
			return
		}
		w.Write([]byte(`{"slug":"r","name":"r"}`))
	}))
	defer srv.Close()
	t.Setenv("BITBUCKET_URL", srv.URL)
	if err := run([]string{"repo", "view", "P/r"}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("want 500 error, got %v", err)
	}
}

func TestRepoListNegativeStart(t *testing.T) {
	userServer(t, map[string]string{"GET /rest/api/1.0/projects/P/repos": `{"isLastPage":true,"values":[{"name":"a","slug":"a"}]}`})
	err := run([]string{"repo", "list", "--project", "P", "--filter", "a", "--start", "-1"})
	if _, ok := err.(usageError); !ok {
		t.Fatalf("want usage error, got %v", err)
	}
}

func TestPrDiffJSON(t *testing.T) {
	d := "diff --git src://a dst://a\n--- src://a\n+++ dst://a\n@@ -1 +1,2 @@\n-x\n+y\n+z\n"
	jd := `{"diffs":[{"source":{"toString":"a"},"destination":{"toString":"a"},"hunks":[{"segments":[{"type":"ADDED","lines":[{"line":"y"}]}]}]}]}`
	reqs, done := prServer(t, map[string]string{
		"GET " + prPath + "/9.diff":          "text:" + d,
		"GET " + prPath + "/9/diff":          jd,
		"GET " + prPath + "/9/diff/src/a.go": jd,
	})
	defer done()
	out := runOut(t, "pr", "diff", "P/r", "9", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || m["diffs"] == nil {
		t.Fatalf("%q %v", out, err)
	}
	if find(*reqs, "GET", prPath+"/9/diff") == nil || find(*reqs, "GET", prPath+"/9.diff") != nil {
		t.Fatal(*reqs)
	}
	runOut(t, "pr", "diff", "P/r", "9", "--raw", "--path", "src/a.go")
	if find(*reqs, "GET", prPath+"/9/diff/src/a.go") == nil {
		t.Fatal(*reqs)
	}
	out = runOut(t, "pr", "diff", "P/r", "9", "--stat", "--json")
	var st []map[string]any
	if err := json.Unmarshal([]byte(out), &st); err != nil || len(st) != 1 || st[0]["path"] != "a" || st[0]["added"] != float64(2) || st[0]["deleted"] != float64(1) {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrCommitsFirstLine(t *testing.T) {
	_, done := prServer(t, map[string]string{
		"GET " + prPath + "/9/commits": `{"isLastPage":true,"values":[{"id":"0123456789abcdef","authorTimestamp":1781280768647,"author":{"name":"me"},"message":"subject line\n\nlong body"}]}`,
	})
	defer done()
	if out := runOut(t, "pr", "commits", "P/r", "9"); !strings.HasSuffix(out, "\tme\tsubject line\n") {
		t.Fatalf("%q", out)
	}
}

func TestPrViewRawSkipsMerge(t *testing.T) {
	reqs, done := prServer(t, map[string]string{
		"GET " + prPath + "/9":       `{"id":9,"state":"OPEN"}`,
		"GET " + prPath + "/9/merge": `{"canMerge":true}`,
	})
	defer done()
	runOut(t, "pr", "view", "P/r", "9", "--raw")
	if find(*reqs, "GET", prPath+"/9/merge") != nil {
		t.Fatal("--raw must not request /merge")
	}
	out := runOut(t, "pr", "view", "P/r", "9", "--json")
	if find(*reqs, "GET", prPath+"/9/merge") == nil || !strings.Contains(out, "canMerge") {
		t.Fatalf("%q", out)
	}
}

func TestPrListHelpShowsRole(t *testing.T) {
	if out := capture(func() { run([]string{"pr", "list", "-h"}) }); !strings.Contains(out, "--role") {
		t.Fatalf("%q", out)
	}
}

// b2Activities serves /activities in pages of one activity each (newest first).
func b2Activities(t *testing.T, pages []string, reqs *[]string) {
	t.Helper()
	noGitRepo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/1.0/application-properties" {
			w.Write([]byte(`{}`))
			return
		}
		*reqs = append(*reqs, r.URL.RawQuery)
		start := 0
		if s := r.URL.Query().Get("start"); s != "" {
			start, _ = strconv.Atoi(s)
		}
		if r.URL.Path != prPath+"/9/activities" || start >= len(pages) {
			w.WriteHeader(404)
			w.Write([]byte(`{"errors":[{"message":"no route"}]}`))
			return
		}
		last := start == len(pages)-1
		next := ""
		if !last {
			next = `,"nextPageStart":` + strconv.Itoa(start+1)
		}
		w.Write([]byte(`{"isLastPage":` + strconv.FormatBool(last) + next + `,"values":[` + pages[start] + `]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
}

func b2Pages() []string {
	return []string{
		// reply #7 ADDED comes first (root #5 only on a later page); newest edit of #6 precedes its ADDED
		`{"action":"COMMENTED","commentAction":"ADDED","createdDate":4000,"comment":{"id":7,"text":"reply","createdDate":4000,"author":{"name":"bob"}}}`,
		`{"action":"COMMENTED","commentAction":"EDITED","createdDate":3500,"comment":{"id":6,"text":"six edited","createdDate":3000,"author":{"name":"cy"}}}`,
		`{"action":"COMMENTED","commentAction":"ADDED","createdDate":2000,"commentAnchor":{"path":"a.go","line":3},"comment":{"id":5,"text":"five","createdDate":2000,"author":{"name":"al"},"comments":[{"id":7,"text":"reply","createdDate":4000,"author":{"name":"bob"}}]}}`,
		`{"action":"COMMENTED","commentAction":"ADDED","createdDate":3000,"comment":{"id":6,"text":"six","createdDate":3000,"author":{"name":"cy"}}}`,
	}
}

func TestB2PrCommentsCompleteThreads(t *testing.T) {
	var reqs []string
	b2Activities(t, b2Pages(), &reqs)
	out, _, err := runBoth("pr", "comments", "P/r", "9")
	if err != nil {
		t.Fatal(err)
	}
	want := "#5 al 1970-01-01 a.go:3: five\n  #7 bob 1970-01-01: reply\n#6 cy 1970-01-01: six edited\n"
	if out != want {
		t.Fatalf("%q\nwant %q", out, want)
	}
	if len(reqs) != 4 {
		t.Fatalf("expected all 4 pages fetched: %v", reqs)
	}
}

func TestB2PrCommentsLimitCapsThreads(t *testing.T) {
	var reqs []string
	b2Activities(t, b2Pages(), &reqs)
	out, se, err := runBoth("pr", "comments", "P/r", "9", "--limit", "1")
	if err != nil {
		t.Fatal(err)
	}
	want := "#5 al 1970-01-01 a.go:3: five\n  #7 bob 1970-01-01: reply\n"
	if out != want || se != "(more: 1 threads, --limit 0)\n" {
		t.Fatalf("%q %q\nwant %q", out, se, want)
	}
	out, errOut, err := runBoth("pr", "comments", "P/r", "9", "--limit", "1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "six") || !strings.Contains(out, "five") || !strings.Contains(out, "reply") {
		t.Fatalf("json should drop thread #6 only: %s", out)
	}
	if errOut != "(more: 1 threads, --limit 0)\n" {
		t.Fatalf("%q", errOut)
	}
	out, errOut, _ = runBoth("pr", "comments", "P/r", "9", "--limit", "1", "--raw")
	if !strings.Contains(out, "six edited") || errOut != "" {
		t.Fatalf("raw is the full server data: %s / %q", out, errOut)
	}
}

func TestB2PrCommentsRejectsStart(t *testing.T) {
	_, _, err := runBoth("pr", "comments", "P/r", "9", "--start", "1")
	if _, ok := err.(usageError); !ok {
		t.Fatalf("%T %v", err, err)
	}
}

func TestB2PrHelpDefaults(t *testing.T) {
	for _, sub := range []string{"changes", "commits"} {
		out := capture(func() { run([]string{"pr", sub, "-h"}) })
		if !strings.Contains(out, "default all") || strings.Contains(out, "default 25") {
			t.Errorf("%s: %q", sub, out)
		}
	}
	if out := capture(func() { run([]string{"pr", "list", "-h"}) }); !strings.Contains(out, "default 25") {
		t.Errorf("%q", out)
	}
}

func TestB2PrDiffContext(t *testing.T) {
	reqs, done := prServer(t, map[string]string{"GET " + prPath + "/9.diff": "text:diff --git src://a dst://a\n@@ -1 +1 @@\n-x\n+y\n"})
	defer done()
	runOut(t, "pr", "diff", "P/r", "9")
	if q := (*reqs)[len(*reqs)-1].query; q != "contextLines=3" {
		t.Errorf("default context: %q", q)
	}
	out := runOut(t, "pr", "diff", "P/r", "9", "--stat")
	if q := (*reqs)[len(*reqs)-1].query; q != "contextLines=0" {
		t.Errorf("stat context: %q", q)
	}
	if !strings.Contains(out, "+1 -1 a") {
		t.Errorf("%q", out)
	}
}
