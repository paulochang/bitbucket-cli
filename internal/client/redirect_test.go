package client

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/config"
)

// Prevents: a POST that gets a 302 being replayed as a GET (or to another host), or the target leaking its query.
func TestRedirectIsAnErrorNotFollowed(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "https://sso.example.com/login?token=SECRET&next=/x#frag", http.StatusFound)
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	err := c.Post("/rest/api/1.0/x", map[string]string{"a": "b"}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if got, want := err.Error(), "bitbucket: HTTP 302: redirected to https://sso.example.com/login"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, leak := range []string{"SECRET", "next=", "frag", "tok"} {
		if strings.Contains(strings.TrimPrefix(err.Error(), "bitbucket: HTTP 302: redirected to"), leak) {
			t.Errorf("error leaks %q: %v", leak, err)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("server saw %d requests, want exactly 1", n)
	}
}

// A relative Location is resolved against the request URL; a GET is refused too.
func TestRedirectRelativeLocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/git/login?next=1", http.StatusMovedPermanently)
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	c.base = srv.URL
	err := c.Get("/rest/api/1.0/x", nil, nil)
	if err == nil || err.Error() != "bitbucket: HTTP 301: redirected to "+srv.URL+"/git/login" {
		t.Fatalf("%v", err)
	}
}

// Prevents: the main client following redirects for any request (the client is built by New).
func TestNewClientDoesNotFollowRedirects(t *testing.T) {
	c, err := New(&config.Config{URL: "http://x", Token: "t"})
	if err != nil || c.HTTP.CheckRedirect == nil {
		t.Fatal("CheckRedirect must be set")
	}
}

// Prevents: a 401 that doesn't say which token was rejected.
func TestError401NamesTokenSource(t *testing.T) {
	for from, want := range map[string]string{
		"BITBUCKET_TOKEN":           " (token from BITBUCKET_TOKEN)",
		"/home/u/.config/bb/c.json": " (token from config file /home/u/.config/bb/c.json)",
		"":                          "",
	} {
		srv := statusServer(401, "")
		c, _ := New(&config.Config{URL: srv.URL, Token: "SECRETVALUE", TokenFrom: from})
		c.base = srv.URL
		err := c.Get("/x", nil, nil)
		wantMsg := "bitbucket: HTTP 401: token rejected (expired or revoked?)" + want + " — create a new one under Profile → Manage account → HTTP access tokens"
		if err == nil || err.Error() != wantMsg {
			t.Errorf("from %q: got %v\nwant %s", from, err, wantMsg)
		}
		srv.Close()
	}
}
