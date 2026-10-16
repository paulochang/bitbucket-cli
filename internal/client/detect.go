package client

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Base returns the base URL including the server's context path, detecting it
// on first use and caching the result (see config.CachePath).
func (c *Client) Base() (string, error) {
	if c.base != "" {
		return c.base, nil
	}
	cache := c.loadCache()
	if b := cache[c.URL]; b != "" {
		c.base = b
		return b, nil
	}
	b, ok := c.detect()
	c.base = b
	if ok { // a failed detection (network error, 5xx) is not cached: retry next run
		cache[c.URL] = b
		c.saveCache(cache)
	}
	return c.base, nil
}

// detect probes for the REST API: the URL as given, then the root redirect's
// path, then /git and /bitbucket. ok is false when no probe succeeded, in which
// case the URL as given is returned for this run only.
func (c *Client) detect() (base string, ok bool) {
	ok, err := c.probe(c.URL)
	if ok {
		return c.URL, true
	}
	if err != nil { // transport error: every other probe targets the same host
		return c.URL, false
	}
	var cands []string
	loc, err := c.rootRedirect()
	if err != nil {
		return c.URL, false
	}
	if loc != "" {
		cands = append(cands, loc)
	}
	cands = append(cands, c.URL+"/git", c.URL+"/bitbucket")
	seen := map[string]bool{c.URL: true}
	for _, cand := range cands {
		if seen[cand] {
			continue
		}
		seen[cand] = true
		ok, err := c.probe(cand)
		if ok {
			return cand, true
		}
		if err != nil {
			return c.URL, false
		}
	}
	return c.URL, false
}

// sameOrigin reports whether u has the same scheme and host:port as the configured URL.
func (c *Client) sameOrigin(u string) bool {
	a, err := url.Parse(c.URL)
	if err != nil {
		return false
	}
	b, err := url.Parse(u)
	if err != nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (c *Client) noRedirect() *http.Client {
	hc := *c.HTTP
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &hc
}

// probe reports whether base serves the REST API (200, or 401/403 = exists but denied).
// It never sends the token to a host other than the configured one.
// A non-nil error means a transport-level failure (host unreachable, timeout).
func (c *Client) probe(base string) (bool, error) {
	if !c.sameOrigin(base) {
		return false, nil
	}
	req, err := http.NewRequest("GET", base+API+"/application-properties", nil)
	if err != nil {
		return false, nil
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.noRedirect().Do(req)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	if u := resp.Header.Get("X-AUSERNAME"); u != "" {
		c.username = u
	}
	return resp.StatusCode == 200 || resp.StatusCode == 401 || resp.StatusCode == 403, nil
}

// rootRedirect returns scheme://host/<path> from the Location of GET <URL>/ ("" if none).
func (c *Client) rootRedirect() (string, error) {
	req, err := http.NewRequest("GET", c.URL+"/", nil)
	if err != nil {
		return "", nil
	}
	resp, err := c.noRedirect().Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", nil
	}
	base, err := url.Parse(c.URL + "/")
	if err != nil {
		return "", nil
	}
	u, err := base.Parse(loc)
	if err != nil {
		return "", nil
	}
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		return "", nil
	}
	cand := u.Scheme + "://" + u.Host + p
	if !c.sameOrigin(cand) {
		return "", nil // never follow the root to another host (e.g. an SSO IdP)
	}
	return cand, nil
}

func (c *Client) loadCache() map[string]string {
	m := map[string]string{}
	if c.CachePath != "" {
		if b, err := os.ReadFile(c.CachePath); err == nil {
			_ = json.Unmarshal(b, &m)
		}
	}
	if m == nil {
		m = map[string]string{}
	}
	return m
}

func (c *Client) saveCache(m map[string]string) {
	if c.CachePath == "" {
		return
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(c.CachePath), 0o700) == nil {
		_ = os.WriteFile(c.CachePath, b, 0o600)
	}
}
