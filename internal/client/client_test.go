package client

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/config"
)

func newClient(t *testing.T, url string) *Client {
	t.Helper()
	c, err := New(&config.Config{URL: url, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	c.CachePath = filepath.Join(t.TempDir(), "cache.json")
	c.Writes = true
	return c
}

// ctxServer serves the API only under /git and redirects / to /git/.
func ctxServer(hits *[]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits = append(*hits, r.URL.Path)
		switch {
		case r.URL.Path == "/":
			http.Redirect(w, r, "/git/", http.StatusFound)
		case r.URL.Path == "/git/rest/api/1.0/application-properties":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(401)
				return
			}
			w.Header().Set("X-AUSERNAME", "alice.example")
			w.Write([]byte(`{"version":"8.19.29"}`))
		default:
			w.WriteHeader(404)
		}
	}))
}

func TestDetectContextPathAndCache(t *testing.T) {
	var hits []string
	srv := ctxServer(&hits)
	defer srv.Close()
	c := newClient(t, srv.URL)
	b, err := c.Base()
	if err != nil || b != srv.URL+"/git" {
		t.Fatalf("base %q err %v", b, err)
	}
	if u, err := c.Username(); err != nil || u != "alice.example" {
		t.Fatalf("user %q %v", u, err)
	}
	data, _ := os.ReadFile(c.CachePath)
	if !strings.Contains(string(data), srv.URL+"/git") {
		t.Fatalf("cache: %s", data)
	}
	// second client with same cache: no probing at all
	hits = nil
	c2 := newClient(t, srv.URL)
	c2.CachePath = c.CachePath
	if b, _ := c2.Base(); b != srv.URL+"/git" || len(hits) != 0 {
		t.Fatalf("base %q hits %v", b, hits)
	}
}

func TestURLAlreadyHasContextPath(t *testing.T) {
	var hits []string
	srv := ctxServer(&hits)
	defer srv.Close()
	c := newClient(t, srv.URL+"/git")
	var out map[string]any
	if err := c.Get(API+"/application-properties", nil, &out); err != nil || out["version"] != "8.19.29" {
		t.Fatalf("%v %v", out, err)
	}
	for _, h := range hits {
		if h == "/" {
			t.Fatal("should not have probed root")
		}
	}
}

func TestDetectFallbackWithoutLocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bitbucket/rest/api/1.0/application-properties" {
			w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	if b, _ := c.Base(); b != srv.URL+"/bitbucket" {
		t.Fatal(b)
	}
}

func TestPaging(t *testing.T) {
	const total = 250
	var limits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		limits = append(limits, r.URL.Query().Get("limit"))
		if limit > 100 {
			limit = 100
		}
		var vals []int
		for i := start; i < start+limit && i < total; i++ {
			vals = append(vals, i)
		}
		last := start+limit >= total
		json.NewEncoder(w).Encode(map[string]any{"values": vals, "isLastPage": last, "nextPageStart": start + limit})
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL

	vals, next, err := c.GetPaged("/x", nil, 0, 0)
	if err != nil || len(vals) != total || next != nil {
		t.Fatalf("all: %d %v %v", len(vals), next, err)
	}
	limits = nil
	vals, next, err = c.GetPaged("/x", nil, 150, 10)
	if err != nil || len(vals) != 150 || next == nil || *next != 160 {
		t.Fatalf("limit: %d %v %v", len(vals), next, err)
	}
	if strings.Join(limits, ",") != "100,50" {
		t.Fatalf("limits %v", limits)
	}
	vals, next, _ = c.GetPaged("/x", nil, 25, 240)
	if len(vals) != 10 || next != nil {
		t.Fatalf("tail: %d %v", len(vals), next)
	}
}

func TestErrorFormatting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/html" {
			w.WriteHeader(502)
			w.Write([]byte("<html>bad gateway</html>"))
			return
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"errors":[{"context":null,"message":"Repository x does not exist.","exceptionName":"E"},{"message":"second"}]}`))
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	err := c.Get("/nope", nil, nil)
	if err == nil || err.Error() != "bitbucket: HTTP 404: Repository x does not exist.; second" {
		t.Fatal(err)
	}
	err = c.Get("/html", nil, nil)
	if err == nil || err.Error() != "bitbucket: HTTP 502: bad gateway" {
		t.Fatal(err)
	}
}

func TestWriteHelpers(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 100)
		n, _ := r.Body.Read(b)
		got = append(got, r.Method+" "+string(b[:n]))
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	var out map[string]any
	if err := c.Post("/a", map[string]int{"n": 1}, &out); err != nil || out["ok"] != true {
		t.Fatal(err)
	}
	c.Put("/a", map[string]int{"n": 2}, nil)
	c.Delete("/a", nil, nil)
	if strings.Join(got, "|") != `POST {"n":1}|PUT {"n":2}|DELETE ` {
		t.Fatal(got)
	}
}

func TestNotFoundHTMLAndPlainAccept(t *testing.T) {
	var accept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/application-properties") {
			w.Write([]byte(`{}`))
			return
		}
		accept = r.Header.Get("Accept")
		if strings.HasSuffix(r.URL.Path, "/ok") {
			w.Write([]byte("hi"))
			return
		}
		w.WriteHeader(404)
		w.Write([]byte("<html><title>404 Unknown Reason</title><h1>Unknown Reason</h1><p>The requested URL was not found on this server.</p></html>"))
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	if s, err := c.GetPlain(API+"/ok", nil); err != nil || s != "hi" || accept != "text/plain" {
		t.Fatal(s, err, accept)
	}
	for path, want := range map[string]string{
		API + "/projects/ZETA/repos/x/pull-requests/99999": "bitbucket: HTTP 404: PR 99999 not found in ZETA/x",
		API + "/projects/ZETA/repos/nope/branches":         "bitbucket: HTTP 404: not found: ZETA/nope",
		API + "/whatever": "bitbucket: HTTP 404: not found: " + API + "/whatever",
	} {
		_, err := c.GetText(path, nil)
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v want %q", path, err, want)
		}
	}
}

// statusServer answers every request with one fixed status and body.
func statusServer(status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func TestError401Hint(t *testing.T) {
	const rejected = "bitbucket: HTTP 401: token rejected (expired or revoked?) — create a new one under Profile → Manage account → HTTP access tokens"
	for name, body := range map[string]string{
		"html":  "<html><head><title>Unauthorized</title></head><body>Sign in</body></html>",
		"empty": "",
	} {
		srv := statusServer(401, body)
		c := newClient(t, srv.URL)
		c.base = srv.URL
		if err := c.Get("/x", nil, nil); err == nil || err.Error() != rejected {
			t.Errorf("%s: %v", name, err)
		}
		srv.Close()
	}
	// A JSON 401 is a permission error: the server's text stays.
	srv := statusServer(401, `{"errors":[{"message":"You are not permitted to edit this comment.","exceptionName":"com.atlassian.bitbucket.AuthorisationException"}]}`)
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	err := c.Get("/x", nil, nil)
	if err == nil || err.Error() != "bitbucket: HTTP 401: You are not permitted to edit this comment." {
		t.Fatal(err)
	}
	var e *Error
	if !errors.As(err, &e) || len(e.Exceptions) != 1 || e.Exceptions[0] != "com.atlassian.bitbucket.AuthorisationException" {
		t.Fatalf("%+v", e)
	}
}

func TestErrorHTMLStatusLine(t *testing.T) {
	page := `<!DOCTYPE html><html><head><title>400 Unknown Reason</title></head><body><h2>HTTP ERROR 400 Unknown Reason</h2>` +
		`<table><tr><th>URI:</th><td>/git/rest/api/1.0/x</td></tr><tr><th>STATUS:</th><td>400</td></tr></table></body></html>`
	srv := statusServer(400, page)
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	if err := c.Get("/x", nil, nil); err == nil || err.Error() != "bitbucket: HTTP 400: Bad Request" {
		t.Fatal(err)
	}
}

func TestErrorCommentNotFound(t *testing.T) {
	srv := statusServer(404, "<html><body>404 Not Found</body></html>")
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	err := c.Get("/rest/api/1.0/projects/ACME/repos/acme-site/pull-requests/4711/comments/9", nil, nil)
	if err == nil || err.Error() != "bitbucket: HTTP 404: comment #9 not found in PR 4711" {
		t.Fatal(err)
	}
	err = c.Get("/rest/api/1.0/projects/ACME/repos/acme-site/pull-requests/4711", nil, nil)
	if err == nil || err.Error() != "bitbucket: HTTP 404: PR 4711 not found in ACME/acme-site" {
		t.Fatal(err)
	}
}

func TestUsernameAnonymous(t *testing.T) {
	srv := statusServer(200, `{"version":"8.19.29"}`) // no X-AUSERNAME: the token was ignored
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	c.TokenFrom = "BITBUCKET_TOKEN"
	_, err := c.Username()
	want := "bitbucket: the request was treated as anonymous: the token from BITBUCKET_TOKEN was sent but not accepted (expired or revoked?)"
	if err == nil || err.Error() != want {
		t.Fatal(err)
	}
}

// Prevents: a write method leaving the client when the command did not pass --apply.
func TestWritesBlockedWithoutApply(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/application-properties") {
			hits++
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.Writes = false
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		err := c.Do(m, "/rest/api/1.0/x", nil, map[string]any{}, nil)
		if err == nil || !strings.HasPrefix(err.Error(), "internal: write blocked without --apply ("+m+" ") {
			t.Errorf("%s: %v", m, err)
		}
	}
	if _, err := c.Raw("DELETE", "/rest/api/1.0/x", nil, nil); err == nil {
		t.Error("Raw DELETE not blocked")
	}
	if hits != 0 {
		t.Fatalf("%d request(s) sent", hits)
	}
	if err := c.Get("/rest/api/1.0/x", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.ReadPost("/rest/search/latest/search", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	c.Writes = true
	if err := c.Post("/rest/api/1.0/x", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Fatalf("hits %d, want 3 (GET, read POST, allowed POST)", hits)
	}
}
