package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/paulochang/bitbucket-cli/internal/client"
	"github.com/paulochang/bitbucket-cli/internal/config"
)

// common holds flags shared by every command.
type common struct {
	json     bool
	raw      bool
	insecure bool
	caFile   string
	apply    bool // --apply, on write commands only (applyFlag)
}

// newFlags creates a FlagSet with the common flags (--json --raw --insecure --ca-file).
func newFlags(name string) (*flag.FlagSet, *common) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {} // -h is handled in parse (stdout, exit 0); errors stay terse
	c := &common{}
	fs.BoolVar(&c.json, "json", false, "print compact JSON (noise pruned)")
	fs.BoolVar(&c.raw, "raw", false, "print the full unmodified JSON response")
	fs.BoolVar(&c.insecure, "insecure", false, "skip TLS verification")
	fs.StringVar(&c.caFile, "ca-file", "", "extra CA bundle (PEM)")
	return fs, c
}

var flagLike = regexp.MustCompile(`^--?[A-Za-z]`)

// dashValueCheck rejects `--name VALUE` where name is a registered value flag and
// VALUE looks like a flag (-x, --x). The stdlib would take it as the value, so
// `--title --draft` would silently set the title to "--draft". Values such as "- item"
// (a markdown bullet), "-1" and "-" (stdin) are not flag-like and pass.
// `--name=-x` stays the way to pass such a value. It stops at "--".
func dashValueCheck(fs *flag.FlagSet, args []string) error {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return nil
		}
		if len(a) < 2 || a[0] != '-' || strings.Contains(a, "=") {
			continue
		}
		name := strings.TrimLeft(a, "-")
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			if v := args[i+1]; flagLike.MatchString(v) {
				return usageError(fmt.Sprintf("--%s needs a value; to pass one starting with \"-\", write --%s=VALUE", name, name))
			}
			i++
		}
	}
	return nil
}

// noArgs parses a command that takes no positionals and rejects any.
func noArgs(fs *flag.FlagSet, args []string) error {
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageError(fs.Name() + ": unexpected argument " + pos[0])
	}
	return nil
}

// parse allows flags and positionals to be interleaved and returns the positionals.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	if err := dashValueCheck(fs, args); err != nil {
		return nil, err
	}
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				flagUsage(fs)
				return nil, err
			}
			if name, ok := strings.CutPrefix(err.Error(), "flag provided but not defined: -"); ok && (name == "repo" || name == "R") && fs.Lookup("repo") == nil {
				return nil, usageError("no --repo flag; pass PROJ/repo as the first positional (e.g. bbs pr view PROJ/repo 9)")
			}
			// Every other flag error (unknown flag, bad value, bad syntax) is a usage error.
			return nil, usageError(err.Error())
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		// flag consumed a "--" terminator: everything left is positional.
		if n := len(args) - fs.NArg(); n > 0 && args[n-1] == "--" {
			return append(pos, fs.Args()...), nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// client builds the API client from config/env plus the common flags.
func (c *common) client() (*client.Client, error) {
	if c.raw {
		c.json = true
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if c.insecure {
		cfg.Insecure = true
	}
	if c.caFile != "" {
		cfg.CAFile = c.caFile
	}
	cl, err := client.New(cfg)
	if err != nil {
		return nil, err
	}
	cl.Writes = c.apply
	return cl, nil
}

// subs maps subcommand names to run funcs (see dispatch).
type subs map[string]func(args []string) error

// dispatch runs args[0] from the subcommand map, or returns a usageError listing the choices.
func dispatch(cmdName string, m subs, args []string) error {
	return dispatchOr(cmdName, m, nil, args)
}

// dispatchOr is dispatch for a command that also does its own work: when args
// is empty or args[0] is neither "help" nor a subcommand (a repo, a PR id, a
// flag, -h), def runs with all of args instead of the unknown-subcommand error;
// its flag set then answers -h with its own usage line.
func dispatchOr(cmdName string, m subs, def func(args []string) error, args []string) error {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	if len(args) == 0 && def != nil {
		return def(args)
	}
	if len(args) == 0 {
		return usageError(cmdName + ": missing subcommand (" + strings.Join(names, "|") + ")")
	}
	if isHelpArg(args[0]) && (def == nil || args[0] == "help") { // def's own flags answer -h
		fmt.Print(nestedUsage(cmdName))
		return nil
	}
	f, ok := m[args[0]]
	if !ok && def != nil {
		return def(args)
	}
	if !ok {
		return unknownError(fmt.Sprintf("unknown subcommand %q for %s (%s)", args[0], cmdName, strings.Join(names, "|")))
	}
	return f(args[1:])
}

// nestedUsage returns the usage lines for a command group ("pr") or a nested
// group ("pr thread": the lines of registry["pr"] that start with those words).
func nestedUsage(name string) string {
	words := strings.Fields(name)
	c, ok := registry[words[0]]
	if !ok {
		return ""
	}
	if len(words) == 1 {
		return groupUsage(c)
	}
	var b strings.Builder
	for _, l := range strings.Split(c.usage, "\n") {
		if w := strings.Fields(l); len(w) > 0 && w[0] == words[0] && usageWordsMatch(w, words) {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// paging holds the --limit/--start flag values.
type paging struct{ limit, start int }

// pageFlags registers --limit (default 25; 0 = all) and --start on fs.
func pageFlags(fs *flag.FlagSet) *paging {
	p := &paging{}
	fs.IntVar(&p.limit, "limit", 25, "max results (0 = all)")
	fs.IntVar(&p.start, "start", 0, "offset to start from")
	return p
}

// moreHint prints "(more: --start N)" to stderr when next != nil. Stdout
// carries records only, in every mode, so a pipe (grep, cut) never drops or
// mangles the hint.
func moreHint(next *int) {
	if next != nil {
		fmt.Fprintf(os.Stderr, "(more: --start %d)\n", *next)
	}
}

// emitList handles --json/--raw output for list commands: prints the values as a
// JSON array (pruned unless --raw; the more-hint goes to stderr) and returns true. In text mode it returns false and the
// caller prints rows with printTSV followed by moreHint(next).
func (c *common) emitList(vals []json.RawMessage, next *int) (bool, error) {
	if !c.json && !c.raw {
		return false, nil
	}
	arr := make([]any, 0, len(vals))
	for _, v := range vals {
		var x any
		if err := json.Unmarshal(v, &x); err != nil {
			return true, err
		}
		arr = append(arr, x)
	}
	if err := c.printGeneric(arr); err != nil {
		return true, err
	}
	moreHint(next)
	return true, nil
}

// printJSON writes compact JSON, pruned unless --raw was given.
func (c *common) printJSON(v any) error {
	if !c.raw {
		// Normalise through JSON so prune sees only generic maps/slices.
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var generic any
		if err := json.Unmarshal(b, &generic); err != nil {
			return err
		}
		v = generic
	}
	return c.printGeneric(v)
}

// printGeneric is printJSON for values already decoded into generic JSON types
// (map[string]any, []any, ...): it prunes in place unless --raw, then prints.
func (c *common) printGeneric(v any) error {
	if !c.raw {
		_, isList := v.([]any)
		if v = prune(v); v == nil {
			// an emptied list stays a list; anything else becomes an empty object
			if isList {
				v = []any{}
			} else {
				v = map[string]any{}
			}
		}
	}
	return writeJSON(v)
}

// writeJSON prints v as one line of compact JSON. HTML escaping is off: '<', '>'
// and '&' would otherwise become \u003c and the like, costing tokens for nothing.
func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// noResults is the one place that says "nothing found" in text mode: stdout
// stays empty and stderr gets "no results" (exit 0). --json and --raw print []
// and stay silent, so they never call it.
//
// When stdout still carries data and only one part of it is empty (the files of
// a commit, one of compare's two lists), the part is named: "no results: PART".
func noResults(part ...string) {
	if len(part) > 0 && part[0] != "" {
		fmt.Fprintln(os.Stderr, "no results: "+part[0])
		return
	}
	fmt.Fprintln(os.Stderr, "no results")
}

// printTSV prints a header line then tab-separated rows (no padding); with no
// rows it prints nothing (not even the header) and calls noResults.
func printTSV(header []string, rows [][]string) {
	if len(rows) == 0 {
		noResults()
		return
	}
	fmt.Println(strings.Join(header, "\t"))
	for _, r := range rows {
		for i := range r {
			r[i] = oneLine(r[i])
		}
		fmt.Println(strings.Join(r, "\t"))
	}
}

// oneLine collapses all whitespace (tabs, newlines) to single spaces.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// trim shortens s to n runes, appending "..." when cut.
func trim(s string, n int) string {
	r := []rune(oneLine(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-3]) + "..."
}

// day formats epoch milliseconds as YYYY-MM-DD (local time); "" for 0.
func day(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}

// kv prints "key: value" lines, skipping empty values.
func kv(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}

// str returns the value at path in a decoded JSON object as a single-line string ("" if absent).
func str(m map[string]any, path ...string) string {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[p]
	}
	switch v := cur.(type) {
	case nil:
		return ""
	case string:
		return oneLine(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// num returns the number at key and whether it is present. Presence, never
// non-zero: a comment's version is often 0 and must still be sent.
func num(m map[string]any, key string) (float64, bool) {
	f, ok := m[key].(float64)
	return f, ok
}

// decode unmarshals a RawMessage into a generic object.
func decode(raw json.RawMessage) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

// noisyKeys carry no information for a reader; --json drops them, --raw keeps everything.
var noisyKeys = map[string]bool{"links": true, "link": true, "avatarUrl": true, "avatarUrls": true, "hierarchyId": true, "statusMessage": true}

// prune removes noisy keys, nulls and empty strings/arrays/objects, and collapses
// nested "project" objects to their key and "repository" objects to "PROJ/slug".
func prune(v any) any { return pruneKey("", v) }

func pruneKey(key string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		if key == "repository" || key == "origin" {
			if s := repoString(t); s != "" {
				return s
			}
		}
		if key == "project" {
			if k, ok := t["key"].(string); ok && k != "" {
				return k
			}
		}
		for k, x := range t {
			if noisyKeys[k] {
				delete(t, k)
				continue
			}
			if x = pruneKey(k, x); x == nil {
				delete(t, k)
			} else {
				t[k] = x
			}
		}
		if len(t) == 0 {
			return nil
		}
	case []any:
		out := t[:0]
		for _, x := range t {
			if x = pruneKey(key, x); x != nil {
				out = append(out, x)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case string:
		if t == "" {
			return nil
		}
	}
	return v
}

func repoString(m map[string]any) string {
	slug, _ := m["slug"].(string)
	p, _ := m["project"].(map[string]any)
	k, _ := p["key"].(string)
	if slug == "" || k == "" {
		return ""
	}
	return k + "/" + slug
}

// repoArg takes the repo from pos[0] when it looks like PROJ/repo (exactly one
// "/", no spaces, no scheme, both parts non-empty), else infers it from
// `git remote get-url origin`. rest is pos minus the consumed repo spec.
// There is no -R flag: commands that take branch-like positionals (feature/x)
// must take them via flags so they are never mistaken for a repo.
func repoArg(pos []string) (proj, slug string, rest []string, err error) {
	if len(pos) > 0 && isRepoSpec(pos[0]) {
		i := strings.Index(pos[0], "/")
		return pos[0][:i], pos[0][i+1:], pos[1:], nil
	}
	return inferRepo(pos)
}

// repoArgN is repoArg for commands with n required non-repo positionals (paths,
// refs, hashes), which may themselves contain a single "/" (src/main.go).
// len(pos)==n+1: pos[0] must be PROJ/repo. len(pos)==n: infer from git origin.
// Anything else is a usage error. rest is pos minus the repo spec.
func repoArgN(pos []string, n int) (proj, slug string, rest []string, err error) {
	switch len(pos) {
	case n + 1:
		if !isRepoSpec(pos[0]) {
			return "", "", pos, usageError(fmt.Sprintf("%q is not a PROJ/repo spec", pos[0]))
		}
		i := strings.Index(pos[0], "/")
		return pos[0][:i], pos[0][i+1:], pos[1:], nil
	case n:
		return inferRepo(pos)
	}
	return "", "", pos, usageError(fmt.Sprintf("expected %d argument(s) after the optional PROJ/repo, got %d", n, len(pos)))
}

func inferRepo(pos []string) (proj, slug string, rest []string, err error) {
	out, gerr := exec.Command("git", "remote", "get-url", "origin").Output()
	if gerr != nil {
		return "", "", pos, usageError("no PROJ/repo given and cannot infer it from 'git remote get-url origin'")
	}
	proj, slug, ok := parseRemote(strings.TrimSpace(string(out)))
	if !ok {
		return "", "", pos, usageError("cannot parse repo from git remote " + strings.TrimSpace(string(out)))
	}
	return proj, slug, pos, nil
}

func isRepoSpec(s string) bool {
	if strings.Count(s, "/") != 1 || strings.ContainsAny(s, " \t:\\") || strings.HasPrefix(s, ".") {
		return false
	}
	i := strings.Index(s, "/")
	return i > 0 && i < len(s)-1
}

// parseRemote extracts PROJ and repo slug from ssh://, https:// or scp-like git remote URLs.
func parseRemote(raw string) (proj, slug string, ok bool) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, ".git")
	var path string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", false
		}
		path = u.Path
	} else if i := strings.Index(raw, ":"); i >= 0 {
		path = raw[i+1:]
	} else {
		return "", "", false
	}
	segs := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	if len(segs) < 2 {
		return "", "", false
	}
	return segs[len(segs)-2], segs[len(segs)-1], true
}

// readBody resolves a free-text value given inline or through a file flag.
// need names the command when the text is required ("" = optional): giving
// neither is then the usage error "<need> needs --body or --body-file".
// File "-" reads stdin. From a file or stdin it strips exactly one trailing
// "\n" or "\r\n" (the one editors and heredocs add) and nothing else; inline
// text is returned as given. Giving both, or neither when required, or an
// empty body from a file are usage errors; a read failure is a plain error.
func readBody(inline, file, inlineName, fileName, need string) (string, error) {
	return readBodyOpt(inline, file, inlineName, fileName, need, false)
}

// readBodyOpt is readBody; allowEmpty lets an empty file or stdin be the empty text.
func readBodyOpt(inline, file, inlineName, fileName, need string, allowEmpty bool) (string, error) {
	switch {
	case inline != "" && file != "":
		return "", usageError(inlineName + " and " + fileName + " are mutually exclusive")
	case inline != "":
		return inline, nil
	case file == "":
		if need != "" {
			return "", usageError(need + " needs " + inlineName + " or " + fileName)
		}
		return "", nil
	}
	var b []byte
	var err error
	if file == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(file)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", fileName, err)
	}
	s := string(b)
	if strings.HasSuffix(s, "\n") {
		s = strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
	}
	if s == "" && !allowEmpty {
		return "", usageError(fileName + " " + file + " is empty")
	}
	return s, nil
}

// anyList returns v as a list ("" -> nil when it is not one).
func anyList(v any) []any {
	l, _ := v.([]any)
	return l
}

// boolStr renders a JSON bool as true/false (anything else, including absent, is false).
func boolStr(v any) string {
	if b, _ := v.(bool); b {
		return "true"
	}
	return "false"
}

// refMatcherString prints a server ref matcher the way --ref takes it: branch:main,
// pattern:release/*, model:production, any. An absent matcher is "". The server's
// type.id is BRANCH (id refs/heads/NAME), PATTERN (id GLOB), MODEL_BRANCH (id the
// branch type), ANY_REF; any other type prints as lower-cased type:id.
func refMatcherString(v any) string {
	m, _ := v.(map[string]any)
	if m == nil {
		return ""
	}
	id := str(m, "id")
	switch t := str(m, "type", "id"); t {
	case "BRANCH":
		if id == "" { // the displayId of an exempt matcher keeps the full ref, so the id is read first
			id = str(m, "displayId")
		}
		return "branch:" + strings.TrimPrefix(id, "refs/heads/")
	case "PATTERN":
		return "pattern:" + id
	case "MODEL_BRANCH":
		return "model:" + id
	case "ANY_REF":
		return "any"
	default:
		if t == "" {
			return id
		}
		return strings.ToLower(t) + ":" + id
	}
}

// refMatcherArg parses a --ref/--exempt value into the server's ref matcher:
// branch:NAME (the id is refs/heads/NAME; branch:refs/heads/NAME is taken as is),
// pattern:GLOB, model:BRANCH_TYPE (development, feature, bugfix, release, hotfix,
// production; lower-cased) or any. flagName names the flag in the usage error.
func refMatcherArg(flagName, s string) (map[string]any, error) {
	bad := usageError(flagName + " takes branch:NAME, pattern:GLOB, model:BRANCH_TYPE or any, not " + strconv.Quote(s))
	mk := func(id, typ string) map[string]any {
		return map[string]any{"id": id, "type": map[string]any{"id": typ}}
	}
	if s == "any" {
		return mk("ANY_REF_MATCHER_ID", "ANY_REF"), nil
	}
	kind, val, ok := strings.Cut(s, ":")
	if !ok || val == "" {
		return nil, bad
	}
	switch kind {
	case "branch":
		if !strings.HasPrefix(val, "refs/heads/") {
			val = "refs/heads/" + val
		}
		return mk(val, "BRANCH"), nil
	case "pattern":
		return mk(val, "PATTERN"), nil
	case "model":
		return mk(strings.ToLower(val), "MODEL_BRANCH"), nil
	}
	return nil, bad
}
