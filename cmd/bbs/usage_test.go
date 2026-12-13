package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runMainHelper re-executes the test binary to observe main()'s exit code and stderr.
// It runs against a fresh temporary home.
func runMainHelper(t *testing.T, args ...string) (stderr string, code int) {
	t.Helper()
	return runMainHelperIn(t, t.TempDir(), args...)
}

// runMainHelperIn is runMainHelper with a caller-supplied home. The child never
// touches the real ~: HOME, the config path and the usage log are all pointed
// into home (and shell overrides of BBS_LOG_FILE/BBS_LOG are cleared), so
// main()'s log lands in <home>/cfg/bbs.log.
func runMainHelperIn(t *testing.T, home string, args ...string) (stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperMain")
	cmd.Env = append(os.Environ(), "BBS_HELPER_MAIN=1", "BBS_HELPER_ARGS="+strings.Join(args, "\x1f"),
		"HOME="+home, "BITBUCKET_CONFIG="+filepath.Join(home, "cfg", "config.json"), "BBS_LOG_FILE=", "BBS_LOG=")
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
	logInTests = true // the child's main() should log, into its temporary home
	os.Args = []string{"bbs"}
	if a := os.Getenv("BBS_HELPER_ARGS"); a != "" {
		os.Args = append(os.Args, strings.Split(a, "\x1f")...)
	}
	main()
}

func TestUsageErrorsAreOneLine(t *testing.T) {
	t.Setenv("BITBUCKET_URL", "http://127.0.0.1:1")
	t.Setenv("BITBUCKET_TOKEN", "x")
	home := t.TempDir()
	var kinds []string
	for _, c := range []struct {
		args []string
		kind string
	}{
		{[]string{"me", "--json=maybe"}, "usage"},
		{[]string{"me", "---x"}, "usage"},
		{[]string{"me", "--nosuch"}, "usage"},
		{[]string{"pr", "view", "1"}, "usage"},
		{[]string{"pr"}, "usage"},
		{[]string{"nosuch"}, "unknown"},
	} {
		args := c.args
		kinds = append(kinds, c.kind)
		se, code := runMainHelperIn(t, home, args...)
		if code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, code, se)
		}
		if strings.Count(strings.TrimRight(se, "\n"), "\n") != 0 || !strings.HasPrefix(se, "error: ") {
			t.Errorf("%v: want a single 'error:' line, got %q", args, se)
		}
	}
	// main() logged each failed run, in the temporary config dir only.
	b, err := os.ReadFile(filepath.Join(home, "cfg", "bbs.log"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		var r struct{ Kind string }
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		got = append(got, r.Kind)
	}
	if strings.Join(got, ",") != strings.Join(kinds, ",") {
		t.Errorf("logged kinds %v, want %v", got, kinds)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "bitbucket-cli", "bbs.log")); err == nil {
		t.Error("log leaked into <HOME>/.config/bitbucket-cli")
	}
}

func TestBareCommandShowsHelp(t *testing.T) {
	se, code := runMainHelper(t)
	if code != 2 || !strings.Contains(se, "error: missing command") || !strings.Contains(se, "Commands:") {
		t.Errorf("bare bbs: exit %d, stderr %q", code, se)
	}
	if !strings.Contains(se, "BBS_LOG BBS_LOG_FILE") {
		t.Errorf("environment line lacks the log variables: %q", se)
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
