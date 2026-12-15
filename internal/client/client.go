// Package client is a minimal Bitbucket Server/Data Center REST client.
package client

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/paulochang/bitbucket-cli/internal/config"
)

var htmlTag = regexp.MustCompile(`(?s)<[^>]*>`)

// API is the core REST prefix; pass paths like client.API+"/projects".
const API = "/rest/api/1.0"

type Client struct {
	URL       string // configured URL (may lack the context path)
	Token     string
	TokenFrom string // where Token came from, for error messages
	CachePath string // where the detected base is cached ("" disables)
	HTTP      *http.Client
	// Writes allows POST, PUT, DELETE and other non-read methods. The commands set it
	// from --apply; without it a write is an internal error and nothing is sent.
	Writes bool

	base     string // resolved base incl. context path
	username string // from X-AUSERNAME
}

// Error is a parsed Bitbucket error response.
type Error struct {
	Status   int
	Messages []string
	// Exceptions holds each errors[].exceptionName, so callers can tell error kinds apart.
	Exceptions []string
	Raw        string
	Path       string // request path (for "not found" context)
	// TokenFrom names the token's source ("BITBUCKET_TOKEN" or a config file path), for the 401 hint.
	TokenFrom string
	// Redirect is a 3xx response's target without query or fragment ("" = no Location header).
	Redirect string
	// User is set on a JSON-less 401/403 to a write when the token works (a GET
	// answered with X-AUSERNAME): the token is valid, the action is not permitted.
	User string
}

var (
	prCommentPathRe = regexp.MustCompile(`/pull-requests/(\d+)/(?:comments|blocker-comments)/(\d+)`)
	prPathRe        = regexp.MustCompile(`/projects/([^/]+)/repos/([^/]+)/pull-requests/(\d+)`)
	attachPathRe    = regexp.MustCompile(`/projects/([^/]+)/repos/([^/]+)/attachments/(\d+)`)
	repoPathRe      = regexp.MustCompile(`/projects/([^/]+)/repos/([^/]+)`)
)

// notFound describes what a bare (non-JSON) 404 was about, from the request path.
func notFound(path string) string {
	if m := prCommentPathRe.FindStringSubmatch(path); m != nil {
		return fmt.Sprintf("comment #%s not found in PR %s", m[2], m[1])
	}
	if m := prPathRe.FindStringSubmatch(path); m != nil {
		return fmt.Sprintf("PR %s not found in %s/%s", m[3], m[1], m[2])
	}
	if m := attachPathRe.FindStringSubmatch(path); m != nil {
		return fmt.Sprintf("attachment %s not found in %s/%s", m[3], m[1], m[2])
	}
	if m := repoPathRe.FindStringSubmatch(path); m != nil {
		return fmt.Sprintf("not found: %s/%s", m[1], m[2])
	}
	if i := strings.Index(path, "/rest/"); i >= 0 {
		path = path[i:]
	}
	return "not found: " + path
}

// statusLineText turns the stripped text of an error page that starts with
// "NNN " into the status text ("400 Unknown Reason ..." -> "Bad Request"). A
// detail after the status line is kept ("409 Conflict: repository is archived"
// -> "Conflict: repository is archived"); the page's boilerplate is dropped. A
// non-standard code has no status text, so msg is returned unchanged.
func statusLineText(status int, msg string) string {
	label := http.StatusText(status)
	if label == "" {
		return msg
	}
	rest := strings.TrimPrefix(msg, strconv.Itoa(status)+" ")
	for _, p := range []string{"Unknown Reason", label} {
		if after, ok := strings.CutPrefix(rest, p); ok {
			if detail, ok := strings.CutPrefix(after, ":"); ok && strings.TrimSpace(detail) != "" {
				return label + ": " + strings.TrimSpace(detail)
			}
			break
		}
	}
	return label
}

func (e *Error) Error() string {
	if e.Status >= 300 && e.Status < 400 {
		if e.Redirect == "" {
			return fmt.Sprintf("bitbucket: HTTP %d: redirected (no Location header)", e.Status)
		}
		return fmt.Sprintf("bitbucket: HTTP %d: redirected to %s", e.Status, e.Redirect)
	}
	parts := e.Messages
	if len(parts) == 0 && e.Status == 404 && e.Path != "" && strings.Contains(e.Raw, "<") {
		return "bitbucket: HTTP 404: " + notFound(e.Path)
	}
	if len(parts) == 0 && e.User != "" {
		return fmt.Sprintf("bitbucket: HTTP %d: forbidden: the token for %s lacks permission for this (repo admin?)", e.Status, e.User)
	}
	if len(parts) == 0 && e.Status == 401 {
		return "bitbucket: HTTP 401: token rejected (expired or revoked?)" + e.tokenSource() + " — create a new one under Profile → Manage account → HTTP access tokens"
	}
	if len(parts) == 0 {
		msg := strings.Join(strings.Fields(htmlTag.ReplaceAllString(e.Raw, " ")), " ")
		if strings.Contains(e.Raw, "<") && strings.HasPrefix(msg, strconv.Itoa(e.Status)+" ") {
			msg = statusLineText(e.Status, msg) // Bitbucket's "400 Unknown Reason ..." pages
		}
		if len(msg) > 200 {
			cut := 200
			for cut > 0 && !utf8.RuneStart(msg[cut]) {
				cut-- // don't split a multi-byte character
			}
			msg = msg[:cut] + "..."
		}
		parts = []string{msg}
	}
	return fmt.Sprintf("bitbucket: HTTP %d: %s", e.Status, strings.Join(parts, "; "))
}

// tokenSource renders " (token from X)" for the 401 hint; it never contains the token.
func (e *Error) tokenSource() string {
	switch {
	case e.TokenFrom == "":
		return ""
	case e.TokenFrom == "BITBUCKET_TOKEN":
		return " (token from BITBUCKET_TOKEN)"
	case e.TokenFrom == "stdin":
		return " (token from stdin)"
	case e.TokenFrom == config.TokenFromKeychain:
		return " (token from " + e.TokenFrom + ")"
	}
	return " (token from config file " + e.TokenFrom + ")"
}

// refuseRedirect makes an http.Client hand back a 3xx response instead of following it:
// a followed redirect would replay a write as a GET or send the request to another host.
func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// redirectTarget is the Location of a 3xx response resolved against the request URL,
// reduced to scheme://host/path (no userinfo, query or fragment).
func redirectTarget(req *http.Request, resp *http.Response) string {
	loc := resp.Header.Get("Location")
	if loc == "" {
		return ""
	}
	u, err := req.URL.Parse(loc)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

func New(cfg *config.Config) (*Client, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("no Bitbucket URL configured (set BITBUCKET_URL)")
	}
	if cfg.Token == "" {
		return nil, fmt.Errorf("no credentials configured (run Bitbucket Setup or bbs login --token-stdin, or set BITBUCKET_TOKEN)")
	}
	tlsCfg := &tls.Config{InsecureSkipVerify: cfg.Insecure}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificates found in %s", cfg.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	return &Client{
		URL:       strings.TrimRight(cfg.URL, "/"),
		Token:     cfg.Token,
		TokenFrom: cfg.TokenFrom,
		CachePath: config.CachePath(),
		HTTP: &http.Client{
			Timeout:       60 * time.Second,
			Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, TLSClientConfig: tlsCfg},
			CheckRedirect: refuseRedirect,
		},
	}, nil
}

// Do sends a JSON request. body and out may be nil. path starts with /rest/.
func (c *Client) Do(method, path string, query url.Values, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	data, err := c.request(method, path, query, rdr, body != nil, "application/json", false)
	if err != nil {
		return err
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Get decodes a JSON GET response into out.
func (c *Client) Get(path string, query url.Values, out any) error {
	return c.Do("GET", path, query, nil, out)
}

// GetText returns a GET body as a string (for .diff and /raw/ endpoints).
func (c *Client) GetText(path string, query url.Values) (string, error) {
	data, err := c.request("GET", path, query, nil, false, "text/plain, */*", false)
	return string(data), err
}

// GetPlain is GetText with `Accept: text/plain` only. Bitbucket's /diff/{path}
// endpoints return JSON when */* is also accepted.
func (c *Client) GetPlain(path string, query url.Values) (string, error) {
	data, err := c.request("GET", path, query, nil, false, "text/plain", false)
	return string(data), err
}

// Post sends a JSON POST; body and out may be nil.
func (c *Client) Post(path string, body, out any) error { return c.Do("POST", path, nil, body, out) }

// Put sends a JSON PUT; body and out may be nil.
func (c *Client) Put(path string, body, out any) error { return c.Do("PUT", path, nil, body, out) }

// Delete sends a DELETE with an optional JSON body (some endpoints need one).
func (c *Client) Delete(path string, query url.Values, body any) error {
	return c.Do("DELETE", path, query, body, nil)
}

// ReadPost sends a POST that only reads (the search endpoint takes its query as
// a body). It is the one write-method call allowed without Writes.
func (c *Client) ReadPost(path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	data, err := c.request("POST", path, nil, bytes.NewReader(b), true, "application/json", true)
	if err != nil {
		return err
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Raw sends method to path with an optional pre-encoded JSON body and returns
// the response body untouched (the api passthrough). The path must start with /rest/.
func (c *Client) Raw(method, path string, query url.Values, body []byte) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	return c.request(method, path, query, rdr, body != nil, "application/json, text/plain;q=0.9", false)
}

// GetPaged fetches a paged endpoint, following nextPageStart until limit values
// are collected (limit 0 = all). next is non-nil when more results exist.
func (c *Client) GetPaged(path string, query url.Values, limit, start int) (values []json.RawMessage, next *int, err error) {
	const maxPage = 100
	for {
		size := maxPage
		if limit > 0 && limit-len(values) < size {
			size = limit - len(values)
		}
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("start", strconv.Itoa(start))
		q.Set("limit", strconv.Itoa(size))
		var page struct {
			Values        []json.RawMessage `json:"values"`
			IsLastPage    bool              `json:"isLastPage"`
			NextPageStart int               `json:"nextPageStart"`
		}
		if err = c.Get(path, q, &page); err != nil {
			return nil, nil, err
		}
		values = append(values, page.Values...)
		if page.IsLastPage || len(page.Values) == 0 {
			return values, nil, nil
		}
		if page.NextPageStart <= start {
			// Not the last page but no way forward: fail rather than truncate silently.
			return nil, nil, fmt.Errorf("bitbucket: server did not advance paging (start %d)", start)
		}
		start = page.NextPageStart
		if limit > 0 && len(values) >= limit {
			n := start
			return values, &n, nil
		}
	}
}

// Username returns the authenticated user name (X-AUSERNAME response header).
func (c *Client) Username() (string, error) {
	if c.username == "" {
		if _, err := c.request("GET", API+"/application-properties", nil, nil, false, "application/json", false); err != nil {
			return "", err
		}
	}
	if c.username == "" {
		// application-properties is open to anonymous callers, so a 200 without
		// X-AUSERNAME means the server ignored the token.
		return "", fmt.Errorf("bitbucket: the request was treated as anonymous: the token from %s was sent but not accepted (expired or revoked?)", c.TokenFrom)
	}
	return c.username, nil
}

func (c *Client) request(method, path string, query url.Values, body io.Reader, hasBody bool, accept string, readPost bool) ([]byte, error) {
	data, _, err := c.requestH(method, path, query, body, hasBody, accept, readPost)
	return data, err
}

func (c *Client) requestH(method, path string, query url.Values, body io.Reader, hasBody bool, accept string, readPost bool) ([]byte, http.Header, error) {
	if method != "GET" && method != "HEAD" && !c.Writes && !readPost {
		return nil, nil, fmt.Errorf("internal: write blocked without --apply (%s %s)", method, path)
	}
	base, err := c.Base()
	if err != nil {
		return nil, nil, err
	}
	u := base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		return nil, nil, err
	}
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Atlassian-Token", "no-check")
	return c.send(req, accept)
}

// GetBytes returns a GET body untouched together with the response headers (a
// file download: the caller reads Content-Type and Content-Disposition).
func (c *Client) GetBytes(path string, query url.Values) ([]byte, http.Header, error) {
	return c.requestH("GET", path, query, nil, false, "*/*", false)
}

func (c *Client) send(req *http.Request, accept string) ([]byte, http.Header, error) {
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", accept)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if u := resp.Header.Get("X-AUSERNAME"); u != "" {
		c.username = u
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode >= 300 {
		err := parseError(resp.StatusCode, data).(*Error)
		err.Path = req.URL.Path
		err.TokenFrom = c.TokenFrom
		if resp.StatusCode < 400 {
			err.Redirect = redirectTarget(req, resp)
		}
		if (resp.StatusCode == 401 || resp.StatusCode == 403) && len(err.Messages) == 0 && req.Method != "GET" && req.Method != "HEAD" {
			// The proxy strips the server's message, so tell a token that lacks
			// permission from one that fails: the GET probe says whether it works.
			if c.username == "" {
				c.request("GET", API+"/application-properties", nil, nil, false, "application/json", false)
			}
			err.User = c.username
		}
		return nil, nil, err
	}
	return data, resp.Header, nil
}

func parseError(status int, data []byte) error {
	e := &Error{Status: status, Raw: string(data)}
	var p struct {
		Errors []struct {
			Message       string `json:"message"`
			ExceptionName string `json:"exceptionName"`
		} `json:"errors"`
	}
	if json.Unmarshal(data, &p) == nil {
		for _, x := range p.Errors {
			if x.Message != "" {
				e.Messages = append(e.Messages, x.Message)
			}
			if x.ExceptionName != "" {
				e.Exceptions = append(e.Exceptions, x.ExceptionName)
			}
		}
	}
	return e
}
