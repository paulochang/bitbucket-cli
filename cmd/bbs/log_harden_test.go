package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// Prevents: the usage log being written by tests that did not opt in.
func TestLogRunNoOpUnderGoTest(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bbs.log")
	t.Setenv("BBS_LOG_FILE", p)
	t.Setenv("BBS_LOG", "")
	logRun([]string{"nosuch"}, unknownError("x"), 2, "unknown", 0)
	if _, err := os.Stat(p); err == nil {
		t.Error("logRun wrote under go test without an opt-in")
	}
	p = logFile(t) // the helper opts in
	logRun([]string{"nosuch"}, unknownError("x"), 2, "unknown", 0)
	if len(logLines(t, p)) != 1 {
		t.Error("logRun did not write after the opt-in")
	}
}

// Prevents: one huge record exceeding PIPE_BUF (4096) and interleaving with another process's append.
func TestLogRunLineCap(t *testing.T) {
	big := strings.Repeat("é", 5000)
	for name, tc := range map[string]struct {
		args []string
		err  error
	}{
		"long error":     {[]string{"pr", "view", "1"}, unknownError(big)},
		"long args":      {[]string{"pr", "view", big, "x"}, unknownError("short")},
		"many args":      {append([]string{"search"}, strings.Fields(strings.Repeat("word ", 3000))...), unknownError("short")},
		"both":           {[]string{"search", big}, unknownError(big)},
		"within the cap": {[]string{"me"}, unknownError("short")},
	} {
		p := logFile(t)
		logRun(tc.args, tc.err, 2, "unknown", 0)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(b) > 4001 { // the line plus its newline
			t.Errorf("%s: record is %d bytes, want at most 4000", name, len(b)-1)
		}
		recs := logLines(t, p) // fails the test on invalid JSON
		if len(recs) != 1 {
			t.Fatalf("%s: %d records", name, len(recs))
		}
		e, _ := recs[0]["err"].(string)
		if !utf8.ValidString(e) {
			t.Errorf("%s: err is not valid UTF-8", name)
		}
		if name == "long error" && !strings.HasSuffix(e, "…") {
			t.Errorf("%s: err %q lacks the marker", name, e[len(e)-10:])
		}
		if name == "within the cap" && e != "short" {
			t.Errorf("%s: err changed to %q", name, e)
		}
		if name == "long args" && (!strings.Contains(strings.Join(anyStrings(recs[0]["args"]), " "), "…")) {
			t.Errorf("%s: args %d long, want one shortened with a marker", name, len(recs[0]["args"].([]any)))
		}
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// Prevents: a panic inside logging breaking the tool.
func TestLogRunRecoversFromPanic(t *testing.T) {
	logFile(t)
	logTestHook = func() { panic("boom") }
	t.Cleanup(func() { logTestHook = nil })
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("logRun let a panic escape: %v", r)
		}
	}()
	logRun([]string{"nosuch"}, unknownError("x"), 2, "unknown", 0)
}
