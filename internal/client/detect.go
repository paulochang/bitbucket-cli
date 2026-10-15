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
	c.base = c.detect()
	cache[c.URL] = c.base
	c.saveCache(cache)
	return c.base, nil
}

// detect probes for the REST API: the URL as given, then the root redirect's
// path, then /git and /bitbucket. Falls back to the URL as given.
func (c *Client) detect() string {
	if c.probe(c.URL) {
		return c.URL
	}
	var cands []string
	if loc := c.rootRedirect(); loc != "" {
		cands = append(cands, loc)
	}
	cands = append(cands, c.URL+"/git", c.URL+"/bitbucket")
	seen := map[string]bool{c.URL: true}
	for _, cand := range cands {
		if seen[cand] {
			continue
		}
		seen[cand] = true
		if c.probe(cand) {
			return cand
		}
	}
	return c.URL
}

func (c *Client) noRedirect() *http.Client {
	hc := *c.HTTP
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &hc
}

// probe reports whether base serves the REST API (200, or 401/403 = exists but denied).
func (c *Client) probe(base string) bool {
	req, err := http.NewRequest("GET", base+API+"/application-properties", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.noRedirect().Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	if u := resp.Header.Get("X-AUSERNAME"); u != "" {
		c.username = u
	}
	return resp.StatusCode == 200 || resp.StatusCode == 401 || resp.StatusCode == 403
}

// rootRedirect returns scheme://host/<path> from the Location of GET <URL>/ ("" if none).
func (c *Client) rootRedirect() string {
	req, err := http.NewRequest("GET", c.URL+"/", nil)
	if err != nil {
		return ""
	}
	resp, err := c.noRedirect().Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		return ""
	}
	base, err := url.Parse(c.URL + "/")
	if err != nil {
		return ""
	}
	u, err := base.Parse(loc)
	if err != nil {
		return ""
	}
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + p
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
