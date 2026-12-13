package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

// logFile points the usage log at a temporary file and returns its path.
func logFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bbs.log")
	t.Setenv("BBS_LOG_FILE", p)
	t.Setenv("BBS_LOG", "")
	logInTests = true // logRun is a no-op under go test unless a test opts in
	t.Cleanup(func() { logInTests = false })
	return p
}

// logLines reads the records back (nil if the file doesn't exist).
func logLines(t *testing.T, p string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("bad log line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

func TestLogKind(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		kind string
	}{
		{"success", nil, "ok"},
		{"help", flag.ErrHelp, "help"},
		{"bare bbs is unknown, not usage", errNoCommand, "unknown"},
		{"unknown command", unknownError("unknown command"), "unknown"},
		{"usage", usageError("bad"), "usage"},
		{"api", &client.Error{Status: 404}, "api"},
		{"wrapped api", fmt.Errorf("x: %w", &client.Error{Status: 400}), "api"},
		{"other", errors.New("boom"), "error"},
	} {
		if got := logKind(tc.err); got != tc.kind {
			t.Errorf("%s: kind %q, want %q", tc.name, got, tc.kind)
		}
	}
}

func TestRedactArgs(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"pr", "comment", "--body", "secret text"}, []string{"pr", "comment", "--body", "<11 chars>"}},
		{[]string{"pr", "comment", "--body=secret"}, []string{"pr", "comment", "--body=<6 chars>"}},
		{[]string{"pr", "comment", "-body", "secret"}, []string{"pr", "comment", "-body", "<6 chars>"}},
		{[]string{"pr", "merge", "-message=héllo"}, []string{"pr", "merge", "-message=<5 chars>"}},
		{[]string{"pr", "create", "--title", "t", "--description=dd", "--from", "feature/x"}, []string{"pr", "create", "--title", "<1 chars>", "--description=<2 chars>", "--from", "feature/x"}},
		{[]string{"pr", "comment", "--body"}, []string{"pr", "comment", "--body"}},
		{[]string{"search", "--", "--body", "x"}, []string{"search", "--", "--body", "x"}},
		{[]string{"search", "bodyguard", "--limit", "3"}, []string{"search", "bodyguard", "--limit", "3"}},
	} {
		in := append([]string(nil), tc.in...)
		if got := redactArgs(in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.in, got, tc.want)
		}
		if !reflect.DeepEqual(in, tc.in) {
			t.Errorf("%v: redactArgs modified its input: %v", tc.in, in)
		}
	}
}

func TestLogRunRecord(t *testing.T) {
	p := logFile(t)
	t.Setenv("CLAUDECODE", "1")
	logRun([]string{"pr", "coment", "--body", "hello"}, unknownError(`unknown subcommand "coment"`), 2, "unknown", 3*time.Millisecond)
	logRun([]string{"pr", "view", "1"}, &client.Error{Status: 404, Messages: []string{"nope"}}, 1, "api", 0)
	recs := logLines(t, p)
	if len(recs) != 2 {
		t.Fatalf("records: %v", recs)
	}
	r := recs[0]
	if r["kind"] != "unknown" || r["exit"] != float64(2) || r["agent"] != true || r["ms"] != float64(3) ||
		!strings.Contains(r["err"].(string), "coment") || r["v"] == "" || r["cwd"] == "" {
		t.Errorf("record: %v", r)
	}
	if _, err := time.Parse(time.RFC3339, r["ts"].(string)); err != nil {
		t.Errorf("ts: %v", err)
	}
	if got := r["args"].([]any); got[3] != "<5 chars>" {
		t.Errorf("body not redacted: %v", got)
	}
	if recs[1]["status"] != float64(404) || recs[1]["kind"] != "api" {
		t.Errorf("api record: %v", recs[1])
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", fi, err)
	}
}

func TestLogRunModes(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want int // records after: failure, success, help
	}{
		{"", 1},
		{"off", 0},
		{"all", 3},
	} {
		p := logFile(t)
		t.Setenv("BBS_LOG", tc.mode)
		logRun([]string{"nosuch"}, unknownError("x"), 2, "unknown", 0)
		logRun([]string{"me"}, nil, 0, "ok", 0)
		logRun([]string{"me", "-h"}, flag.ErrHelp, 0, "help", 0)
		if n := len(logLines(t, p)); n != tc.want {
			t.Errorf("BBS_LOG=%q: %d records, want %d", tc.mode, n, tc.want)
		}
	}
}

func TestLogRotation(t *testing.T) {
	p := logFile(t)
	old := logMaxBytes
	logMaxBytes = 300
	t.Cleanup(func() { logMaxBytes = old })
	for i := 0; i < 8; i++ {
		logRun([]string{"nosuch", fmt.Sprint(i)}, unknownError("x"), 2, "unknown", 0)
	}
	if _, err := os.Stat(p + ".1"); err != nil {
		t.Fatalf("no rotated file: %v", err)
	}
	cur, _ := os.ReadFile(p)
	if len(cur) == 0 || int64(len(cur)) > logMaxBytes+400 {
		t.Errorf("current log is %d bytes", len(cur))
	}
	// The newest record is in the current file; one generation is kept.
	recs := logLines(t, p)
	if last := recs[len(recs)-1]["args"].([]any); last[1] != "7" {
		t.Errorf("newest record missing: %v", last)
	}
	if _, err := os.Stat(p + ".2"); err == nil {
		t.Error("more than one generation kept")
	}
}

func TestLogUnwritableNeverFails(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	os.WriteFile(blocker, []byte("x"), 0o600)
	t.Setenv("BBS_LOG_FILE", filepath.Join(blocker, "sub", "bbs.log")) // parent is a file
	t.Setenv("BBS_LOG", "")
	out := capture(func() { logRun([]string{"nosuch"}, unknownError("x"), 2, "unknown", 0) })
	if out != "" {
		t.Errorf("logging printed %q", out)
	}
}

func TestLogRunCreatesDir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new", "bbs.log")
	t.Setenv("BBS_LOG_FILE", p)
	t.Setenv("BBS_LOG", "")
	logInTests = true
	t.Cleanup(func() { logInTests = false })
	logRun([]string{"nosuch"}, unknownError("x"), 2, "unknown", 0)
	if len(logLines(t, p)) != 1 {
		t.Error("record not written to a new directory")
	}
}

// seedLog writes raw JSONL records so tests control the dates.
func seedLog(t *testing.T, p string, recs ...string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(strings.Join(recs, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	recA = `{"ts":"2026-10-20T10:00:00+02:00","v":"abc","kind":"unknown","exit":2,"args":["pr","coment","1"],"err":"unknown subcommand \"coment\" for pr (comment|list)","cwd":"/x","agent":true,"ms":1}`
	recB = `{"ts":"2026-10-21T10:00:00+02:00","v":"abc","kind":"unknown","exit":2,"args":["pr","coments","2"],"err":"unknown subcommand \"coments\" for pr (comment|list)","cwd":"/x","agent":true,"ms":1}`
	recC = `{"ts":"2026-10-22T10:00:00+02:00","v":"abc","kind":"usage","exit":2,"args":["pr","view","--bogus"],"err":"flag provided but not defined: -bogus","cwd":"/x","agent":false,"ms":1}`
	recD = `{"ts":"2026-10-23T10:00:00+02:00","v":"abc","kind":"api","exit":1,"status":404,"args":["pr","view","P/r","9"],"err":"bitbucket: HTTP 404: PR 9 not found in P/r","cwd":"/x","agent":false,"ms":9}`
)

func TestLogCommand(t *testing.T) {
	p := logFile(t)
	seedLog(t, p, recA, recB, recC, recD)

	t.Run("default is newest first TSV", func(t *testing.T) {
		out := runOut(t, "log")
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if lines[0] != "date\tkind\texit\targs\terror" || len(lines) != 5 {
			t.Fatalf("%q", out)
		}
		if !strings.HasPrefix(lines[1], "2026-10-23\tapi\t1\tpr view P/r 9\t") || !strings.HasPrefix(lines[4], "2026-10-20\tunknown\t2\tpr coment 1\t") {
			t.Errorf("order or columns: %q", out)
		}
	})
	t.Run("kind", func(t *testing.T) {
		out := runOut(t, "log", "--kind", "unknown")
		if strings.Count(out, "\n") != 3 || strings.Contains(out, "\tapi\t") {
			t.Errorf("%q", out)
		}
	})
	t.Run("since", func(t *testing.T) {
		out := runOut(t, "log", "--since", "2026-10-22")
		if strings.Count(out, "\n") != 3 || strings.Contains(out, "coment") {
			t.Errorf("%q", out)
		}
	})
	t.Run("group collapses quoted input and sorts by count", func(t *testing.T) {
		out := runOut(t, "log", "--group")
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if lines[0] != "count\tkind\tcommand\terror" || len(lines) != 5 {
			t.Fatalf("%q", out)
		}
		// recA and recB differ only in the typo, which is in the command column,
		// so they are told apart there; counts tie and fall back to a stable order.
		if !strings.Contains(out, "1\tunknown\tpr coment\tunknown subcommand \"\" for pr") {
			t.Errorf("normalised error missing: %q", out)
		}
	})
	t.Run("group merges identical commands", func(t *testing.T) {
		seedLog(t, p, recA, recA, recC)
		out := runOut(t, "log", "--group")
		if !strings.HasPrefix(strings.Split(out, "\n")[1], "2\tunknown\tpr coment\t") {
			t.Errorf("%q", out)
		}
	})
	t.Run("json", func(t *testing.T) {
		seedLog(t, p, recA, recD)
		out := runOut(t, "log", "--json")
		var recs []map[string]any
		if err := json.Unmarshal([]byte(out), &recs); err != nil || len(recs) != 2 || recs[0]["kind"] != "api" {
			t.Errorf("%q %v", out, err)
		}
	})
	t.Run("limit and more hint", func(t *testing.T) {
		seedLog(t, p, recA, recB, recC, recD)
		out, se, _ := runBoth("log", "--limit", "2")
		if se != "(more: --start 2)\n" || strings.Count(out, "\n") != 3 {
			t.Errorf("%q %q", out, se)
		}
		out, se, _ = runBoth("log", "--limit", "2", "--start", "2")
		if se != "" || !strings.Contains(out, "2026-10-21") {
			t.Errorf("%q %q", out, se)
		}
	})
}

func TestLogCommandEmptyAndMissing(t *testing.T) {
	p := logFile(t)
	if out, se, _ := runBoth("log"); out != "" || se != "no results\n" {
		t.Errorf("missing file: %q %q", out, se)
	}
	if out := runOut(t, "log", "--json"); out != "[]\n" {
		t.Errorf("missing file --json: %q", out)
	}
	if out := runOut(t, "log", "--group", "--json"); out != "[]\n" {
		t.Errorf("--group --json: %q", out)
	}
	seedLog(t, p, recA)
	if out := runOut(t, "log", "--kind", "api", "--json"); out != "[]\n" {
		t.Errorf("no match --json: %q", out)
	}
}

func TestLogCommandAll(t *testing.T) {
	p := logFile(t)
	seedLog(t, p, recC)
	seedLog(t, p+".1", recA)
	if out := runOut(t, "log"); strings.Contains(out, "coment") {
		t.Errorf("rotated file read without --all: %q", out)
	}
	out := runOut(t, "log", "--all")
	if !strings.Contains(out, "coment") || strings.Index(out, "2026-10-22") > strings.Index(out, "2026-10-20") {
		t.Errorf("--all: %q", out)
	}
}

func TestLogCommandUsageErrors(t *testing.T) {
	logFile(t)
	for _, args := range [][]string{{"log", "--kind", "bogus"}, {"log", "--since", "yesterday"}, {"log", "extra"}} {
		if err := run(args); !errors.As(err, new(usageError)) {
			t.Errorf("%v: %T %v, want usageError", args, err, err)
		}
	}
}

func TestLogHelp(t *testing.T) {
	out := capture(func() { run([]string{"log", "-h"}) })
	if !strings.HasPrefix(out, "log ") || !strings.Contains(out, "--group") {
		t.Errorf("%q", out)
	}
	// the usage line lists every kind --kind accepts
	if line := strings.SplitN(out, "\n", 2)[0]; !strings.Contains(line, "--kind "+strings.Join(logKinds, "|")) {
		t.Errorf("usage line lacks the kinds %v: %q", logKinds, line)
	}
}
