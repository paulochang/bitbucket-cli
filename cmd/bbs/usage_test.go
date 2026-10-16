package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// runMainHelper re-executes the test binary to observe main()'s exit code and stderr.
func runMainHelper(t *testing.T, args ...string) (stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperMain")
	cmd.Env = append(os.Environ(), "BBS_HELPER_MAIN=1", "BBS_HELPER_ARGS="+strings.Join(args, "\x1f"))
	cmd.Dir = t.TempDir()
	var eb strings.Builder
	cmd.Stderr = &eb
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}
	return eb.String(), code
}

func TestHelperMain(t *testing.T) {
	if os.Getenv("BBS_HELPER_MAIN") != "1" {
		t.Skip("helper")
	}
	os.Args = []string{"bbs"}
	if a := os.Getenv("BBS_HELPER_ARGS"); a != "" {
		os.Args = append(os.Args, strings.Split(a, "\x1f")...)
	}
	main()
}

func TestUsageErrorsAreOneLine(t *testing.T) {
	t.Setenv("BITBUCKET_URL", "http://127.0.0.1:1")
	t.Setenv("BITBUCKET_TOKEN", "x")
	for _, args := range [][]string{
		{"me", "--json=maybe"},
		{"me", "---x"},
		{"me", "--nosuch"},
		{"pr", "view", "1"},
		{"pr"},
		{"nosuch"},
	} {
		se, code := runMainHelper(t, args...)
		if code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, code, se)
		}
		if strings.Count(strings.TrimRight(se, "\n"), "\n") != 0 || !strings.HasPrefix(se, "error: ") {
			t.Errorf("%v: want a single 'error:' line, got %q", args, se)
		}
	}
}

func TestBareCommandShowsHelp(t *testing.T) {
	se, code := runMainHelper(t)
	if code != 2 || !strings.Contains(se, "error: missing command") || !strings.Contains(se, "Commands:") {
		t.Errorf("bare bbs: exit %d, stderr %q", code, se)
	}
}

func TestParseDoubleDashEndsFlags(t *testing.T) {
	fs, _ := newFlags("x")
	pos, err := parse(fs, []string{"a", "--", "-foo", "-bar", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(pos, ","); got != "a,-foo,-bar,--json" {
		t.Errorf("positionals = %q", got)
	}
}

func TestParseFlagErrorsAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"--json=maybe"}, {"---x"}, {"--nosuch"}, {"--ca-file"}} {
		fs, _ := newFlags("x")
		_, err := parse(fs, args)
		if _, ok := err.(usageError); !ok {
			t.Errorf("%v: err %T %v, want usageError", args, err, err)
		}
	}
}
