package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDetectNeverSendsTokenToForeignHost(t *testing.T) {
	foreignAuth := false
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			foreignAuth = true
		}
		w.WriteHeader(401)
	}))
	defer foreign.Close()
	root := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, foreign.URL+"/sso", http.StatusFound)
			return
		}
		w.WriteHeader(404)
	}))
	defer root.Close()

	c := newClient(t, root.URL)
	if _, err := c.Base(); err != nil {
		t.Fatal(err)
	}
	if foreignAuth {
		t.Fatal("foreign host received the Authorization header")
	}
	if strings.Contains(c.base, foreign.URL) {
		t.Fatalf("base = %s, want the configured host", c.base)
	}
	if data, _ := os.ReadFile(c.CachePath); strings.Contains(string(data), foreign.URL) {
		t.Fatalf("foreign URL cached: %s", data)
	}
}

func TestFailedDetectionNotCached(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close() // connection refused
	c := newClient(t, url)
	b, err := c.Base()
	if err != nil || b != url {
		t.Fatalf("base = %q, %v; want URL as given", b, err)
	}
	if _, err := os.Stat(c.CachePath); err == nil {
		t.Fatal("cache written after failed detection")
	}

	// A later run against a working server detects and caches.
	var hits []string
	srv := ctxServer(&hits)
	defer srv.Close()
	c2 := newClient(t, srv.URL)
	b, _ = c2.Base()
	if b != srv.URL+"/git" {
		t.Fatalf("base = %q", b)
	}
	if data, _ := os.ReadFile(c2.CachePath); !strings.Contains(string(data), srv.URL+"/git") {
		t.Fatalf("cache = %s", data)
	}
}

func TestGetPagedErrorsWhenNotAdvancing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"values":[1],"isLastPage":false}`))
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	_, _, err := c.GetPaged("/x", nil, 0, 0)
	if err == nil || !strings.Contains(err.Error(), "did not advance paging (start 0)") {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorTruncatesOnRuneBoundary(t *testing.T) {
	// 199 ASCII bytes then a 3-byte rune straddling byte 200.
	raw := strings.Repeat("a", 199) + strings.Repeat("€", 5)
	msg := (&Error{Status: 500, Raw: raw}).Error()
	if !utf8.ValidString(msg) {
		t.Fatalf("invalid UTF-8: %q", msg)
	}
	if !strings.HasSuffix(msg, "...") {
		t.Fatalf("not truncated: %q", msg)
	}
}

type c2CountRT struct{ n int }

func (r *c2CountRT) RoundTrip(*http.Request) (*http.Response, error) {
	r.n++
	return nil, errors.New("blackholed")
}

func TestDetectStopsAfterTransportError(t *testing.T) {
	c := newClient(t, "http://127.0.0.1:1")
	rt := &c2CountRT{}
	c.HTTP.Transport = rt
	b, ok := c.detect()
	if ok || b != c.URL {
		t.Fatalf("detect = %q, %v", b, ok)
	}
	if rt.n != 1 {
		t.Fatalf("%d attempts after a transport error, want 1", rt.n)
	}
}
