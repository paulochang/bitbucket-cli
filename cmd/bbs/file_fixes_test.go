package main

import (
	"strings"
	"testing"
	"time"
)

const filesBody = `{"values":["a.java","b.java","c.java"],"isLastPage":true}`

func TestFileFindJSONMoreHint(t *testing.T) {
	newFake(t, map[string]string{rb + "/files": filesBody})
	for _, mode := range []string{"--json", "--raw"} {
		out, errOut, err := runBoth("file", "find", "P/r", "*.java", "--limit", "2", mode)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(out) != `["a.java","b.java"]` {
			t.Errorf("%s stdout = %q", mode, out)
		}
		if !strings.Contains(errOut, "(more: --start 2)") {
			t.Errorf("%s stderr = %q, want more-hint", mode, errOut)
		}
	}
	// ls -r goes through the same printer
	_, errOut, err := runBoth("file", "ls", "P/r", "-r", "--limit", "1", "--json")
	if err != nil || !strings.Contains(errOut, "(more: --start 1)") {
		t.Errorf("ls -r --json stderr = %q, err = %v", errOut, err)
	}
}

const browseBody = `{"children":{"values":[` +
	`{"path":{"name":"src"},"type":"DIRECTORY","contentId":"x"},` +
	`{"path":{"name":"pom.xml"},"type":"FILE","size":12,"contentId":"y"}],"isLastPage":true}}`

func TestFileLsJSONMoreAndRaw(t *testing.T) {
	newFake(t, map[string]string{rb + "/browse": browseBody})
	out, errOut, err := runBoth("file", "ls", "P/r", "--limit", "1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"src"`) || strings.Contains(out, "pom.xml") {
		t.Errorf("json stdout = %q", out)
	}
	if !strings.Contains(errOut, "(more: --start 1)") {
		t.Errorf("json stderr = %q, want more-hint", errOut)
	}
	out, _, err = runBoth("file", "ls", "P/r", "--raw")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"contentId":"x","path":{"name":"src"},"type":"DIRECTORY"},` +
		`{"contentId":"y","path":{"name":"pom.xml"},"size":12,"type":"FILE"}]`
	if strings.TrimSpace(out) != want {
		t.Errorf("raw stdout = %q, want %q", out, want)
	}
}

func TestFileLsServerDoesNotAdvance(t *testing.T) {
	newFake(t, map[string]string{rb + "/browse": `{"children":{"values":[{"path":{"name":"a"},"type":"FILE"}],"isLastPage":false}}`})
	done := make(chan error, 1)
	go func() {
		var err error
		capture(func() { err = run([]string{"file", "ls", "P/r"}) })
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not advance paging") {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("file ls looped forever")
	}
}

func TestFileCatNotFoundDisambiguated(t *testing.T) {
	// Unknown repo: the server's 404 is about the repo, not the file.
	newFake(t, nil)
	_, _, err := runBoth("file", "cat", "P/r", "x.txt")
	if err == nil || strings.Contains(err.Error(), "x.txt not found") || !strings.Contains(err.Error(), "404") {
		t.Errorf("bad repo err = %v", err)
	}
	// Repo exists, file missing.
	newFake(t, map[string]string{rb: `{"slug":"r"}`})
	_, _, err = runBoth("file", "cat", "P/r", "x.txt")
	if err == nil || err.Error() != "x.txt not found at default branch" {
		t.Errorf("missing file err = %v", err)
	}
	// Repo exists, ref missing (commits lookup 404s).
	_, _, err = runBoth("file", "cat", "P/r", "x.txt", "--at", "nope")
	if err == nil || err.Error() != "ref nope not found in P/r" {
		t.Errorf("bad ref err = %v", err)
	}
	// Repo and ref exist, file missing.
	newFake(t, map[string]string{rb: `{"slug":"r"}`, rb + "/commits": `{"values":[]}`})
	_, _, err = runBoth("file", "cat", "P/r", "x.txt", "--at", "dev")
	if err == nil || err.Error() != "x.txt not found at dev" {
		t.Errorf("missing file at ref err = %v", err)
	}
}

func TestFileCatJSON(t *testing.T) {
	newFake(t, map[string]string{rb + "/raw/src/main.go": "l1\nl2\n"})
	for _, mode := range []string{"--json", "--raw"} {
		out := runOut(t, "file", "cat", "P/r", "src/main.go", mode)
		if strings.TrimSpace(out) != `{"at":"","content":"l1\nl2\n","path":"src/main.go"}` {
			t.Errorf("%s = %q", mode, out)
		}
	}
	out := runOut(t, "file", "cat", "P/r", "src/main.go", "--at", "dev", "--lines", "2", "--json")
	if strings.TrimSpace(out) != `{"at":"dev","content":"l2\n","path":"src/main.go"}` {
		t.Errorf("--at --lines = %q", out)
	}
}

func TestGlobNegatedClass(t *testing.T) {
	m, err := globMatcher("[!T]*.java")
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{"a/Foo.java": true, "a/Test.java": false, "a/test.java": false, "!x.java": true, "a/Bar.txt": false} {
		if got := m(p); got != want {
			t.Errorf("[!T]*.java on %q = %v, want %v", p, got, want)
		}
	}
	m, err = globMatcher("[^a]*.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !m("^x.txt") || !m("a.txt") || m("b.txt") {
		t.Error("[^a] must match a literal ^ or a only")
	}
}
