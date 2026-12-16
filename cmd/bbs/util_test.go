package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestParseRemote(t *testing.T) {
	for _, u := range []string{
		"ssh://git@bitbucket.example.com:7999/zeta/x.git",
		"https://bitbucket.example.com/git/scm/zeta/x.git",
		"git@bitbucket.example.com:zeta/x.git",
		"https://user@host/git/scm/zeta/x/",
	} {
		p, s, ok := parseRemote(u)
		if !ok || p != "zeta" || s != "x" {
			t.Errorf("%s -> %q %q %v", u, p, s, ok)
		}
	}
	if _, _, ok := parseRemote("/just/a/path"); ok {
		t.Error("local path should not parse")
	}
	if _, _, ok := parseRemote("nonsense"); ok {
		t.Error("nonsense")
	}
}

func TestRepoArgPositional(t *testing.T) {
	p, s, rest, err := repoArg([]string{"zeta/x", "42"})
	if err != nil || p != "zeta" || s != "x" || !reflect.DeepEqual(rest, []string{"42"}) {
		t.Fatal(p, s, rest, err)
	}
	for _, bad := range []string{"a/b/c", "42", "/x", "x/", "https://h/a", "a b/c"} {
		if isRepoSpec(bad) {
			t.Errorf("%q should not be a repo spec", bad)
		}
	}
}

func TestPrune(t *testing.T) {
	in := `{"id":1,"links":{"self":[{"href":"x"}]},"name":"n","desc":"","n":null,"e":[],"o":{},
	"author":{"user":{"name":"a","avatarUrl":"u","links":{}}},
	"project":{"key":"ZETA","name":"AI","links":{}},
	"toRef":{"id":"refs/heads/m","repository":{"slug":"x","name":"X","project":{"key":"ZETA","name":"AI"},"links":{}}},
	"list":["a","",null]}`
	var v any
	if err := json.Unmarshal([]byte(in), &v); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(prune(v))
	want := `{"author":{"user":{"name":"a"}},"id":1,"list":["a"],"name":"n","project":"ZETA","toRef":{"id":"refs/heads/m","repository":"ZETA/x"}}`
	if string(b) != want {
		t.Fatalf("\n got %s\nwant %s", b, want)
	}
}

func TestDay(t *testing.T) {
	ms := time.Date(2024, 3, 5, 12, 0, 0, 0, time.Local).UnixMilli()
	if day(ms) != "2024-03-05" || day(0) != "" {
		t.Fatal(day(ms))
	}
}

// noGitRepo makes repo inference from `git remote get-url origin` fail
// deterministically, so a test never depends on the clone it runs in.
func noGitRepo(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "no-git"))
}

func capture(f func()) string {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	done := drain(r)
	f()
	w.Close()
	os.Stdout = old
	return <-done
}

// drain reads r to EOF in the background, so a write larger than the pipe
// buffer (16 KB on macOS, less under memory pressure) never blocks f.
func drain(r *os.File) <-chan string {
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		r.Close()
		done <- string(b)
	}()
	return done
}

func TestPrintTSVAndMore(t *testing.T) {
	n := 25
	out, se := captureBoth(func() {
		printTSV([]string{"A", "B"}, [][]string{{"1", "x\ty\nz"}, {"2", "w"}})
		moreHint(&n)
	})
	if out != "A\tB\n1\tx y z\n2\tw\n" || se != "(more: --start 25)\n" {
		t.Fatalf("%q %q", out, se)
	}
	if out, se := captureBoth(func() { printTSV([]string{"A"}, nil); moreHint(nil) }); out != "" || se != "no results\n" {
		t.Fatalf("%q %q", out, se)
	}
	if trim("abcdefghij", 8) != "abcde..." {
		t.Fatal(trim("abcdefghij", 8))
	}
}

func TestRegistryUsageSorted(t *testing.T) {
	u := buildUsage()
	for _, name := range []string{"me ", "serverinfo", "project list", "repo view"} {
		if !contains(u, name) {
			t.Errorf("usage missing %s", name)
		}
	}
	if idx(u, "me ") > idx(u, "repo list") {
		t.Error("order wrong")
	}
}

func contains(s, sub string) bool { return idx(s, sub) >= 0 }
func idx(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// captureBoth runs f and returns what it wrote to stdout and stderr.
func captureBoth(f func()) (string, string) {
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	done := drain(r)
	out := capture(f)
	w.Close()
	os.Stderr = old
	return out, <-done
}

func runBoth(args ...string) (string, string, error) {
	var err error
	out, errOut := captureBoth(func() { err = run(args) })
	return out, errOut, err
}
