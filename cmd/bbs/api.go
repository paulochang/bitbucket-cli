package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

// defaultMaxBytes is what api get prints at most (64 KB, the sibling jira CLI's default).
const defaultMaxBytes = 64 * 1024

func init() {
	register(cmd{name: "api", order: 85, usage: `api get PATH [--max-bytes N (default 65536, 0 = all)]   GET any REST path and print the body as sent; PATH is /rest/... or relative to /rest/api/1.0 (/projects/P/repos), ?k=v goes in PATH; stops at --max-bytes and says "more: --max-bytes" on stderr
api post|put|delete PATH [--body JSON | --body-file PATH|-] [--apply]   send a write to any REST path (JSON body optional); dry run: "would POST PATH (N bytes)"; prints the response body, or {"ok":true} when empty   (write)`, run: apiMain})
}

func apiMain(args []string) error {
	return dispatch("api", subs{
		"get":    apiGet,
		"post":   func(a []string) error { return apiWrite("POST", a) },
		"put":    func(a []string) error { return apiWrite("PUT", a) },
		"delete": func(a []string) error { return apiWrite("DELETE", a) },
	}, args)
}

var apiSchemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// apiPath turns PATH into the request path and query. A path starting with
// /rest/ is used as given; any other path is relative to /rest/api/1.0, the
// root the other commands use, with or without its leading slash. Absolute URLs
// (scheme:, //host), "." and ".." segments (also percent-encoded), backslashes,
// "#" and control characters are usage errors, so the token only ever goes to
// the configured base and never outside /rest/.
func apiPath(s string) (string, url.Values, error) {
	bad := func(why string) error { return usageError("api: " + why + ": " + s) }
	switch {
	case s == "":
		return "", nil, usageError("api: expected PATH")
	case strings.HasPrefix(s, "//") || apiSchemeRe.MatchString(s):
		return "", nil, bad("PATH must not be an absolute URL (the token only goes to the configured server)")
	case strings.ContainsAny(s, `\#`):
		return "", nil, bad(`"\" and "#" are not allowed`)
	}
	pathPart, rawQuery, _ := strings.Cut(s, "?")
	if strings.Contains(pathPart, ";") {
		return "", nil, bad(`";" is not allowed in the path`)
	}
	if !strings.HasPrefix(pathPart, "/") {
		pathPart = "/" + pathPart
	}
	if !strings.HasPrefix(pathPart, "/rest/") {
		pathPart = client.API + pathPart
	}
	dec, err := url.PathUnescape(pathPart)
	if err != nil {
		return "", nil, bad("bad percent-escape in the path")
	}
	if strings.Contains(dec, `\`) {
		return "", nil, bad(`"\" (also %5c) is not allowed`)
	}
	for _, r := range dec {
		if r < 0x20 || r == 0x7f {
			return "", nil, bad("control characters are not allowed")
		}
	}
	for _, seg := range strings.Split(dec[1:], "/") {
		if seg == "." || seg == ".." {
			return "", nil, bad(`"." and ".." segments are not allowed`)
		}
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", nil, bad("bad query string")
	}
	return pathPart, q, nil
}

func apiGet(args []string) error {
	fs, c := newFlags("api get")
	maxBytes := fs.Int("max-bytes", defaultMaxBytes, "print at most N bytes (0 = all)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("api get: expected exactly one PATH")
	}
	if *maxBytes < 0 {
		return usageError("api get: --max-bytes must not be negative")
	}
	path, q, err := apiPath(pos[0])
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	data, err := cl.Raw("GET", path, q, nil)
	if err != nil {
		return err
	}
	out := data
	if *maxBytes > 0 && len(out) > *maxBytes {
		cut := *maxBytes
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut-- // don't split a multi-byte character
		}
		out = out[:cut]
		fmt.Fprintf(os.Stderr, "more: --max-bytes: printed %d of %d bytes; raise it, or 0 for all\n", len(out), len(data))
	}
	fmt.Println(strings.TrimRight(string(out), "\n"))
	return nil
}

func apiWrite(method string, args []string) error {
	fs, c := newFlags("api " + strings.ToLower(method))
	applyFlag(fs, c)
	text := fs.String("body", "", "JSON request body")
	file := fs.String("body-file", "", "read the JSON request body from a file (- for stdin)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("api " + strings.ToLower(method) + ": expected exactly one PATH")
	}
	path, q, err := apiPath(pos[0])
	if err != nil {
		return err
	}
	body, err := readBody(*text, *file, "--body", "--body-file", "")
	if err != nil {
		return err
	}
	if body != "" && !json.Valid([]byte(body)) {
		return usageError("api: the body is not valid JSON")
	}
	if !c.apply {
		shown := path
		if len(q) > 0 {
			shown += "?" + q.Encode()
		}
		what := method + " " + shown
		if body != "" {
			what += " (" + strconv.Itoa(len(body)) + " bytes)"
		}
		return c.would(what)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var payload []byte
	if body != "" {
		payload = []byte(body)
	}
	data, err := cl.Raw(method, path, q, payload)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		fmt.Println(`{"ok":true}`)
		return nil
	}
	fmt.Println(strings.TrimRight(string(data), "\n"))
	return nil
}
