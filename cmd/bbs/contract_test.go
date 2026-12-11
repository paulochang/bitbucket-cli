package main

// Leaf-wide contract tests driven from the AST inventory in drift_test.go:
// help and usage errors must do no work (0 HTTP requests), and every leaf must
// parse strictly. All offline, against a request-counting fake server.

import (
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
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
	toks := strings.Fields(syn)
	for _, f := range sortedKeys(reg) {
		if f == "-h" {
			continue
		}
		takes := pagingFl[f] // paging flags are described once in the top-level help, not in each synopsis
		for i, tok := range toks {
			if pagingFl[f] {
				break
			}
			if strings.Trim(tok, "[]()|") != f && !strings.HasPrefix(strings.TrimLeft(tok, "[("), f+"]") {
				continue
			}
			if i+1 < len(toks) {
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
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		w := strings.Fields(p)
		value, _ := leafFlagKinds(t, p)
		for _, f := range append(value, "--ca-file") {
			strictCase(t, srv, append(append([]string{}, w...), f)...)
			strictCase(t, srv, append(append([]string{}, w...), "P/r", "1", f)...)
		}
	}
}

// Self-check of leafFlagKinds: a flag classed as boolean must reject `--flag=zzz` as a bad boolean.
func TestContractBoolClassification(t *testing.T) {
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		_, boolean := leafFlagKinds(t, p)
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
	srv := newCountServer(t)
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		value, boolean := leafFlagKinds(t, p)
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

// theme 2: not tested yet, because today's code gets them wrong:
//   - dash-prefixed values such as `--title --draft` (the value is swallowed as a flag name's value)
//   - surplus positionals on `me`, `serverinfo`, `project list` and `repo list`
