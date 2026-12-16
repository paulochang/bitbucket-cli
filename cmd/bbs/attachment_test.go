package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type attResp struct {
	status int
	ctype  string
	disp   string
	body   string
}

// attServer serves the attachment endpoints of repo P/r (repository id 2037)
// with their own Content-Type and Content-Disposition, and records the paths.
func attServer(t *testing.T, files map[string]attResp) *fakeServer {
	t.Helper()
	noGitRepo(t)
	f := &fakeServer{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Encode())
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/application-properties"):
			w.Header().Set("X-AUSERNAME", "tester")
			w.Write([]byte("{}"))
		case r.URL.Path == rb:
			w.Write([]byte(`{"id":2037,"slug":"r","project":{"key":"P"}}`))
		case strings.HasPrefix(r.URL.Path, rb+"/attachments/"):
			a, ok := files[strings.TrimPrefix(r.URL.Path, rb+"/attachments/")]
			if !ok {
				w.WriteHeader(404)
				w.Write([]byte("<html><body><h1>HTTP Status 404 - Not Found</h1></body></html>"))
				return
			}
			if a.ctype != "" {
				w.Header().Set("Content-Type", a.ctype)
			}
			if a.disp != "" {
				w.Header().Set("Content-Disposition", a.disp)
			}
			if a.status != 0 {
				w.WriteHeader(a.status)
			}
			w.Write([]byte(a.body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "tok")
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(t.TempDir(), "c.json"))
	return f
}

var attFiles = map[string]attResp{
	"21673": {ctype: "text/html;charset=UTF-8", disp: `attachment; filename="analysis.html"`, body: "<p>one</p>\ntwo\nthree\n"},
	"5":     {ctype: "image/png", body: "\x89PNG\x00\x01\x02"},
	"7":     {ctype: "text/plain", body: "seven\n"},
}

func TestAttachmentGetText(t *testing.T) {
	f := attServer(t, attFiles)
	out, errOut, err := runBoth("attachment", "get", "P/r", "21673")
	if err != nil || out != "<p>one</p>\ntwo\nthree\n" || errOut != "" {
		t.Fatalf("out %q err %q %v", out, errOut, err)
	}
	if f.saw(rb + "?") {
		t.Errorf("a plain id must not read the repo: %v", f.reqs)
	}
	out, _, err = runBoth("attachment", "get", "P/r", "21673", "--lines", "2:3", "-n")
	if err != nil || out != "2\ttwo\n3\tthree\n" {
		t.Errorf("--lines -n: %q %v", out, err)
	}
	out, _, _ = runBoth("attachment", "get", "P/r", "21673", "--lines", "9:")
	if out != "(file has 3 lines)\n" {
		t.Errorf("past the end: %q", out)
	}
}

func TestAttachmentGetBinary(t *testing.T) {
	attServer(t, attFiles)
	out, errOut, err := runBoth("attachment", "get", "P/r", "5")
	if err != nil || out != "(binary, 7 bytes)\n" || errOut != "" {
		t.Fatalf("out %q err %q %v", out, errOut, err)
	}
}

func TestAttachmentGetLinkForm(t *testing.T) {
	f := attServer(t, attFiles)
	out, _, err := runBoth("attachment", "get", "P/r", "attachment:2037/21673")
	if err != nil || !strings.HasPrefix(out, "<p>one</p>") {
		t.Fatalf("match: %q %v", out, err)
	}
	if !f.saw(rb+"?") || !f.saw(rb+"/attachments/21673") {
		t.Errorf("want the repo read and the download: %v", f.reqs)
	}
	f2 := attServer(t, attFiles)
	out, _, err = runBoth("attachment", "get", "P/r", "attachment:99/21673")
	if err == nil || out != "" || exitOf(err) != 1 {
		t.Fatalf("mismatch: out %q err %v", out, err)
	}
	for _, w := range []string{"repository 99", "P/r", "repository 2037"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("mismatch error %q lacks %q", err, w)
		}
	}
	if f2.saw("/attachments/") {
		t.Errorf("a mismatch must not download: %v", f2.reqs)
	}
}

func TestAttachmentGet404(t *testing.T) {
	attServer(t, attFiles)
	_, _, err := runBoth("attachment", "get", "P/r", "999")
	if err == nil || exitOf(err) != 1 || err.Error() != "bitbucket: HTTP 404: attachment 999 not found in P/r" {
		t.Fatalf("got %v", err)
	}
}

func TestAttachmentGetOutput(t *testing.T) {
	attServer(t, attFiles)
	dir := t.TempDir()
	dst := filepath.Join(dir, "a.png")
	out, errOut, err := runBoth("attachment", "get", "P/r", "5", "-o", dst)
	if err != nil || out != "wrote "+dst+" (7 bytes)\n" || errOut != "" {
		t.Fatalf("out %q err %q %v", out, errOut, err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "\x89PNG\x00\x01\x02" {
		t.Errorf("file = %q", b)
	}
	if fi, _ := os.Stat(dst); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// refuses to replace
	os.WriteFile(dst, []byte("old"), 0o644)
	_, _, err = runBoth("attachment", "get", "P/r", "5", "--output", dst)
	if err == nil || exitOf(err) != 2 || !strings.Contains(err.Error(), "--force") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("refusal: %v (exit %d)", err, exitOf(err))
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Errorf("file was replaced: %q", b)
	}
	// replaces with --force
	out, _, err = runBoth("attachment", "get", "P/r", "5", "-o", dst, "-f")
	if err != nil || !strings.HasPrefix(out, "wrote ") {
		t.Fatalf("force: %q %v", out, err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "\x89PNG\x00\x01\x02" {
		t.Errorf("forced file = %q", b)
	}
	assertOnly(t, dir, "a.png")
}

func TestAttachmentGetOutputErrorsLeaveNothing(t *testing.T) {
	attServer(t, attFiles)
	dir := t.TempDir()
	_, _, err := runBoth("attachment", "get", "P/r", "999", "-o", filepath.Join(dir, "x"))
	if err == nil || exitOf(err) != 1 {
		t.Fatalf("404: %v", err)
	}
	assertOnly(t, dir)
	_, _, err = runBoth("attachment", "get", "P/r", "5", "-o", filepath.Join(dir, "no", "x"))
	if err == nil || exitOf(err) != 2 {
		t.Errorf("missing directory: %v", err)
	}
	// the file appears between the check and the move: no overwrite, no temp file
	dst := filepath.Join(dir, "late")
	os.WriteFile(dst, []byte("old"), 0o644)
	err = writeFileAtomic(dst, []byte("new"), false)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("late file: %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Errorf("late file replaced: %q", b)
	}
	assertOnly(t, dir, "late")
	// a failing write (directory gone) leaves nothing and reports an error
	if err := writeFileAtomic(filepath.Join(dir, "gone", "x"), []byte("n"), true); err == nil {
		t.Error("want an error for a missing directory")
	}
	assertOnly(t, dir, "late")
}

func assertOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != strings.Join(names, ",") {
		t.Errorf("%s holds %v, want %v", dir, got, names)
	}
}

func TestAttachmentGetJSON(t *testing.T) {
	attServer(t, attFiles)
	for _, flag := range []string{"--json"} {
		out, _, err := runBoth("attachment", "get", "P/r", "21673", flag)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("%s: %q", flag, out)
		}
		if m["id"] != float64(21673) || m["repo"] != "P/r" || m["contentType"] != "text/html;charset=UTF-8" ||
			m["size"] != float64(21) || m["name"] != "analysis.html" || m["content"] != "<p>one</p>\ntwo\nthree\n" || len(m) != 6 {
			t.Errorf("%s: %v", flag, m)
		}
		if strings.Contains(out, "\\u003c") {
			t.Errorf("%s: html escaped: %s", flag, out)
		}
	}
	out, _, _ := runBoth("attachment", "get", "P/r", "5", "--json")
	var m map[string]any
	json.Unmarshal([]byte(out), &m)
	if m["binary"] != true || m["size"] != float64(7) || m["content"] != nil || m["name"] != nil {
		t.Errorf("binary: %v", m)
	}
	dst := filepath.Join(t.TempDir(), "o.html")
	out, _, _ = runBoth("attachment", "get", "P/r", "21673", "--json", "-o", dst)
	m = nil
	json.Unmarshal([]byte(out), &m)
	if m["path"] != dst || m["content"] != nil {
		t.Errorf("with -o: %v", m)
	}
}

func TestAttachmentGetUsage(t *testing.T) {
	f := attServer(t, attFiles)
	dst := filepath.Join(t.TempDir(), "x")
	for _, args := range [][]string{
		{"attachment", "get"},
		{"attachment", "get", "P/r"},
		{"attachment", "get", "abc"},
		{"attachment", "get", "P/r", "abc"},
		{"attachment", "get", "P/r", "attachment:x/y"},
		{"attachment", "get", "P/r", "attachment:1/"},
		{"attachment", "get", "P/r", "5", "extra"},
		{"attachment", "get", "P/r", "5", "-o", dst, "--lines", "1:2"},
		{"attachment", "get", "P/r", "5", "-f"},
		{"attachment", "get", "P/r", "1234567890123456789"},
		{"attachment", "get", "P/r", "attachment:1/1234567890123456789"},
		{"attachment", "get", "P/r", "5", "--raw", "-o", dst},
		{"attachment", "get", "P/r", "5", "--raw", "--lines", "1:2"},
		{"attachment", "get", "P/r", "5", "--raw", "-n"},
		{"attachment", "get", "P/r", "5", "-o", "-"},
		{"attachment", "get", "P/r", "5", "-o", "."},
		{"attachment", "get", "P/r", "5", "-o", filepath.Dir(dst), "-f"},
		{"attachment", "get", "P/r", "extra", "5"},
		{"attachment", "get", "P/r", "5", "6", "7"},
		{"attachment", "get", "attachment:x/1)"},
		{"attachment", "get", "P/r", "5", "-o"},
		{"attachment", "get", "P/r", "5", "--lines", "x"},
		{"attachment"},
		{"attachment", "put"},
	} {
		out, _, err := runBoth(args...)
		if err == nil || exitOf(err) != 2 || out != "" || strings.Contains(err.Error(), "\n") {
			t.Errorf("%v: out %q err %v (exit %d)", args, out, err, exitOf(err))
		}
	}
	if len(f.reqs) != 0 {
		t.Errorf("usage errors sent requests: %v", f.reqs)
	}
}

func TestAttachmentHelpNeedsNoCredentials(t *testing.T) {
	t.Setenv("BITBUCKET_URL", "")
	t.Setenv("BITBUCKET_TOKEN", "")
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(t.TempDir(), "none.json"))
	for _, args := range [][]string{{"attachment", "-h"}, {"attachment", "get", "-h"}} {
		out, errOut, err := runBoth(args...)
		if exitOf(err) != 0 || !strings.Contains(out, "attachment get") || errOut != "" {
			t.Errorf("%v: %q %q %v", args, out, errOut, err)
		}
	}
}

func TestAttachmentGetRaw(t *testing.T) {
	attServer(t, attFiles)
	out, errOut, err := runBoth("attachment", "get", "P/r", "21673", "--raw")
	if err != nil || out != "<p>one</p>\ntwo\nthree\n" || errOut != "" {
		t.Errorf("text: %q %q %v", out, errOut, err)
	}
	out, errOut, err = runBoth("attachment", "get", "P/r", "5", "--raw")
	if err != nil || out != "\x89PNG\x00\x01\x02" || errOut != "" {
		t.Errorf("binary: %q %q %v", out, errOut, err)
	}
}

func TestAttachmentGetPastedLinks(t *testing.T) {
	attServer(t, attFiles)
	for _, id := range []string{
		"attachment:2037/21673)", "[analysis.html](attachment:2037/21673)", "![analysis.html](attachment:2037/21673)",
		"attachment:02037/21673", "attachment:2037/0021673",
	} {
		out, _, err := runBoth("attachment", "get", "P/r", id)
		if err != nil || !strings.HasPrefix(out, "<p>one</p>") {
			t.Errorf("%s: %q %v", id, out, err)
		}
	}
	out, _, err := runBoth("attachment", "get", "P/r", "007")
	if err != nil || out != "seven\n" {
		t.Errorf("leading zeros: %q %v", out, err)
	}
	out, _, _ = runBoth("attachment", "get", "P/r", "007", "--json")
	var m map[string]any
	json.Unmarshal([]byte(out), &m)
	if m["id"] != float64(7) {
		t.Errorf("--json id: %v", m)
	}
}

func TestAttachmentGetMismatchWithOutputWritesNothing(t *testing.T) {
	attServer(t, attFiles)
	dir := t.TempDir()
	_, _, err := runBoth("attachment", "get", "P/r", "attachment:99/5", "-o", filepath.Join(dir, "x"))
	if err == nil || exitOf(err) != 1 || !strings.Contains(err.Error(), "repository 99") {
		t.Fatalf("got %v", err)
	}
	assertOnly(t, dir)
}

func TestAttachmentGetOutputTargets(t *testing.T) {
	attServer(t, attFiles)
	dir := t.TempDir()
	for _, target := range []string{dir, ".", "-", dir + "/"} {
		for _, extra := range [][]string{nil, {"--force"}} {
			_, _, err := runBoth(append([]string{"attachment", "get", "P/r", "5", "-o", target}, extra...)...)
			if err == nil || exitOf(err) != 2 {
				t.Errorf("-o %q %v: %v", target, extra, err)
			}
		}
	}
	_, _, err := runBoth("attachment", "get", "P/r", "5", "-o", "-")
	if err == nil || !strings.Contains(err.Error(), "--raw") {
		t.Errorf("-o - should point to --raw: %v", err)
	}
	long := filepath.Join(dir, strings.Repeat("n", 250))
	if out, _, err := runBoth("attachment", "get", "P/r", "5", "-o", long); err != nil || !strings.HasPrefix(out, "wrote ") {
		t.Errorf("long name: %q %v", out, err)
	}
}
