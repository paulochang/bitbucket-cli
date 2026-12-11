package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "file", order: 70, usage: "file cat [PROJ/repo] PATH [--at REF] [--lines A:B] [-n|--numbers]   raw file text (--numbers numbers lines)\n" +
		"file ls [PROJ/repo] [PATH] [--at REF] [-r|--recursive] [-l|--long]   one level (default all), dirs end in '/'; --recursive = all files (full paths, default cap 1000); --long = sizes; one positional is a PATH inside a clone\n" +
		"file find [PROJ/repo] PATTERN [--at REF]   glob (*, **, ?) or substring over all file paths (default cap 200)", run: fileMain})
}

func fileMain(args []string) error {
	return dispatch("file", subs{"cat": fileCat, "ls": fileLs, "find": fileFind}, args)
}

func atQuery(at string) url.Values {
	q := url.Values{}
	if at != "" {
		q.Set("at", at)
	}
	return q
}

// parseLines parses "A:B", "A:", ":B" or "A" (1-based, inclusive) into lo,hi; hi 0 = to the end.
func parseLines(s string) (lo, hi int, err error) {
	bad := usageError("--lines: expected A:B, A: or :B (1-based, inclusive), got " + s)
	a, b, found := strings.Cut(s, ":")
	lo = 1
	if a != "" {
		if lo, err = strconv.Atoi(a); err != nil || lo < 1 {
			return 0, 0, bad
		}
	}
	if !found {
		return lo, lo, nil
	}
	if b != "" {
		if hi, err = strconv.Atoi(b); err != nil || hi < lo {
			return 0, 0, bad
		}
	}
	return lo, hi, nil
}

func isBinary(s string) bool {
	if len(s) > 8192 {
		s = s[:8192]
	}
	return strings.IndexByte(s, 0) >= 0
}

// sliceLines returns lines lo..hi (hi 0 = end) of text, optionally numbered, each newline-terminated.
func sliceLines(text string, lo, hi int, number bool) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if hi == 0 || hi > len(lines) {
		hi = len(lines)
	}
	if lo > len(lines) {
		return ""
	}
	var b strings.Builder
	for i := lo; i <= hi; i++ {
		if number {
			b.WriteString(strconv.Itoa(i) + "\t")
		}
		b.WriteString(lines[i-1] + "\n")
	}
	return b.String()
}

// countLines is the number of lines in text (0 for an empty file).
func countLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}

func fileCat(args []string) error {
	fs, c := newFlags("file cat")
	at := fs.String("at", "", "branch, tag or commit (default: default branch)")
	lines := fs.String("lines", "", "only lines A:B (1-based, inclusive; A: or :B allowed)")
	var num bool
	fs.BoolVar(&num, "n", false, "short for --numbers")
	fs.BoolVar(&num, "numbers", false, "prefix line numbers")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, rest, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	lo, hi := 0, 0
	if *lines != "" {
		if lo, hi, err = parseLines(*lines); err != nil {
			return err
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	path := cleanPath(rest[0])
	text, err := cl.GetText(r.base()+"/raw/"+escPath(path), atQuery(*at))
	if err != nil {
		return explainCatError(cl, r, path, *at, err)
	}
	structured := c.json || c.raw // /raw/ has no JSON wrapper, so --json and --raw are the same object
	if isBinary(text) {
		if structured {
			return printFileJSON(map[string]any{"path": path, "at": *at, "binary": true, "size": len(text)})
		}
		fmt.Printf("(binary, %d bytes)\n", len(text))
		return nil
	}
	if *lines != "" || num {
		if lo == 0 {
			lo = 1
		}
		if n := countLines(text); *lines != "" && lo > n {
			notice := fmt.Sprintf("(file has %d lines)", n)
			text = ""
			if structured {
				fmt.Fprintln(os.Stderr, notice)
			} else {
				fmt.Println(notice)
				return nil
			}
		} else {
			text = sliceLines(text, lo, hi, num)
		}
	}
	if structured {
		return printFileJSON(map[string]any{"path": path, "at": *at, "content": text})
	}
	_, err = os.Stdout.WriteString(text)
	return err
}

// printFileJSON prints v as compact JSON without pruning: "at" is "" for the
// default branch and "content" may be empty, and both keys must stay present.
func printFileJSON(v any) error {
	return writeJSON(v)
}

// explainCatError turns a failed /raw/ GET into a useful message. The server
// answers a bare HTML 404 for a missing file, repo, project and ref alike, so a
// 404 without a server message is disambiguated by probing the repo and the ref.
// Errors carrying a server message are returned as they are.
func explainCatError(cl *client.Client, r repo, path, at string, err error) error {
	var ae *client.Error
	if !errors.As(err, &ae) || ae.Status != 404 || len(ae.Messages) > 0 {
		return err
	}
	var discard json.RawMessage
	if perr := cl.Get(r.base(), nil, &discard); perr != nil {
		return perr // unknown repo or project
	}
	if at != "" {
		q := url.Values{"until": {at}, "limit": {"1"}}
		if perr := cl.Get(r.base()+"/commits", q, &discard); perr != nil {
			var pe *client.Error
			if errors.As(perr, &pe) && (pe.Status == 404 || pe.Status == 400) && len(pe.Messages) == 0 {
				return fmt.Errorf("ref %s not found in %s/%s", at, r.proj, r.slug)
			}
			return perr
		}
	}
	return fmt.Errorf("%s not found at %s", path, orDefault(at, "default branch"))
}

// sizeFlag/limit helpers: limit -1 means "mode default".
func fileFlags(name, limitHelp string) (*flag.FlagSet, *common, *string, *int, *int) {
	fs, c := newFlags(name)
	at := fs.String("at", "", "branch, tag or commit (default: default branch)")
	limit := fs.Int("limit", -1, limitHelp)
	start := fs.Int("start", 0, "offset to start from")
	return fs, c, at, limit, start
}

func fileLs(args []string) error {
	fs, c, at, limit, start := fileFlags("file ls", "max entries (default: all; with --recursive default 1000; 0 = all)")
	var rec, long bool
	fs.BoolVar(&rec, "r", false, "short for --recursive")
	fs.BoolVar(&rec, "recursive", false, "all files under PATH (default limit 1000)")
	fs.BoolVar(&long, "l", false, "short for --long")
	fs.BoolVar(&long, "long", false, "show sizes (bytes) for files")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	// 0 positionals: infer repo, root. 2: PROJ/repo PATH. 1: a path if the repo can
	// be inferred from git (inside a clone), else a PROJ/repo spec.
	var r repo
	var rest []string
	switch len(pos) {
	case 1:
		if r, rest, err = repoOf(pos, 1); err != nil && isRepoSpec(pos[0]) {
			r, rest, err = repoOf(pos, 0)
		}
	default:
		n := 0
		if len(pos) == 2 {
			n = 1
		}
		r, rest, err = repoOf(pos, n)
	}
	if err != nil {
		return err
	}
	dir := ""
	if len(rest) > 0 {
		dir = cleanPath(rest[0])
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if rec {
		lim := *limit
		if lim < 0 {
			lim = 1000
		}
		paths, next, err := listFiles(cl, r, dir, *at, func(string) bool { return true }, lim, *start)
		if err != nil {
			return err
		}
		return printPaths(c, paths, next)
	}
	lim := *limit
	if lim < 0 {
		lim = 0
	}
	type entry struct {
		name  string
		size  string
		isDir bool
	}
	var entries []entry
	var rawVals []json.RawMessage // the server's entries, for --raw
	var next *int
	cur := *start
	for {
		q := atQuery(*at)
		q.Set("start", strconv.Itoa(cur))
		q.Set("limit", "1000")
		var raw json.RawMessage
		var resp struct {
			Children struct {
				Values        []json.RawMessage `json:"values"`
				IsLastPage    bool              `json:"isLastPage"`
				NextPageStart int               `json:"nextPageStart"`
			} `json:"children"`
			Lines []any `json:"lines"`
		}
		ep := r.base() + "/browse"
		if dir != "" {
			ep += "/" + escPath(dir)
		}
		if err := cl.Get(ep, q, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return err
		}
		if resp.Lines != nil { // PATH is a file, not a directory
			switch {
			case c.raw:
				var generic any
				if err := json.Unmarshal(raw, &generic); err != nil {
					return err
				}
				return c.printGeneric(generic)
			case c.json:
				return c.printJSON([]map[string]any{{"name": dir, "type": "FILE"}})
			}
			fmt.Println(dir)
			return nil
		}
		stop := false
		pageStart := cur
		for _, rv := range resp.Children.Values {
			if lim > 0 && len(entries) >= lim {
				n := cur
				next, stop = &n, true
				break
			}
			var v struct {
				Path struct {
					Name string `json:"name"`
				} `json:"path"`
				Type string `json:"type"`
				Size int64  `json:"size"`
			}
			if err := json.Unmarshal(rv, &v); err != nil {
				return err
			}
			cur++
			e := entry{name: v.Path.Name, isDir: v.Type == "DIRECTORY"}
			if !e.isDir {
				e.size = strconv.FormatInt(v.Size, 10)
			}
			entries = append(entries, e)
			rawVals = append(rawVals, rv)
		}
		if stop || resp.Children.IsLastPage || len(resp.Children.Values) == 0 {
			break
		}
		if resp.Children.NextPageStart <= pageStart {
			return fmt.Errorf("bitbucket: server did not advance paging (start %d)", pageStart)
		}
		cur = resp.Children.NextPageStart
	}
	if c.raw {
		_, err := c.emitList(rawVals, next)
		return err
	}
	if c.json {
		out := []map[string]any{}
		for _, e := range entries {
			t := "FILE"
			if e.isDir {
				t = "DIRECTORY"
			}
			out = append(out, map[string]any{"name": e.name, "type": t, "size": e.size})
		}
		if err := c.printJSON(out); err != nil {
			return err
		}
		moreHintErr(next)
		return nil
	}
	if len(entries) == 0 {
		fmt.Println("(none)")
	}
	for _, e := range entries {
		switch {
		case e.isDir:
			fmt.Println(e.name + "/")
		case long:
			fmt.Println(e.name + "\t" + e.size)
		default:
			fmt.Println(e.name)
		}
	}
	moreHint(next)
	return nil
}

func printPaths(c *common, paths []string, next *int) error {
	if c.json || c.raw { // listFiles returns the server's path strings as they are
		if paths == nil {
			paths = []string{}
		}
		if err := c.printJSON(paths); err != nil {
			return err
		}
		moreHintErr(next)
		return nil
	}
	if len(paths) == 0 {
		fmt.Println("(none)")
	}
	for _, p := range paths {
		fmt.Println(p)
	}
	moreHint(next)
	return nil
}

// listFiles pages /files/{dir}, keeping paths (prefixed with dir) accepted by keep.
// limit 0 = all; next is the --start to resume from when truncated. start counts
// accepted paths, so it is stable for a given repo state.
func listFiles(cl *client.Client, r repo, dir, at string, keep func(string) bool, limit, start int) ([]string, *int, error) {
	ep := r.base() + "/files"
	if dir != "" {
		ep += "/" + escPath(dir)
	}
	var out []string
	seen, srv := 0, 0
	for {
		q := atQuery(at)
		q.Set("start", strconv.Itoa(srv))
		q.Set("limit", "5000")
		var page struct {
			Values        []string `json:"values"`
			IsLastPage    bool     `json:"isLastPage"`
			NextPageStart int      `json:"nextPageStart"`
		}
		if err := cl.Get(ep, q, &page); err != nil {
			return nil, nil, err
		}
		for _, p := range page.Values {
			if dir != "" {
				p = dir + "/" + p
			}
			if !keep(p) {
				continue
			}
			if seen++; seen <= start {
				continue
			}
			if limit > 0 && len(out) >= limit {
				n := seen - 1
				return out, &n, nil
			}
			out = append(out, p)
		}
		if page.IsLastPage || len(page.Values) == 0 {
			return out, nil, nil
		}
		if page.NextPageStart <= srv {
			return nil, nil, fmt.Errorf("bitbucket: server did not advance paging (start %d)", srv)
		}
		srv = page.NextPageStart
	}
}

// globMatcher turns a pattern into a path predicate. Patterns with * ? or [ are
// globs (** crosses slashes; * and ? do not); a pattern without "/" matches the
// base name only. Plain text is a case-insensitive substring match on the path.
func globMatcher(pat string) (func(string) bool, error) {
	if !strings.ContainsAny(pat, "*?[") {
		l := strings.ToLower(pat)
		return func(p string) bool { return strings.Contains(strings.ToLower(p), l) }, nil
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(pat); i++ {
		switch ch := pat[i]; ch {
		case '*':
			if i+1 < len(pat) && pat[i+1] == '*' {
				i++
				if i+1 < len(pat) && pat[i+1] == '/' {
					i++
					b.WriteString("(.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := strings.IndexByte(pat[i:], ']')
			if j < 0 {
				return nil, usageError("file find: unterminated [ in pattern")
			}
			class := pat[i+1 : i+j]
			switch {
			case strings.HasPrefix(class, "!"): // glob negation is ^ in a regexp class
				class = "^" + class[1:]
			case strings.HasPrefix(class, "^"): // a literal ^ in a glob
				class = `\^` + class[1:]
			}
			b.WriteString("[" + class + "]")
			i += j
		default:
			b.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, usageError("file find: bad pattern: " + err.Error())
	}
	if strings.Contains(pat, "/") {
		return re.MatchString, nil
	}
	return func(p string) bool { return re.MatchString(p[strings.LastIndexByte(p, '/')+1:]) }, nil
}

func fileFind(args []string) error {
	fs, c, at, limit, start := fileFlags("file find", "max results (default 200, 0 = all)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, rest, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	match, err := globMatcher(rest[0])
	if err != nil {
		return err
	}
	lim := *limit
	if lim < 0 {
		lim = 200
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	paths, next, err := listFiles(cl, r, "", *at, match, lim, *start)
	if err != nil {
		return err
	}
	return printPaths(c, paths, next)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
