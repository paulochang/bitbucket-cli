//go:build live

// Opt-in, strictly READ-ONLY integration tests against a real Bitbucket server.
//
//	set -a && . ./.env && set +a && BBS_LIVE=1 go test -tags live -count=1 -run Live ./cmd/bbs/
//
// Needs BBS_LIVE=1, BITBUCKET_URL and BITBUCKET_TOKEN. Fixtures can be
// overridden with BBS_LIVE_REPO, BBS_LIVE_PR, BBS_LIVE_COMMENTS (PROJ/repo:ID)
// and BBS_LIVE_SEARCH (searched with --project of BBS_LIVE_COMMENTS' project).
// BBS_LIVE_ATTACHMENT=PROJ/repo:ID names an attachment to download; there is no
// stable default, so that check is skipped without it.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	liveBin     string // built binary
	liveCfg     string // BITBUCKET_CONFIG file (fresh temp dir => fresh context-path detection)
	liveNeutral string // non-git working dir, so no repo is ever inferred by accident
	liveEnabled bool
)

func liveEnv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestMain(m *testing.M) {
	liveEnabled = os.Getenv("BBS_LIVE") == "1" && os.Getenv("BITBUCKET_URL") != "" && os.Getenv("BITBUCKET_TOKEN") != ""
	if !liveEnabled {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "bbs-live-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "live: mktemp:", err)
		os.Exit(1)
	}
	liveBin = filepath.Join(dir, "bbs")
	liveCfg = filepath.Join(dir, "cfg", "config.json")
	liveNeutral = filepath.Join(dir, "neutral")
	for _, d := range []string{filepath.Dir(liveCfg), liveNeutral} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "live: mkdir:", err)
			os.Exit(1)
		}
	}
	build := exec.Command("go", "build", "-o", liveBin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "live: go build failed: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func requireLive(t *testing.T) {
	t.Helper()
	if !liveEnabled {
		t.Skip("live tests need BBS_LIVE=1, BITBUCKET_URL and BITBUCKET_TOKEN")
	}
}

func liveRedact(s string) string {
	if tok := os.Getenv("BITBUCKET_TOKEN"); tok != "" {
		s = strings.ReplaceAll(s, tok, "***")
	}
	return s
}

type liveRes struct {
	out, err string
	code     int
}

// bbsIn runs the built binary in dir ("" = neutral non-git dir).
func bbsIn(t *testing.T, dir string, args ...string) liveRes {
	t.Helper()
	if liveRefused(args) {
		t.Fatalf("live suite is read-only: refusing to run %q", args)
	}
	if dir == "" {
		dir = liveNeutral
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, liveBin, args...)
	c.Dir = dir
	// Empty BBS_LOG_FILE/BBS_LOG: the log is bbs.log next to the temporary config, whatever the shell exports.
	c.Env = append(os.Environ(), "BITBUCKET_CONFIG="+liveCfg, "BBS_LOG_FILE=", "BBS_LOG=")
	var so, se bytes.Buffer
	c.Stdout, c.Stderr = &so, &se
	err := c.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("bbs %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return liveRes{liveRedact(so.String()), liveRedact(se.String()), code}
}

// lastStderr is the stderr of the latest ok() call, which table() checks when stdout is empty.
var lastStderr string

func bbs(t *testing.T, args ...string) liveRes { t.Helper(); return bbsIn(t, "", args...) }

// ok runs and requires exit 0, returning stdout.
func ok(t *testing.T, args ...string) string {
	t.Helper()
	r := bbs(t, args...)
	lastStderr = r.err
	if r.code != 0 {
		t.Fatalf("bbs %s: exit %d, stderr: %s", strings.Join(args, " "), r.code, firstN(r.err, 300))
	}
	return r.out
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

var (
	reDate    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	reHash    = regexp.MustCompile(`^[0-9a-f]{11}$`)
	reMore    = regexp.MustCompile(`^\(more: --start \d+\)$`)
	reStat    = regexp.MustCompile(`^\+\d+ -\d+ (.+)$`)
	reChange  = regexp.MustCompile(`^(ADD|MODIFY|DELETE|MOVE|COPY|UNKNOWN) (.+)$`)
	reAnchor  = regexp.MustCompile(`(?m)^#\d+ \S+ \d{4}-\d{2}-\d{2} \S+:\d+`)
	reReply   = regexp.MustCompile(`(?m)^ {2,}#\d+ \S+ \d{4}-\d{2}-\d{2}`)
	reHit     = regexp.MustCompile(`^  \d+: `)
	reFiles   = regexp.MustCompile(`^\(\d+ files?\)$`)
	reHeader  = regexp.MustCompile(`^[^\s:]+/[^\s:]+:\S+`)
	reTotals  = regexp.MustCompile(`^\d+ files?, \+\d+ -\d+$`)
	repoRegex = regexp.MustCompile(`^[~\w.-]+/[\w.-]+$`)
)

func lines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// table parses a TSV list: checks the header and column count, strips the
// more-hint, and returns rows (split into columns) and whether a hint was seen.
func table(t *testing.T, out string, header ...string) (rows [][]string, more bool) {
	t.Helper()
	ls := lines(out)
	if len(ls) == 0 { // an empty list prints nothing on stdout; stderr must say why
		if !strings.Contains(lastStderr, "no results") {
			t.Fatalf("empty stdout without `no results` on stderr: %q", firstN(lastStderr, 200))
		}
		return nil, false
	}
	if got := strings.Split(ls[0], "\t"); strings.Join(got, "|") != strings.Join(header, "|") {
		t.Fatalf("header = %q, want %v", ls[0], header)
	}
	ls = ls[1:]
	// the more-hint is on stderr (of the latest ok() call), never in the rows
	for _, l := range strings.Split(lastStderr, "\n") {
		if reMore.MatchString(l) {
			more = true
		}
	}
	for _, l := range ls {
		cols := strings.Split(l, "\t")
		if len(cols) != len(header) {
			t.Fatalf("row has %d columns, want %d: %q", len(cols), len(header), firstN(l, 200))
		}
		rows = append(rows, cols)
	}
	return rows, more
}

// liveKV parses "key: value" lines (first occurrence wins; stops at a blank line).
func liveKV(out string) map[string]string {
	m := map[string]string{}
	for _, l := range lines(out) {
		if l == "" {
			break
		}
		if k, v, found := strings.Cut(l, ": "); found && !strings.Contains(k, " ") {
			if _, dup := m[k]; !dup {
				m[k] = v
			}
		}
	}
	return m
}

func needKeys(t *testing.T, m map[string]string, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if m[k] == "" {
			t.Errorf("missing or empty key %q", k)
		}
	}
}

type fixtures struct {
	repo, pr, cmtRepo, cmtPR, search, proj string
}

func liveFix() fixtures {
	f := fixtures{
		repo:   liveEnv("BBS_LIVE_REPO", "ZETA/zeta-marketplace"),
		pr:     liveEnv("BBS_LIVE_PR", "9"),
		search: liveEnv("BBS_LIVE_SEARCH", "PimRestApiImpl"),
	}
	f.cmtRepo, f.cmtPR, _ = strings.Cut(liveEnv("BBS_LIVE_COMMENTS", "ACME/acme-site:4711"), ":")
	f.proj, _, _ = strings.Cut(f.cmtRepo, "/")
	return f
}

func TestLiveGuardDeniesWrites(t *testing.T) {
	// Every subcommand whose usage line is marked "(write)" in the command registry
	// must be in the denylist; verified without any network call.
	writes := 0
	for _, c := range registry {
		for _, l := range strings.Split(c.usage, "\n") {
			w := strings.Fields(l)
			if len(w) < 3 || w[0] != c.name || !strings.HasSuffix(strings.TrimSpace(l), "(write)") {
				continue
			}
			subs := strings.Split(w[1], "|")
			if liveReadGroups[w[1]] && len(w) > 2 {
				// the group also lists (a read): its leaf words are the denied ones
				if liveDenied[w[1]] {
					t.Errorf("read group %q (%s) must not be in liveDenied", w[1], c.name)
				}
				subs = strings.Split(w[2], "|")
			}
			for _, sub := range subs {
				writes++
				if !liveDenied[sub] {
					t.Errorf("write subcommand %q (%s) missing from liveDenied", sub, c.name)
				}
			}
		}
	}
	if writes == 0 {
		t.Error("found no (write) subcommands in the registry; usage format changed?")
	}
}

func TestLiveAPIGet(t *testing.T) {
	requireLive(t)
	out := ok(t, "api", "get", "/application-properties")
	if !strings.Contains(out, `"version"`) {
		t.Errorf("api get /application-properties: no version in %q", firstN(out, 200))
	}
	r := bbs(t, "api", "get", "https://example.com/rest/x")
	if r.code != 2 {
		t.Errorf("an absolute URL must be a usage error, got exit %d", r.code)
	}
}

func TestLiveServerInfoAndMe(t *testing.T) {
	requireLive(t)
	t.Run("serverinfo", func(t *testing.T) {
		m := liveKV(ok(t, "serverinfo"))
		needKeys(t, m, "version", "url")
		if !strings.HasSuffix(m["url"], "/git") {
			t.Errorf("url %q should end with /git", m["url"])
		}
		if !regexp.MustCompile(`^\d+(\.\d+)+`).MatchString(m["version"]) {
			t.Errorf("version %q should be dotted numeric (e.g. 10.2.9)", m["version"])
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(liveCfg), "cache.json")); err != nil {
			t.Errorf("context-path cache not written to BITBUCKET_CONFIG dir: %v", err)
		}
	})
	t.Run("me", func(t *testing.T) {
		m := liveKV(ok(t, "me"))
		needKeys(t, m, "username")
	})
	t.Run("check", func(t *testing.T) {
		m := liveKV(ok(t, "check"))
		needKeys(t, m, "url", "user", "version", "token")
		if m["token"] != "BITBUCKET_TOKEN" {
			t.Errorf("token source %q, want BITBUCKET_TOKEN (the temporary config holds none)", m["token"])
		}
	})
}

func TestLiveDiscovery(t *testing.T) {
	requireLive(t)
	f := liveFix()
	proj, _, _ := strings.Cut(f.repo, "/")

	t.Run("project list", func(t *testing.T) {
		rows, more := table(t, ok(t, "project", "list", "--limit", "2"), "KEY", "NAME")
		if len(rows) == 0 || len(rows) > 2 {
			t.Errorf("rows = %d", len(rows))
		}
		if !more {
			t.Errorf("expected more-hint with --limit 2")
		}
	})
	t.Run("project list json more-hint on stderr", func(t *testing.T) {
		r := bbs(t, "project", "list", "--limit", "1", "--json")
		if r.code != 0 {
			t.Fatalf("exit %d: %s", r.code, firstN(r.err, 300))
		}
		var v any
		if err := json.Unmarshal([]byte(r.out), &v); err != nil {
			t.Fatalf("stdout is not valid JSON: %v", err)
		}
		if strings.Contains(r.out, "(more:") {
			t.Errorf("more-hint leaked into stdout")
		}
		if !reMore.MatchString(strings.TrimSpace(r.err)) {
			t.Errorf("stderr = %q, want more-hint", firstN(r.err, 100))
		}
	})
	t.Run("repo list", func(t *testing.T) {
		rows, _ := table(t, ok(t, "repo", "list", "--project", proj, "--limit", "3"), "REPO", "DESCRIPTION")
		if len(rows) == 0 {
			t.Fatal("no repos")
		}
		for _, r := range rows {
			if !strings.HasPrefix(strings.ToLower(r[0]), strings.ToLower(proj)+"/") {
				t.Errorf("repo %q not in project %s", r[0], proj)
			}
		}
	})
	t.Run("repo view", func(t *testing.T) {
		m := liveKV(ok(t, "repo", "view", f.repo))
		needKeys(t, m, "repo", "name", "default", "ssh", "http")
		if !strings.EqualFold(m["repo"], f.repo) {
			t.Errorf("repo = %q, want %q", m["repo"], f.repo)
		}
	})
}

func TestLiveBranchesTagsCommits(t *testing.T) {
	requireLive(t)
	f := liveFix()

	t.Run("branch list", func(t *testing.T) {
		rows, _ := table(t, ok(t, "branch", "list", f.repo, "--limit", "50"), "NAME", "COMMIT")
		star := false
		for _, r := range rows {
			if strings.HasSuffix(r[0], "*") {
				star = true
			}
			if !reHash.MatchString(r[1]) {
				t.Errorf("commit %q is not 11 hex", r[1])
			}
		}
		if !star {
			t.Error("no default branch marked with *")
		}
	})
	t.Run("tag list", func(t *testing.T) {
		rows, _ := table(t, ok(t, "tag", "list", f.repo, "--limit", "3"), "NAME", "COMMIT")
		for _, r := range rows {
			if !reHash.MatchString(r[1]) {
				t.Errorf("commit %q is not 11 hex", r[1])
			}
		}
	})

	var hash, other string
	t.Run("commit list", func(t *testing.T) {
		rows, more := table(t, ok(t, "commit", "list", f.repo, "--limit", "2"), "HASH", "DATE", "AUTHOR", "MESSAGE")
		if len(rows) != 2 || !more {
			t.Fatalf("rows=%d more=%v, want 2 rows and a more-hint", len(rows), more)
		}
		for _, r := range rows {
			if !reHash.MatchString(r[0]) || !reDate.MatchString(r[1]) {
				t.Errorf("bad hash/date in %q", r[:2])
			}
		}
		hash, other = rows[0][0], rows[1][0]
		// the more-hint is on stderr, not on stdout
		ls := lines(ok(t, "commit", "list", f.repo, "--limit", "2"))
		if reMore.MatchString(ls[len(ls)-1]) || !reMore.MatchString(strings.TrimSpace(lastStderr)) {
			t.Errorf("last stdout line = %q, stderr = %q", ls[len(ls)-1], lastStderr)
		}
	})
	if hash == "" {
		return
	}
	t.Run("commit view and diff --path", func(t *testing.T) {
		for _, h := range []string{hash, other} {
			out := ok(t, "commit", "view", f.repo, h)
			m := liveKV(out)
			needKeys(t, m, "commit", "author", "date")
			if len(m["commit"]) != 11 || !(strings.HasPrefix(h, m["commit"]) || strings.HasPrefix(m["commit"], h)) {
				t.Errorf("commit = %q, want 11 chars matching %s", m["commit"], h)
			}
			for _, l := range lines(out) {
				if c := reChange.FindStringSubmatch(l); c != nil && c[1] != "DELETE" {
					d := ok(t, "commit", "diff", f.repo, h, "--path", c[2])
					if !strings.HasPrefix(d, "diff --git a/") {
						t.Errorf("commit diff starts with %q", firstN(d, 40))
					}
					return
				}
			}
		}
		t.Skip("neither of the two latest commits has a changed file to diff")
	})
}

func TestLiveFiles(t *testing.T) {
	requireLive(t)
	f := liveFix()

	t.Run("file ls", func(t *testing.T) {
		ls := lines(ok(t, "file", "ls", f.repo, "."))
		dirs, files := 0, 0
		for _, l := range ls {
			if strings.HasSuffix(l, "/") {
				dirs++
			} else {
				files++
			}
		}
		if dirs == 0 || files == 0 {
			t.Errorf("dirs=%d files=%d, want both > 0", dirs, files)
		}
		if !strings.Contains(strings.Join(ls, "\n"), "README.md") {
			t.Error("README.md not listed at root")
		}
	})
	t.Run("file cat --lines", func(t *testing.T) {
		out := ok(t, "file", "cat", f.repo, "README.md", "--lines", "1:3")
		if n := len(lines(out)); n == 0 || n > 3 {
			t.Errorf("got %d lines, want 1..3", n)
		}
	})
	t.Run("file cat --at -n", func(t *testing.T) {
		out := ok(t, "file", "cat", f.repo, "README.md", "--at", "main", "--lines", "1:2", "-n")
		if !regexp.MustCompile(`^\s*1\b`).MatchString(out) {
			t.Errorf("numbered output starts with %q", firstN(out, 30))
		}
	})
	t.Run("attachment get", func(t *testing.T) {
		spec := os.Getenv("BBS_LIVE_ATTACHMENT")
		if spec == "" {
			t.Skip("set BBS_LIVE_ATTACHMENT=PROJ/repo:ID to check attachment get")
		}
		ar, aid, _ := strings.Cut(spec, ":")
		out := ok(t, "attachment", "get", ar, aid)
		if out == "" {
			t.Fatal("empty output")
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ok(t, "attachment", "get", ar, aid, "--json")), &m); err != nil {
			t.Fatal(err)
		}
		if m["repo"] != ar || fmt.Sprint(m["id"]) != aid || m["size"] == nil || m["contentType"] == "" {
			t.Errorf("unexpected --json: %v", m)
		}
	})
	t.Run("file find glob", func(t *testing.T) {
		ls := lines(ok(t, "file", "find", f.repo, "*.md"))
		if len(ls) == 0 {
			t.Fatal("no matches")
		}
		for _, l := range ls {
			if reMore.MatchString(l) {
				t.Errorf("more-hint on stdout: %q", l)
				continue
			}
			if !strings.HasSuffix(l, ".md") {
				t.Errorf("%q does not match *.md", l)
			}
		}
	})
}

func TestLiveSearch(t *testing.T) {
	requireLive(t)
	f := liveFix()
	out := ok(t, "search", f.search, "--project", f.proj, "--limit", "2")
	ls := lines(out)
	if len(ls) < 3 {
		t.Fatalf("too little output: %q", firstN(out, 200))
	}
	headers, hits, footer := 0, 0, false
	for _, l := range ls {
		switch {
		case reHeader.MatchString(l) && !strings.HasPrefix(l, " "):
			headers++
		case reHit.MatchString(l):
			hits++
		case reFiles.MatchString(l):
			footer = true
		}
	}
	if headers == 0 || hits == 0 || !footer {
		t.Errorf("headers=%d hits=%d footer=%v", headers, hits, footer)
	}
}

func TestLiveCompareAndBuild(t *testing.T) {
	requireLive(t)
	f := liveFix()
	rows, _ := table(t, ok(t, "branch", "list", f.repo, "--limit", "10"), "NAME", "COMMIT")
	var others []string
	for _, r := range rows {
		if !strings.HasSuffix(r[0], "*") {
			others = append(others, r[0])
		}
	}
	t.Run("compare", func(t *testing.T) {
		if len(others) == 0 {
			t.Skip("repo has only one branch")
		}
		if len(others) > 4 {
			others = others[:4]
		}
		for _, b := range others {
			out := ok(t, "compare", f.repo, "--from", "main", "--to", b)
			if strings.TrimSpace(out) == "" {
				t.Errorf("compare main..%s printed nothing", b)
			}
			st := lines(ok(t, "compare", f.repo, "--from", "main", "--to", b, "--stat"))
			if len(st) == 0 { // no diff: empty stdout
				continue
			}
			if len(st) < 2 || !reTotals.MatchString(st[len(st)-1]) {
				t.Errorf("compare --stat for %s: bad totals line in %q", b, firstN(strings.Join(st, "\n"), 200))
			}
			return
		}
	})
	t.Run("build status", func(t *testing.T) {
		out := ok(t, "build", "status", f.repo, "main")
		if strings.TrimSpace(out) == "" {
			return
		}
		table(t, out, "STATE", "KEY", "NAME", "DATE", "URL")
	})
}

func TestLivePullRequests(t *testing.T) {
	requireLive(t)
	f := liveFix()

	t.Run("pr list", func(t *testing.T) {
		rows, _ := table(t, ok(t, "pr", "list", f.repo, "--limit", "3"), "ID", "AUTHOR", "FROM>TO", "REVIEW", "UPDATED", "TITLE")
		for _, r := range rows {
			if !reDate.MatchString(r[4]) || !strings.Contains(r[2], ">") {
				t.Errorf("bad row %q", r[:5])
			}
		}
	})
	t.Run("pr list --role author", func(t *testing.T) {
		rows, _ := table(t, ok(t, "pr", "list", "--role", "author", "--limit", "3"), "ID", "REPO", "AUTHOR", "FROM>TO", "REVIEW", "UPDATED", "TITLE")
		for _, r := range rows {
			if !repoRegex.MatchString(r[1]) || !reDate.MatchString(r[5]) {
				t.Errorf("bad row %q", r[:6])
			}
		}
	})
	t.Run("pr list --state ALL adds STATE", func(t *testing.T) {
		rows, _ := table(t, ok(t, "pr", "list", f.repo, "--state", "ALL", "--limit", "3"), "ID", "AUTHOR", "STATE", "FROM>TO", "REVIEW", "UPDATED", "TITLE")
		for _, r := range rows {
			if r[2] != "OPEN" && r[2] != "MERGED" && r[2] != "DECLINED" {
				t.Errorf("bad state %q", r[2])
			}
		}
	})
	t.Run("pr list --from finds the fixture by source branch", func(t *testing.T) {
		from := liveKV(ok(t, "pr", "view", f.repo, f.pr))["from"]
		if from == "" {
			t.Skip("fixture PR has no source branch")
		}
		rows, _ := table(t, ok(t, "pr", "list", f.repo, "--from", from, "--state", "ALL", "--limit", "0"), "ID", "AUTHOR", "STATE", "FROM>TO", "REVIEW", "UPDATED", "TITLE")
		found := false
		for _, r := range rows {
			found = found || r[0] == f.pr
		}
		if !found {
			t.Errorf("PR %s not among the %d PRs from %s", f.pr, len(rows), from)
		}
	})
	t.Run("pr list --limit 1 more-hint", func(t *testing.T) {
		out := ok(t, "pr", "list", f.repo, "--state", "ALL", "--limit", "1")
		ls := lines(out)
		// Only assert the hint when the repo has more than one PR; it is on stderr.
		if len(ls) > 2 && !reMore.MatchString(strings.TrimSpace(lastStderr)) {
			t.Errorf("stderr %q, want the more-hint", lastStderr)
		}
		if reMore.MatchString(ls[len(ls)-1]) {
			t.Errorf("more-hint on stdout: %q", ls[len(ls)-1])
		}
	})
	t.Run("pr view", func(t *testing.T) {
		m := liveKV(ok(t, "pr", "view", f.repo, f.pr))
		needKeys(t, m, "pr", "title", "state", "author", "from", "head", "to", "created", "updated")
		if !reHash.MatchString(m["head"]) {
			t.Errorf("head = %q, want 11 hex chars", m["head"])
		}
		if m["pr"] != f.pr {
			t.Errorf("pr = %q", m["pr"])
		}
		if !reDate.MatchString(m["created"]) || !reDate.MatchString(m["updated"]) {
			t.Errorf("bad dates %q %q", m["created"], m["updated"])
		}
	})

	var path string
	t.Run("pr diff --stat", func(t *testing.T) {
		ls := lines(ok(t, "pr", "diff", f.repo, f.pr, "--stat"))
		if len(ls) < 2 {
			t.Fatalf("output %q", firstN(strings.Join(ls, "\n"), 200))
		}
		if !reTotals.MatchString(ls[len(ls)-1]) {
			t.Errorf("totals line = %q", ls[len(ls)-1])
		}
		for _, l := range ls[:len(ls)-1] {
			m := reStat.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("bad stat line %q", l)
			}
			if path == "" {
				path = m[1]
			}
		}
	})
	t.Run("pr changes", func(t *testing.T) {
		ls := lines(ok(t, "pr", "changes", f.repo, f.pr))
		if len(ls) == 0 {
			t.Fatal("no changes")
		}
		for _, l := range ls {
			if reMore.MatchString(l) {
				t.Errorf("more-hint on stdout: %q", l)
				continue
			}
			if !reChange.MatchString(l) {
				t.Errorf("bad change line %q", l)
			}
		}
	})
	t.Run("pr diff --path", func(t *testing.T) {
		if path == "" {
			t.Skip("no path discovered")
		}
		out := ok(t, "pr", "diff", f.repo, f.pr, "--path", path)
		if !strings.HasPrefix(out, "diff --git a/") {
			t.Errorf("starts with %q", firstN(out, 40))
		}
	})
	t.Run("pr commits", func(t *testing.T) {
		rows, _ := table(t, ok(t, "pr", "commits", f.repo, f.pr, "--limit", "5"), "HASH", "DATE", "AUTHOR", "MESSAGE")
		if len(rows) == 0 {
			t.Fatal("no commits")
		}
		for _, r := range rows {
			if !reHash.MatchString(r[0]) || !reDate.MatchString(r[1]) {
				t.Errorf("bad row %q", r[:2])
			}
		}
	})
	t.Run("pr comments", func(t *testing.T) {
		out := ok(t, "pr", "comments", f.cmtRepo, f.cmtPR)
		if !reAnchor.MatchString(out) {
			t.Error("no inline path:line anchored comment found")
		}
		if !reReply.MatchString(out) {
			t.Error("no indented reply found")
		}
	})
}

func TestLivePrCommentView(t *testing.T) {
	requireLive(t)
	f := liveFix()
	var acts []struct {
		Comment struct {
			ID       int `json:"id"`
			Comments []struct {
				ID int `json:"id"`
			} `json:"comments"`
		} `json:"comment"`
	}
	if err := json.Unmarshal([]byte(ok(t, "pr", "comments", f.cmtRepo, f.cmtPR, "--json")), &acts); err != nil {
		t.Fatal(err)
	}
	rootID, replyID := 0, 0
	for _, a := range acts {
		if a.Comment.ID == 0 {
			continue
		}
		if rootID == 0 {
			rootID = a.Comment.ID
		}
		if replyID == 0 && len(a.Comment.Comments) > 0 {
			rootID, replyID = a.Comment.ID, a.Comment.Comments[0].ID
		}
	}
	if rootID == 0 {
		t.Skip("no comments on the fixture PR")
	}
	view := func(id int) string {
		return ok(t, "pr", "comment", "view", f.cmtRepo, f.cmtPR, fmt.Sprint(id))
	}
	out := view(rootID)
	for _, want := range []string{"id: " + fmt.Sprint(rootID) + "\n", "author: ", "version: ", "thread-resolved: ", "editable: "} {
		if !strings.Contains(out, want) {
			t.Errorf("root view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "root: ") {
		t.Errorf("a root has no root line:\n%s", out)
	}
	if replyID != 0 {
		if out := view(replyID); !strings.Contains(out, "\nroot: "+fmt.Sprint(rootID)+"\n") {
			t.Errorf("reply %d should name root %d:\n%s", replyID, rootID, out)
		}
	}
}

func TestLiveRepoInference(t *testing.T) {
	requireLive(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	f := liveFix()
	lower := strings.ToLower(f.repo)
	for name, url := range map[string]string{
		"ssh":   "ssh://git@bitbucket.example.com:7999/" + lower + ".git",
		"https": "https://bitbucket.example.com/git/scm/" + lower + ".git",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", url}} {
				c := exec.Command("git", args...)
				c.Dir = dir
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, firstN(string(out), 200))
				}
			}
			r := bbsIn(t, dir, "repo", "view")
			if r.code != 0 {
				t.Fatalf("repo view: exit %d: %s", r.code, firstN(r.err, 300))
			}
			if got := liveKV(r.out)["repo"]; !strings.EqualFold(got, f.repo) {
				t.Errorf("repo view resolved %q, want %q", got, f.repo)
			}
			r = bbsIn(t, dir, "pr", "view", f.pr)
			if r.code != 0 {
				t.Fatalf("pr view: exit %d: %s", r.code, firstN(r.err, 300))
			}
			if got := liveKV(r.out)["pr"]; got != f.pr {
				t.Errorf("pr view resolved pr %q, want %s", got, f.pr)
			}
		})
	}
}

func TestLiveErrorPaths(t *testing.T) {
	requireLive(t)
	f := liveFix()
	t.Run("nonexistent PR", func(t *testing.T) {
		r := bbs(t, "pr", "view", f.repo, "99999999")
		if r.code != 1 || !strings.Contains(r.err, "not found") {
			t.Errorf("exit %d, stderr %q; want 1 and 'not found'", r.code, firstN(r.err, 200))
		}
		if r.out != "" {
			t.Errorf("stdout should be empty, got %q", firstN(r.out, 100))
		}
	})
	t.Run("unknown command", func(t *testing.T) {
		r := bbs(t, "frobnicate")
		if r.code != 2 {
			t.Errorf("exit %d, want 2", r.code)
		}
		if n := len(lines(r.err)); n != 1 {
			t.Errorf("stderr has %d lines, want 1: %q", n, firstN(r.err, 200))
		}
		if r.out != "" {
			t.Errorf("stdout should be empty")
		}
		// The failed run was logged next to the temporary config, never in ~.
		b, err := os.ReadFile(filepath.Join(filepath.Dir(liveCfg), "bbs.log"))
		if err != nil || !strings.Contains(string(b), `"kind":"unknown"`) || !strings.Contains(string(b), "frobnicate") {
			t.Errorf("no unknown-command record in the temporary bbs.log: %v %q", err, firstN(string(b), 200))
		}
	})
}

// lastLine is the last non-empty line of out ("" for none).
func lastLine(out string) string {
	ls := lines(out)
	if len(ls) == 0 {
		return ""
	}
	return ls[len(ls)-1]
}

// diffTotals counts a unified diff the way the server's diff-stats-summary does:
// files, and the added and deleted lines inside hunks.
func diffTotals(diff string) (files, added, deleted int) {
	inHunk := false
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			files++
			inHunk = false
		case strings.HasPrefix(l, "@@"):
			inHunk = true
		case inHunk && strings.HasPrefix(l, "+"):
			added++
		case inHunk && strings.HasPrefix(l, "-"):
			deleted++
		}
	}
	return
}

// 0.2.0: --shortstat prints the totals from one diff-stats-summary request, and they equal the
// totals line of --stat (pr diff, compare) or the counts of the unified diff (commit diff).
func TestLiveShortstat(t *testing.T) {
	requireLive(t)
	f := liveFix()
	t.Run("pr diff", func(t *testing.T) {
		stat := lastLine(ok(t, "pr", "diff", f.repo, f.pr, "--stat"))
		short := strings.TrimSpace(ok(t, "pr", "diff", f.repo, f.pr, "--shortstat"))
		if !reTotals.MatchString(short) || short != stat {
			t.Errorf("--shortstat %q, --stat totals %q", short, stat)
		}
		if r := bbs(t, "pr", "diff", f.repo, f.pr, "--shortstat", "--stat"); r.code != 2 {
			t.Errorf("--shortstat with --stat: exit %d, want 2", r.code)
		}
	})
	t.Run("compare", func(t *testing.T) {
		rows, _ := table(t, ok(t, "branch", "list", f.repo, "--limit", "10"), "NAME", "COMMIT")
		checked := 0
		for _, r := range rows {
			if strings.HasSuffix(r[0], "*") || checked == 3 {
				continue
			}
			stat := lastLine(ok(t, "compare", f.repo, "--from", "main", "--to", r[0], "--stat"))
			short := strings.TrimSpace(ok(t, "compare", f.repo, "--from", "main", "--to", r[0], "--shortstat"))
			if stat == "" { // no diff: both say `no results`
				if short != "" {
					t.Errorf("compare main..%s: --stat empty but --shortstat %q", r[0], short)
				}
				continue
			}
			checked++
			if short != stat {
				t.Errorf("compare main..%s: --shortstat %q, --stat totals %q", r[0], short, stat)
			}
		}
		if checked == 0 {
			t.Skip("no branch differs from main")
		}
	})
	t.Run("commit diff", func(t *testing.T) {
		rows, _ := table(t, ok(t, "commit", "list", f.repo, "--limit", "5"), "HASH", "DATE", "AUTHOR", "MESSAGE")
		checked := 0
		for _, r := range rows {
			diff := ok(t, "commit", "diff", f.repo, r[0])
			files, added, deleted := diffTotals(diff)
			if files == 0 {
				continue
			}
			checked++
			short := strings.TrimSpace(ok(t, "commit", "diff", f.repo, r[0], "--shortstat"))
			want := fmt.Sprintf("%d files, +%d -%d", files, added, deleted)
			if short != want {
				t.Errorf("commit %s: --shortstat %q, counted %q", r[0], short, want)
			}
			if checked == 2 {
				return
			}
		}
		if checked == 0 {
			t.Skip("none of the latest commits has a diff")
		}
	})
}

// 0.2.0: pr view reads withProperties, so it shows the comment and task counts.
func TestLivePrViewProperties(t *testing.T) {
	requireLive(t)
	f := liveFix()
	for _, p := range [][2]string{{f.repo, f.pr}, {f.cmtRepo, f.cmtPR}} {
		m := liveKV(ok(t, "pr", "view", p[0], p[1]))
		if !regexp.MustCompile(`^\d+$`).MatchString(m["comments"]) {
			t.Errorf("%s #%s: comments = %q, want a number", p[0], p[1], m["comments"])
		}
		if !regexp.MustCompile(`^\d+ open, \d+ resolved$`).MatchString(m["tasks"]) {
			t.Errorf("%s #%s: tasks = %q, want `N open, M resolved`", p[0], p[1], m["tasks"])
		}
		if d := m["diff"]; d != "" && !reTotals.MatchString(d) {
			t.Errorf("%s #%s: diff = %q", p[0], p[1], d)
		}
	}
}

// 0.2.0: the repo-configuration reads answer exit 0 with `no results` or rows, whatever the repo's settings.
func TestLiveRepoSettingsReads(t *testing.T) {
	requireLive(t)
	f := liveFix()
	t.Run("build required", func(t *testing.T) {
		rows, _ := table(t, ok(t, "build", "required", f.cmtRepo), "ID", "KEYS", "REF", "EXEMPT", "PR", "QUEUE")
		for _, r := range rows {
			if (r[4] != "true" && r[4] != "false") || (r[5] != "true" && r[5] != "false") {
				t.Errorf("bad PR/QUEUE in %q", r)
			}
		}
	})
	t.Run("repo default-tasks", func(t *testing.T) {
		table(t, ok(t, "repo", "default-tasks", f.cmtRepo), "ID", "SOURCE", "TARGET", "DESCRIPTION")
	})
	t.Run("repo default-tasks --project", func(t *testing.T) {
		table(t, ok(t, "repo", "default-tasks", "--project", f.proj), "ID", "SOURCE", "TARGET", "DESCRIPTION")
	})
	t.Run("repo merge-queue", func(t *testing.T) {
		table(t, ok(t, "repo", "merge-queue", f.cmtRepo), "ID", "BRANCH", "ENABLED", "MAX")
	})
}
