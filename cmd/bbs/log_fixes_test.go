package main

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestLogNegativeStart(t *testing.T) {
	p := logFile(t)
	seedLog(t, p, `{"ts":"2026-10-20T10:00:00Z","kind":"usage","exit":2,"args":["pr","view"],"err":"x"}`)
	for _, args := range [][]string{{"log", "--start", "-1"}, {"log", "--group", "--start", "-1"}} {
		err := run(args)
		if !errors.As(err, new(usageError)) || err.Error() != "--start must not be negative" {
			t.Errorf("%v: %T %v, want the --start usage error", args, err, err)
		}
	}
}

func TestRedactArgsSpill(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"pr", "comment", "P/r", "9", "--body", "Fix", "the", "login", "bug"},
			[]string{"pr", "comment", "P/r", "9", "--body", "<3 chars>", "<3 chars>", "<5 chars>", "<3 chars>"}},
		{[]string{"pr", "comment", "--body=Fix", "the", "bug", "--task"},
			[]string{"pr", "comment", "--body=<3 chars>", "<3 chars>", "<3 chars>", "--task"}},
		{[]string{"pr", "create", "--title", "a", "b", "--from", "x", "--", "y"},
			[]string{"pr", "create", "--title", "<1 chars>", "<1 chars>", "--from", "x", "--", "y"}},
		{[]string{"pr", "comment", "--body", "a", "--", "b"},
			[]string{"pr", "comment", "--body", "<1 chars>", "--", "b"}},
	} {
		if got := redactArgs(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.in, got, tc.want)
		}
	}
	p := logFile(t)
	logRun([]string{"pr", "comment", "P/r", "9", "--body", "Fix", "the", "login", "bug"}, usageError("x"), 2, "usage", 0)
	b, _ := os.ReadFile(p)
	for _, w := range []string{"Fix", "the", "login", "bug"} {
		if strings.Contains(string(b), `"`+w+`"`) {
			t.Errorf("log leaks %q: %s", w, b)
		}
	}
}

func TestLogRotationConcurrent(t *testing.T) {
	p := logFile(t)
	old := logMaxBytes
	logMaxBytes = 20000 // far above the 20 new records, so one rotation is correct
	t.Cleanup(func() { logMaxBytes = old })
	history := strings.Repeat("h", int(logMaxBytes)+1) + "\n"
	if err := os.WriteFile(p, []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			logRun([]string{"nosuch", fmt.Sprint(i)}, unknownError("x"), 2, "unknown", 0)
		}(i)
	}
	wg.Wait()
	// Exactly one rotation: the old history is in .1, the 20 new records in the current file.
	if b, err := os.ReadFile(p + ".1"); err != nil || string(b) != history {
		t.Errorf("bbs.log.1 lost the history: %v, %d bytes", err, len(b))
	}
	if n := len(logLines(t, p)); n != 20 {
		t.Errorf("current log has %d records, want 20", n)
	}
}

func TestLogCommandWords(t *testing.T) {
	for args, want := range map[string]string{
		"pr comment P/r 9 --body x":  "pr comment",
		"pr comment view P/r 9 5":    "pr comment view",
		"pr comment edit P/r 9 5":    "pr comment edit",
		"pr comment view --json P/r": "pr comment view",
		"pr comments P/r 9":          "pr comments",
		"pr thread resolve P/r 9 5":  "pr thread resolve",
		"pr thread reopen P/r 9 5":   "pr thread reopen",
		"pr task resolve P/r 9 5":    "pr task resolve",
		"pr task reopen":             "pr task reopen",
		"pr view P/r 9":              "pr view",
		"pr coment 1":                "pr coment",
		"pr":                         "pr",
		"frobnicate --x":             "frobnicate",
	} {
		if got := logCommand(strings.Fields(args)); got != want {
			t.Errorf("%q: got %q, want %q", args, got, want)
		}
	}
}
