package client

import (
	"encoding/json"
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
