package main

import (
	"regexp"
	"strings"
	"testing"
)

const (
	versionPath   = "../../VERSION"
	changelogPath = "../../CHANGELOG.md"
)

// Prevents: VERSION not being X.Y.Z, the first CHANGELOG.md heading naming another version, or the
// version compiled into the binary differing from VERSION. Offline, no git.
func TestVersionFileAndChangelog(t *testing.T) {
	ver := strings.TrimSpace(readDoc(t, versionPath))
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(ver) {
		t.Fatalf("VERSION = %q, want X.Y.Z such as 0.1.0", ver)
	}
	if version != ver {
		t.Errorf("version constant in cmd/bbs/version.go is %q, VERSION is %q: change both together", version, ver)
	}
	headingRe := regexp.MustCompile(`^## ([0-9]+\.[0-9]+\.[0-9]+) \(([0-9]{4}-[0-9]{2}-[0-9]{2}|unreleased)\)$`)
	for _, line := range strings.Split(readDoc(t, changelogPath), "\n") {
		if !strings.HasPrefix(line, "## ") {
			continue
		}
		m := headingRe.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("first CHANGELOG.md heading is %q, want `## X.Y.Z (YYYY-MM-DD)`", line)
		}
		if m[1] != ver {
			t.Errorf("first CHANGELOG.md heading is for %s, VERSION is %s: bump one to match the other", m[1], ver)
		}
		return
	}
	t.Error("CHANGELOG.md has no `## ` heading")
}

// Prevents: `bbs --version` or `bbs version` loading config, calling the server, printing more than one
// line, or exiting non-zero; and `version` accepting stray words.
func TestContractVersionOutput(t *testing.T) {
	want := "bbs " + strings.TrimSpace(readDoc(t, versionPath)) + " (" + buildRev() + ")\n"
	srv := newCountServer(t)
	for _, args := range [][]string{{"--version"}, {"version"}, {"help", "version"}} {
		out, errOut, err := runChecked(args...)
		if args[0] == "help" {
			if exitOf(err) != 0 || !strings.HasPrefix(out, "version") || errOut != "" {
				t.Errorf("%v: exit %d, stdout %q, stderr %q", args, exitOf(err), out, errOut)
			}
			continue
		}
		if exitOf(err) != 0 || out != want || errOut != "" {
			t.Errorf("%v: exit %d (%v), stdout %q, stderr %q; want exit 0 and %q", args, exitOf(err), err, out, errOut, want)
		}
	}
	strictCase(t, srv, "version", "extra")
	strictCase(t, srv, "version", "--no-such-flag")
	if n := srv.Total(); n != 0 {
		t.Errorf("version sent %d request(s)", n)
	}
	// No credentials and no config: still works.
	t.Setenv("BITBUCKET_URL", "")
	t.Setenv("BITBUCKET_TOKEN", "")
	t.Setenv("BITBUCKET_CONFIG", t.TempDir()+"/absent.json")
	if out, _, err := runChecked("--version"); err != nil || out != want {
		t.Errorf("--version without config: %q, %v", out, err)
	}
}
