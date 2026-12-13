package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// apiServer records every request and answers GET with body (status 200).
func apiServer(t *testing.T, body string) *[]prReq {
	t.Helper()
	noGitRepo(t)
	var mu sync.Mutex
	var reqs []prReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, prReq{r.Method, r.URL.Path, r.URL.RawQuery, string(b)})
		mu.Unlock()
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("BBS_LOG_FILE", "")
	t.Setenv("BBS_LOG", "")
	return &reqs
}

// apiOnly drops the context-path probe the client may send first.
func apiOnly(reqs []prReq) []prReq {
	var out []prReq
	for _, r := range reqs {
		if !strings.HasSuffix(r.path, "/application-properties") {
			out = append(out, r)
		}
	}
	return out
}

// Prevents: api get sending the wrong path or query, or printing something other than the response body.
func TestApiGet(t *testing.T) {
	reqs := apiServer(t, `{"a":1}`)
	for _, p := range []string{"/rest/api/1.0/projects", "/projects", "projects"} {
		out, errOut, err := runBoth("api", "get", p+"?limit=2&start=1")
		if err != nil || out != `{"a":1}`+"\n" || errOut != "" {
			t.Fatalf("%s: %q %q %v", p, out, errOut, err)
		}
	}
	for _, r := range apiOnly(*reqs) {
		if r.method != "GET" || r.path != "/rest/api/1.0/projects" || r.query != "limit=2&start=1" {
			t.Fatalf("%+v", r)
		}
	}
	// a path under /rest/ but outside api/1.0 is used as given
	if _, _, err := runBoth("api", "get", "/rest/build-status/1.0/commits/abc?limit=1"); err != nil {
		t.Fatal(err)
	}
	if r := (*reqs)[len(*reqs)-1]; r.path != "/rest/build-status/1.0/commits/abc" || r.query != "limit=1" {
		t.Fatalf("%+v", r)
	}
}

// Prevents: a big response being printed in full, or cut without saying so.
func TestApiGetMaxBytes(t *testing.T) {
	apiServer(t, strings.Repeat("x", 100))
	out, errOut, err := runBoth("api", "get", "/projects", "--max-bytes", "10")
	if err != nil || out != strings.Repeat("x", 10)+"\n" || !strings.Contains(errOut, "more: --max-bytes") {
		t.Fatalf("%q %q %v", out, errOut, err)
	}
	out, errOut, err = runBoth("api", "get", "/projects", "--max-bytes", "100")
	if err != nil || out != strings.Repeat("x", 100)+"\n" || errOut != "" {
		t.Fatalf("exactly at the limit: %q %q %v", out, errOut, err)
	}
	out, errOut, err = runBoth("api", "get", "/projects", "--max-bytes", "0")
	if err != nil || len(out) != 101 || errOut != "" {
		t.Fatalf("0 = all: %d %q %v", len(out), errOut, err)
	}
}

// Prevents: credentials being sent anywhere but the configured base, or a path escaping /rest/.
func TestApiRefusesEscapes(t *testing.T) {
	reqs := apiServer(t, `{}`)
	for _, p := range []string{
		"http://evil.example/rest/x", "https://evil.example/x", "//evil.example/x", "HTTP://evil/x",
		"/rest/api/1.0/../../x", "../x", "/projects/..;/x", "/projects/a;b", "/projects/x%5c..%5cy", "/projects/x%5Cy", `/projects/x\y`, "/projects/%2e%2e/x", "/projects/..", "/rest/../etc",
	} {
		for _, m := range []string{"get", "post", "put", "delete"} {
			args := []string{"api", m, p}
			if m == "post" || m == "put" {
				args = append(args, "--body", "{}")
			}
			if m != "get" {
				args = append(args, "--apply")
			}
			_, _, err := runBoth(args...)
			if !isExit2(err) {
				t.Errorf("%v: want usage error, got %v", args, err)
			}
		}
	}
	if n := len(apiOnly(*reqs)); n != 0 {
		t.Fatalf("sent %d request(s)", n)
	}
}

// Prevents: api post|put|delete writing without --apply.
func TestApiWriteDryRun(t *testing.T) {
	reqs := apiServer(t, `{}`)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"api", "post", "/projects/P/repos/r/x", "--body", `{"a":1}`}, "would POST /rest/api/1.0/projects/P/repos/r/x (7 bytes) (add --apply)\n"},
		{[]string{"api", "put", "/projects/P/repos/r/x", "--body", `{"a":1}`}, "would PUT /rest/api/1.0/projects/P/repos/r/x (7 bytes) (add --apply)\n"},
		{[]string{"api", "delete", "/projects/P/repos/r/x"}, "would DELETE /rest/api/1.0/projects/P/repos/r/x (add --apply)\n"},
	} {
		out, errOut, err := runBoth(c.args...)
		if err != nil || out != c.want || errOut != "" {
			t.Errorf("%v: %q %q %v", c.args, out, errOut, err)
		}
	}
	if len(apiOnly(*reqs)) != 0 {
		t.Fatalf("dry run sent %v", *reqs)
	}
}

// Prevents: --apply not sending the body, or the body source being ignored.
func TestApiPostApply(t *testing.T) {
	reqs := apiServer(t, `{"ok":true}`)
	out, _, err := runBoth("api", "post", "/projects/P/repos/r/x", "--body", `{"a":1}`, "--apply")
	if err != nil || out != `{"ok":true}`+"\n" {
		t.Fatalf("%q %v", out, err)
	}
	f := t.TempDir() + "/b.json"
	os.WriteFile(f, []byte("{\"b\":2}\n"), 0o600)
	if _, _, err := runBoth("api", "put", "/projects/P/repos/r/x", "--body-file", f, "--apply"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runBoth("api", "delete", "/projects/P/repos/r/x", "--apply"); err != nil {
		t.Fatal(err)
	}
	r := apiOnly(*reqs)
	if len(r) != 3 || r[0].method != "POST" || r[0].body != `{"a":1}` || r[1].method != "PUT" || r[1].body != `{"b":2}` ||
		r[2].method != "DELETE" || r[2].body != "" || r[0].path != "/rest/api/1.0/projects/P/repos/r/x" {
		t.Fatalf("%+v", r)
	}
	// a body that is not JSON is refused before anything is sent
	before := len(apiOnly(*reqs))
	if _, _, err := runBoth("api", "post", "/x", "--body", "not json", "--apply"); !isExit2(err) || len(apiOnly(*reqs)) != before {
		t.Fatalf("%v", err)
	}
}
