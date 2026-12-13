package main

// Leaf-wide contract tests driven from the AST inventory in drift_test.go:
// help and usage errors must do no work (0 HTTP requests), and every leaf must
// parse strictly. All offline, against a request-counting fake server.

import (
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// countServer is a fake Bitbucket that answers every request with a JSON 404
// and counts them. Total and NonGet let tests assert "no work was done" and,
// for write dry runs, "no mutating request was sent".
type countServer struct {
	total, nonGet atomic.Int64
}

func (c *countServer) Total() int  { return int(c.total.Load()) }
func (c *countServer) NonGet() int { return int(c.nonGet.Load()) }

// newCountServer starts the counting server and points BITBUCKET_URL,
// BITBUCKET_TOKEN and a temporary BITBUCKET_CONFIG at it; repo inference is off.
func newCountServer(t *testing.T) *countServer {
	t.Helper()
	noGitRepo(t)
	c := &countServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.total.Add(1)
		if r.Method != http.MethodGet {
			c.nonGet.Add(1)
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"errors":[{"message":"no route"}]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("BBS_LOG_FILE", "")
	t.Setenv("BBS_LOG", "")
	return c
}

// isExit2 reports whether err maps to exit code 2 in main().
func isExit2(err error) bool {
	return errors.As(err, new(usageError)) || errors.As(err, new(unknownError))
}

// exitOf mirrors main's exit-code switch for in-process assertions.
func exitOf(err error) int {
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case isExit2(err):
		return 2
	}
	return 1
}

// leafFlagKinds returns the flags of a leaf that take a value, read from the
// synopsis of its help line: a flag followed by a bare word (not `]`, `|`, `[`,
// another flag or the end) takes a value; `[-r]` does not.
func leafFlagKinds(t *testing.T, path string) (value, boolean []string) {
	t.Helper()
	reg, _ := registeredFlags(t, path)
	line, ok := helpFor(t, path)
	if !ok {
		t.Fatalf("no help line for %q", path)
	}
	syn, _, _ := strings.Cut(line, "  ")
	toks := strings.Fields(strings.ReplaceAll(syn, "|", " | "))
	for _, f := range sortedKeys(reg) {
		if f == "-h" {
			continue
		}
		takes := pagingFl[f] // paging flags are described once in the top-level help, not in each synopsis
		for i, tok := range toks {
			if pagingFl[f] || strings.Trim(tok, "[]()") != f {
				continue
			}
			// `--at REF` takes a value; `[-r]`, `[-r | --recursive]` and `-r]` do not.
			if i+1 < len(toks) && !strings.HasSuffix(tok, "]") {
				next := toks[i+1]
				takes = !strings.HasPrefix(next, "-") && next != "|" && !strings.HasPrefix(next, "]") && !strings.HasPrefix(next, "[")
			}
			break
		}
		if takes {
			value = append(value, f)
		} else {
			boolean = append(boolean, f)
		}
	}
	return value, boolean
}

// runChecked runs one command and returns stdout, stderr and the error.
func runChecked(args ...string) (string, string, error) { return runBoth(args...) }

func singleLine(s string) bool {
	return strings.Count(strings.TrimRight(s, "\n"), "\n") == 0 && strings.TrimSpace(s) != ""
}

type leafKind struct{ value, boolean []string }

// allLeafKinds reads every leaf's flags from its help. Call it BEFORE newCountServer:
// helpOut blanks BITBUCKET_URL and BITBUCKET_TOKEN, which would disconnect the server.
func allLeafKinds(t *testing.T) map[string]leafKind {
	t.Helper()
	m := map[string]leafKind{}
	for p := range codeInventory(t).paths {
		v, b := leafFlagKinds(t, p)
		m[p] = leafKind{v, b}
	}
	return m
}

// Prevents: help, --help or `help <path>` loading config or calling the server, or exiting non-zero.
func TestContractHelpDoesNoWork(t *testing.T) {
	srv := newCountServer(t)
	code := codeInventory(t)
	check := func(args ...string) {
		out, errOut, err := runChecked(args...)
		if exitOf(err) != 0 || strings.TrimSpace(out) == "" || errOut != "" {
			t.Errorf("`bbs %s`: exit %d (err %v), stdout %q, stderr %q; want exit 0 with help on stdout", strings.Join(args, " "), exitOf(err), err, out, errOut)
		}
		if n := srv.Total(); n != 0 {
			t.Errorf("`bbs %s` sent %d request(s); help must do no work", strings.Join(args, " "), n)
		}
	}
	for _, p := range sortedKeys(code.paths) {
		w := strings.Fields(p)
		check(append(w, "-h")...)
		check(append(w, "--help")...)
		check(append([]string{"help"}, w...)...)
	}
	for _, g := range sortedKeys(code.groups) {
		w := strings.Fields(g)
		check(append(w, "-h")...)
		check(append(w, "--help")...)
		check(append(w, "help")...)
		check(append([]string{"help"}, w...)...)
	}
	check("help")
}

// strictCase runs args and asserts one usage error line, exit 2 and no requests.
func strictCase(t *testing.T, srv *countServer, args ...string) {
	t.Helper()
	before := srv.Total()
	out, errOut, err := runChecked(args...)
	_ = errOut
	if exitOf(err) != 2 {
		t.Errorf("`bbs %s`: exit %d (err %v, stdout %q); want usage error (2)", strings.Join(args, " "), exitOf(err), err, out)
		return
	}
	if !singleLine(err.Error()) {
		t.Errorf("`bbs %s`: usage error must be one line, got %q", strings.Join(args, " "), err.Error())
	}
	if n := srv.Total() - before; n != 0 {
		t.Errorf("`bbs %s`: usage error sent %d request(s)", strings.Join(args, " "), n)
	}
}

// Prevents: an unknown flag being ignored, or checked only after work was started.
func TestContractUnknownFlagIsUsageError(t *testing.T) {
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		w := strings.Fields(p)
		strictCase(t, srv, append(append([]string{}, w...), "--no-such-flag")...)
		strictCase(t, srv, append(append([]string{}, w...), "--no-such-flag", "P/r", "1")...)
		strictCase(t, srv, append(append([]string{}, w...), "P/r", "1", "--no-such-flag")...)
		strictCase(t, srv, append(append([]string{}, w...), "P/r", "1", "-z")...)
	}
}

// Prevents: a value flag at the end of the line being silently accepted as empty.
func TestContractValueFlagWithoutValue(t *testing.T) {
	kinds := allLeafKinds(t)
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		w := strings.Fields(p)
		value := kinds[p].value
		for _, f := range append(value, "--ca-file") {
			strictCase(t, srv, append(append([]string{}, w...), f)...)
			strictCase(t, srv, append(append([]string{}, w...), "P/r", "1", f)...)
		}
	}
}

// Self-check of leafFlagKinds: a flag classed as boolean must reject `--flag=zzz` as a bad boolean.
func TestContractBoolClassification(t *testing.T) {
	kinds := allLeafKinds(t)
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		boolean := kinds[p].boolean
		for _, f := range boolean {
			_, _, err := runChecked(append(strings.Fields(p), f+"=zzz")...)
			if !isExit2(err) || !strings.Contains(err.Error(), "boolean") {
				t.Errorf("`bbs %s`: %s is classed as boolean from its help line but --flag=zzz gave %v", p, f, err)
			}
		}
	}
	if srv.Total() != 0 {
		t.Errorf("sent %d request(s)", srv.Total())
	}
}

// Prevents: an unknown subcommand under a group falling through to work, or exiting with the wrong code.
func TestContractUnknownSubcommand(t *testing.T) {
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, g := range sortedKeys(code.groups) {
		if !code.only[g] {
			continue // a group that is also a command takes the word as its own argument
		}
		strictCase(t, srv, append(strings.Fields(g), "no-such-sub")...)
	}
	strictCase(t, srv, "no-such-command")
}

// Prevents: a flag listed in `-h` that the parser rejects.
func TestContractHelpedFlagsAreAccepted(t *testing.T) {
	kinds := allLeafKinds(t)
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		value, boolean := kinds[p].value, kinds[p].boolean
		var all []string
		for _, f := range append(append([]string{}, value...), boolean...) {
			all = append(all, f)
		}
		all = append(all, "--json", "--raw", "--insecure")
		for _, f := range all {
			args := append(strings.Fields(p), f)
			isVal := false
			for _, v := range value {
				isVal = isVal || v == f
			}
			if isVal {
				args = append(args, "1")
			}
			_, _, err := runChecked(args...)
			if isExit2(err) {
				m := err.Error()
				if strings.Contains(m, "not defined") || strings.Contains(m, "invalid") || strings.Contains(m, "needs an argument") {
					t.Errorf("`bbs %s`: flag %s shown in -h is rejected: %v", strings.Join(args, " "), f, err)
				}
			}
		}
	}
	_ = srv
}

// Prevents: a value that starts with "-" being taken for the next flag (`--title --draft`) or silently swallowed.
func TestContractDashValueIsUsageError(t *testing.T) {
	kinds := allLeafKinds(t)
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		w := strings.Fields(p)
		value := kinds[p].value
		for _, f := range append(value, "--ca-file") {
			strictCase(t, srv, append(append([]string{}, w...), f, "--json")...)
			strictCase(t, srv, append(append([]string{}, w...), "P/r", "1", f, "-x")...)
		}
	}
	_, _, err := runChecked("pr", "create", "--title", "--draft")
	want := `--title needs a value; to pass one starting with "-", write --title=VALUE`
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

// The `--flag=-x` form, a lone "-" (stdin) and everything after `--` still work.
func TestParseDashValueForms(t *testing.T) {
	mk := func() (*flag.FlagSet, *string, *bool) {
		fs, _ := newFlags("x")
		s := fs.String("title", "", "")
		b := fs.Bool("draft", false, "")
		return fs, s, b
	}
	for _, tc := range []struct {
		args []string
		want string
		pos  []string
	}{
		{[]string{"--title=-x"}, "-x", nil},
		{[]string{"-title=-x"}, "-x", nil},
		{[]string{"--title", "-"}, "-", nil},
		{[]string{"--title", "a", "--", "--title", "-y"}, "a", []string{"--title", "-y"}},
		{[]string{"--draft", "--title", "t"}, "t", nil},
		{[]string{"--title", "- item"}, "- item", nil},
		{[]string{"--title", "-1"}, "-1", nil},
	} {
		fs, s, _ := mk()
		pos, err := parse(fs, tc.args)
		if err != nil || *s != tc.want || strings.Join(pos, " ") != strings.Join(tc.pos, " ") {
			t.Errorf("%v: title %q pos %v err %v", tc.args, *s, pos, err)
		}
	}
	srv := newCountServer(t)
	if _, _, err := runChecked("pr", "list", "P/r", "--author=-x"); isExit2(err) {
		t.Errorf("--author=-x must be accepted: %v", err)
	}
	// A bullet-list comment body reaches the server; a flag-like body does not.
	before := srv.Total()
	if _, _, err := runChecked("pr", "comment", "P/r", "9", "--body", "- item", "--apply"); isExit2(err) || srv.Total() == before {
		t.Errorf(`--body "- item" must be accepted and sent: err %v, requests %d`, err, srv.Total()-before)
	}
	strictCase(t, srv, "pr", "comment", "P/r", "9", "--body", "--json")
	_, _, err := runChecked("log", "--start", "-1")
	if err == nil || err.Error() != "--start must not be negative" {
		t.Errorf("--start -1: %v", err)
	}
}

// Prevents: extra words after a command that takes none being dropped silently.
func TestContractSurplusPositionals(t *testing.T) {
	srv := newCountServer(t)
	for _, p := range []string{"me", "serverinfo", "project list", "repo list", "version"} {
		w := strings.Fields(p)
		strictCase(t, srv, append(append([]string{}, w...), "extra")...)
		strictCase(t, srv, append(append([]string{}, w...), "--json", "P/r")...)
	}
	_, _, err := runChecked("me", "extra")
	if err == nil || err.Error() != "me: unexpected argument extra" {
		t.Errorf("got %v", err)
	}
}

// Prevents: `help A B` printing something other than `A B -h`; every command and group node is checked.
func TestContractHelpEqualsDashH(t *testing.T) {
	srv := newCountServer(t)
	code := codeInventory(t)
	nodes := map[string]bool{}
	for p := range code.paths {
		nodes[p] = true
	}
	for g := range code.groups {
		nodes[g] = true
	}
	for _, n := range sortedKeys(nodes) {
		w := strings.Fields(n)
		a, aErr, e1 := runChecked(append(append([]string{}, w...), "-h")...)
		b, bErr, e2 := runChecked(append([]string{"help"}, w...)...)
		if exitOf(e1) != 0 || exitOf(e2) != 0 || a == "" || a != b || aErr != bErr {
			t.Errorf("`bbs help %s` differs from `bbs %s -h` (errs %v / %v):\n--- -h\n%s--- help\n%s", n, n, e1, e2, a, b)
		}
	}
	for _, args := range [][]string{{"help", "no-such"}, {"help", "pr", "no-such"}, {"help", "pr", "thread", "no-such"}} {
		strictCase(t, srv, args...)
	}
	if srv.Total() != 0 {
		t.Errorf("help sent %d request(s)", srv.Total())
	}
}

// Prevents: Go's "flag provided but not defined: -repo" with no pointer to the positional form.
func TestContractRepoFlagHint(t *testing.T) {
	srv := newCountServer(t)
	want := "no --repo flag; pass PROJ/repo as the first positional (e.g. bbs pr view PROJ/repo 9)"
	for _, f := range []string{"--repo", "-repo", "-R", "--R", "--repo=P/r", "-R=P/r"} {
		for _, args := range [][]string{{"pr", "view", f, "P/r", "9"}, {"pr", "view", "9", f}, {"file", "ls", f, "x"}} {
			strictCase(t, srv, args...)
			if _, _, err := runChecked(args...); err == nil || err.Error() != want {
				t.Errorf("%v: got %v, want %q", args, err, want)
			}
		}
	}
	// search has a real --repo flag: no hint there.
	if _, _, err := runChecked("search", "term", "--repo", "P/r"); err != nil && strings.Contains(err.Error(), "no --repo flag") {
		t.Errorf("search --repo must keep working: %v", err)
	}
}

// dryServer answers the reads every write leaf needs with plausible JSON and counts
// every request that is not a GET. Every comment carries a thumbsup from the token's user (pr reaction). Comment 10 is an open thread root, 11 a resolved
// root, 12 an open task, 13 a resolved task; PR 9 is open, by al, reviewed by bob.
func newDryServer(t *testing.T) *countServer {
	t.Helper()
	noGitRepo(t)
	c := &countServer{}
	comment := func(id int, resolved bool, task bool, state string) string {
		sev := "NORMAL"
		if task {
			sev = "BLOCKER"
		}
		return `{"id":` + strconv.Itoa(id) + `,"version":1,"text":"t","severity":"` + sev + `","state":"` + state + `","threadResolved":` +
			strconv.FormatBool(resolved) + `,"permittedOperations":{"editable":true,"deletable":true},` +
			`"properties":{"reactions":[{"emoticon":{"shortcut":"thumbsup"},"users":[{"name":"alice.example"}]}]}}`
	}
	cm := map[string]string{
		"10": comment(10, false, false, "OPEN"), "11": comment(11, true, false, "OPEN"),
		"12": comment(12, false, true, "OPEN"), "13": comment(13, false, true, "RESOLVED"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.total.Add(1)
		if r.Method != http.MethodGet {
			c.nonGet.Add(1)
			w.WriteHeader(500)
			return
		}
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/application-properties"):
			w.Header().Set("X-AUSERNAME", "alice.example")
			w.Write([]byte(`{}`))
		case strings.HasSuffix(p, "/users"):
			w.Write([]byte(`{"values":[{"name":"alice.example","slug":"alice.example"}],"isLastPage":true}`))
		case strings.HasSuffix(p, "/conditions"): // build required: condition 7
			w.Write([]byte(`{"values":[{"id":7,"buildParentKeys":["ci"],"refMatcher":{"id":"refs/heads/main","displayId":"main","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":true}],"isLastPage":true}`))
		case strings.HasSuffix(p, "/tasks"): // repo default-tasks: task 3
			w.Write([]byte(`{"values":[{"id":3,"description":"d","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}}}],"isLastPage":true}`))
		case strings.HasSuffix(p, "/default-branch"):
			w.Write([]byte(`{"id":"refs/heads/main"}`))
		case strings.HasSuffix(p, "/activities"):
			var vs []string
			for _, id := range []string{"10", "11", "12", "13"} {
				vs = append(vs, `{"action":"COMMENTED","commentAction":"ADDED","comment":`+cm[id]+`}`)
			}
			w.Write([]byte(`{"isLastPage":true,"values":[` + strings.Join(vs, ",") + `]}`))
		case strings.Contains(p, "/comments/"):
			if b, ok := cm[p[strings.LastIndex(p, "/")+1:]]; ok {
				w.Write([]byte(b))
				return
			}
			w.WriteHeader(404)
			w.Write([]byte(`{"errors":[{"message":"no comment"}]}`))
		case strings.Contains(p, "/pull-requests/"):
			w.Write([]byte(wmPR("9", "OPEN")))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"errors":[{"message":"no route"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("BBS_LOG_FILE", "")
	t.Setenv("BBS_LOG", "")
	return c
}

// writeLeaves returns the command paths whose usage line is marked (write), from the help.
func writeLeaves(t *testing.T) []string {
	t.Helper()
	var ps []string
	for _, l := range helpLines(t) {
		if strings.Contains(l.text, "(write)") {
			ps = append(ps, l.paths...)
		}
	}
	return ps
}

// dryArgs is one valid invocation per write leaf (a leaf missing here fails the test below).
var dryArgs = map[string][]string{
	"pr create":                 {"P/r", "--from", "feat", "--title", "T"},
	"pr edit":                   {"P/r", "9", "--title", "New"},
	"pr comment":                {"P/r", "9", "--body", "hello"},
	"pr comment edit":           {"P/r", "9", "10", "--body", "new"},
	"pr comment delete":         {"P/r", "9", "10"},
	"pr thread resolve":         {"P/r", "9", "10"},
	"pr thread reopen":          {"P/r", "9", "11"},
	"pr task resolve":           {"P/r", "9", "12"},
	"pr task reopen":            {"P/r", "9", "13"},
	"pr reaction add":           {"P/r", "9", "10", "heart"},
	"pr reaction remove":        {"P/r", "9", "10", "thumbsup"},
	"pr reviewer add":           {"P/r", "9", "alice"},
	"pr reviewer remove":        {"P/r", "9", "bob"},
	"pr approve":                {"P/r", "9"},
	"pr unapprove":              {"P/r", "9"},
	"pr needs-work":             {"P/r", "9"},
	"pr merge":                  {"P/r", "9"},
	"pr decline":                {"P/r", "9"},
	"build required add":        {"P/r", "--key", "ci", "--ref", "branch:main"},
	"build required edit":       {"P/r", "7", "--ref", "any"},
	"build required delete":     {"P/r", "7"},
	"repo default-tasks add":    {"P/r", "--description", "d"},
	"repo default-tasks edit":   {"P/r", "3", "--description", "new"},
	"repo default-tasks delete": {"P/r", "3"},
	"api post":                  {"/projects/P/repos/r/x", "--body", "{}"},
	"api put":                   {"/projects/P/repos/r/x", "--body", "{}"},
	"api delete":                {"/projects/P/repos/r/x"},
}

// Prevents: a write command sending a POST, PUT or DELETE without --apply, or its dry run printing
// anything but one `would ...` line. Leaves come from the (write) usage lines, not from a list here.
func TestContractWriteDryRun(t *testing.T) {
	leaves := writeLeaves(t)
	if len(leaves) < 15 {
		t.Fatalf("found only %d (write) leaves: %v", len(leaves), leaves)
	}
	kinds := allLeafKinds(t)
	usage := map[string]string{} // read before the server exists: helpOut blanks the env
	for _, p := range leaves {
		usage[p], _ = helpFor(t, p)
	}
	srv := newDryServer(t)
	for _, p := range leaves {
		args, ok := dryArgs[p]
		if !ok {
			t.Errorf("write leaf %q has no entry in dryArgs", p)
			continue
		}
		if !strings.Contains(usage[p], "[--apply]") {
			t.Errorf("usage line of %q does not show [--apply]", p)
		}
		if _, ok := kinds[p]; ok && !inList(kinds[p].boolean, "--apply") {
			t.Errorf("`bbs %s` has no boolean --apply flag", p)
		}
		before := srv.NonGet()
		out, errOut, err := runChecked(append(strings.Fields(p), args...)...)
		if exitOf(err) != 0 || !singleLine(out) || !strings.Contains(out, "--apply") || !strings.HasPrefix(out, "would ") {
			t.Errorf("`bbs %s %s`: exit %d (%v), stdout %q, stderr %q; want exit 0 and one `would ... (add --apply)` line",
				p, strings.Join(args, " "), exitOf(err), err, out, errOut)
		}
		if n := srv.NonGet() - before; n != 0 {
			t.Errorf("`bbs %s`: dry run sent %d non-GET request(s)", p, n)
		}
	}
}

// Prevents: the long forms (--numbers, --recursive, --long) missing next to -n, -r, -l, or behaving differently.
func TestLongFlagForms(t *testing.T) {
	newFake(t, map[string]string{
		rb + "/raw/f.txt": "l1\nl2\n",
		rb + "/browse":    `{"children":{"values":[{"path":{"name":"src"},"type":"DIRECTORY"},{"path":{"name":"a.md"},"type":"FILE","size":12}],"isLastPage":true}}`,
		rb + "/files":     `{"values":["a.md","src/x.go"],"isLastPage":true}`,
	})
	for _, p := range [][2][]string{
		{{"file", "cat", "P/r", "f.txt", "-n"}, {"file", "cat", "P/r", "f.txt", "--numbers"}},
		{{"file", "ls", "P/r", "-r"}, {"file", "ls", "P/r", "--recursive"}},
		{{"file", "ls", "P/r", "-l"}, {"file", "ls", "P/r", "--long"}},
	} {
		short, _, err := runBoth(p[0]...)
		long, _, err2 := runBoth(p[1]...)
		if err != nil || err2 != nil || short == "" || short != long {
			t.Errorf("%v: short %q (%v), long %q (%v)", p[1], short, err, long, err2)
		}
	}
	for _, f := range []string{"recursive", "long"} {
		out, _, _ := runBoth("file", "ls", "-h")
		if !strings.Contains(out, "--"+f) {
			t.Errorf("file ls -h does not show --%s:\n%s", f, out)
		}
	}
	if out, _, _ := runBoth("file", "cat", "-h"); !strings.Contains(out, "--numbers") {
		t.Errorf("file cat -h does not show --numbers:\n%s", out)
	}
}
