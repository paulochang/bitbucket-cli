package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

const editPR = `{"id":9,"version":4,"title":"Old","description":"old desc","draft":false,
"author":{"user":{"name":"me"}},
"reviewers":[{"user":{"name":"alice","slug":"alice"},"role":"REVIEWER","status":"APPROVED","approved":true},{"user":{"name":"bob"},"role":"REVIEWER","status":"UNAPPROVED","approved":false}],
"fromRef":{"id":"refs/heads/f","displayId":"f"},
"toRef":{"id":"refs/heads/main","displayId":"main","latestCommit":"abc","repository":{"slug":"r","name":"R","project":{"key":"P","name":"Proj"}}}}`

func editServer(t *testing.T, get string, put ...seqResp) (*[]prReq, func()) {
	t.Helper()
	if len(put) == 0 {
		put = []seqResp{{0, `{"id":9,"version":5,"title":"New"}`}}
	}
	return prSeqServer(t, map[string][]seqResp{
		"GET " + prPath + "/9": {{0, get}},
		"PUT " + prPath + "/9": put,
	})
}

func editPut(t *testing.T, reqs *[]prReq) map[string]any {
	t.Helper()
	r := find(*reqs, "PUT", prPath+"/9")
	if r == nil {
		t.Fatalf("no PUT: %v", *reqs)
	}
	return prBody(t, r)
}

func TestPrEditTitle(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	out := capture(func() {
		if err := prEdit([]string{"P/r", "9", "--title", "New", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if out != "edited #9 (version 5)\n" {
		t.Fatalf("%q", out)
	}
	b := editPut(t, reqs)
	if v, ok := b["version"].(float64); !ok || v != 4 {
		t.Fatalf("version %v", b["version"])
	}
	if b["title"] != "New" || b["description"] != "old desc" {
		t.Fatal(b)
	}
	if _, ok := b["toRef"]; ok {
		t.Fatal("toRef sent", b)
	}
	if _, ok := b["draft"]; ok {
		t.Fatal("draft sent", b)
	}
	rs, _ := b["reviewers"].([]any)
	if len(rs) != 2 {
		t.Fatal(b)
	}
	for i, n := range []string{"alice", "bob"} {
		m := rs[i].(map[string]any)
		u := m["user"].(map[string]any)
		if len(m) != 1 || len(u) != 1 || u["name"] != n {
			t.Fatalf("%v", m)
		}
	}
}

func TestPrEditTo(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	capture(func() {
		if err := prEdit([]string{"P/r", "9", "--to", "feature/x", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	b := editPut(t, reqs)
	tr, _ := b["toRef"].(map[string]any)
	if len(tr) != 2 || tr["id"] != "refs/heads/feature/x" {
		t.Fatal(tr)
	}
	rp := tr["repository"].(map[string]any)
	pj := rp["project"].(map[string]any)
	if len(rp) != 2 || rp["slug"] != "r" || len(pj) != 1 || pj["key"] != "P" {
		t.Fatal(tr)
	}
	if b["title"] != "Old" {
		t.Fatal(b)
	}
}

func TestPrEditDraftReady(t *testing.T) {
	for flag, want := range map[string]bool{"--draft": true, "--ready": false} {
		get := strings.Replace(editPR, `"draft":false`, `"draft":`+map[bool]string{true: "false", false: "true"}[want], 1)
		reqs, done := editServer(t, get)
		capture(func() {
			if err := prEdit([]string{"P/r", "9", flag, "--apply"}); err != nil {
				t.Fatal(flag, err)
			}
		})
		done()
		if d, ok := editPut(t, reqs)["draft"].(bool); !ok || d != want {
			t.Fatal(flag, d)
		}
	}
	err := prEdit([]string{"P/r", "9", "--draft", "--ready", "--apply"})
	if !errors.As(err, new(usageError)) {
		t.Fatal(err)
	}
}

func TestPrEditDescriptionStdin(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	stdinFrom(t, "line1\nline2\n")
	capture(func() {
		if err := prEdit([]string{"P/r", "9", "--description-file", "-", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if b := editPut(t, reqs); b["description"] != "line1\nline2" || b["title"] != "Old" {
		t.Fatal(b)
	}
}

func TestPrEditUnchanged(t *testing.T) {
	for _, args := range [][]string{
		{"--title", "Old"},
		{"--description", "old desc", "--title", "Old"},
		{"--to", "main"},
		{"--to", "refs/heads/main"},
		{"--ready"},
	} {
		reqs, done := editServer(t, editPR)
		out, errOut := captureBoth(func() {
			if err := prEdit(append([]string{"P/r", "9", "--apply"}, args...)); err != nil {
				t.Fatal(args, err)
			}
		})
		done()
		if out != "" || errOut != "nothing to do: #9 unchanged\n" || find(*reqs, "PUT", prPath+"/9") != nil {
			t.Fatalf("%v: %q %v", args, out, *reqs)
		}
	}
	reqs, done := editServer(t, editPR)
	defer done()
	out := capture(func() {
		if err := prEdit([]string{"P/r", "9", "--title", "Old", "--json", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, `"title"`) || strings.Contains(out, "unchanged") || find(*reqs, "PUT", prPath+"/9") != nil {
		t.Fatalf("%q", out)
	}
}

func TestPrEditUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"P/r", "9"},
		{"P/r", "9", "--title", ""},
		{"P/r", "9", "--draft", "--ready"},
		{"P/r", "9", "--description", "a", "--description-file", "f"},
	} {
		reqs, done := editServer(t, editPR)
		err := prEdit(args)
		done()
		if !errors.As(err, new(usageError)) || len(*reqs) != 0 {
			t.Fatalf("%v: %v %v", args, err, *reqs)
		}
	}
}

func TestPrEditConflict(t *testing.T) {
	reqs, done := editServer(t, editPR, seqResp{409, `{"errors":[{"message":"Version out of date","exceptionName":"com.atlassian.bitbucket.pull.PullRequestOutOfDateException"}]}`})
	defer done()
	err := prEdit([]string{"P/r", "9", "--title", "New", "--apply"})
	var ce *client.Error
	if err == nil || err.Error() != "PR #9 changed since it was read; run again" || !errors.As(err, &ce) || ce.Status != 409 {
		t.Fatalf("%v", err)
	}
	_ = reqs
}

func TestPrEditConflictOther(t *testing.T) {
	_, done := editServer(t, editPR, seqResp{409, `{"errors":[{"message":"Only one open pull request may exist for a given source and target branch"}]}`})
	defer done()
	err := prEdit([]string{"P/r", "9", "--to", "dev", "--apply"})
	var ce *client.Error
	if err == nil || strings.Contains(err.Error(), "changed since") || !strings.Contains(err.Error(), "Only one open pull request") || !errors.As(err, &ce) || ce.Status != 409 {
		t.Fatalf("%v", err)
	}
}

func TestPrEditNoVersion(t *testing.T) {
	reqs, done := editServer(t, strings.Replace(editPR, `"version":4,`, "", 1))
	defer done()
	err := prEdit([]string{"P/r", "9", "--title", "New", "--apply"})
	if err == nil || errors.As(err, new(usageError)) || find(*reqs, "PUT", prPath+"/9") != nil {
		t.Fatalf("%v", err)
	}
}

func TestPrEditJSONRaw(t *testing.T) {
	_, done := editServer(t, editPR, seqResp{0, `{"id":9,"version":5,"title":"New","links":{"self":[{"href":"h"}]},"extra":1}`})
	defer done()
	out := capture(func() {
		if err := prEdit([]string{"P/r", "9", "--title", "New", "--json", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, `"version": 5`) && !strings.Contains(out, `"version":5`) || strings.Contains(out, "edited") || strings.Contains(out, "links") {
		t.Fatalf("%q", out)
	}
	out = capture(func() {
		if err := prEdit([]string{"P/r", "9", "--title", "New", "--raw", "--apply"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, `"links"`) || !strings.Contains(out, `"extra"`) {
		t.Fatalf("%q", out)
	}
}

// An explicit empty --description clears it (observed on 10.2.9: PUT description "" removes
// it; an omitted description is kept).
func TestPrEditClearDescription(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	if err := prEdit([]string{"P/r", "9", "--description", "", "--apply"}); err != nil {
		t.Fatal(err)
	}
	b := editPut(t, reqs)
	if d, ok := b["description"]; !ok || d != "" || b["title"] != "Old" {
		t.Fatal(b)
	}
}

func TestPrEditClearDescriptionFile(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	f := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prEdit([]string{"P/r", "9", "--description-file", f, "--apply"}); err != nil {
		t.Fatal(err)
	}
	if b := editPut(t, reqs); b["description"] != "" {
		t.Fatal(b)
	}
}

func TestPrEditClearDescriptionDryRun(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	out := capture(func() {
		if err := prEdit([]string{"P/r", "9", "--description", ""}); err != nil {
			t.Fatal(err)
		}
	})
	if out != "would edit #9: description (add --apply)\n" || find(*reqs, "PUT", prPath+"/9") != nil {
		t.Fatalf("%q %v", out, *reqs)
	}
}

func TestPrEditClearDescriptionAlreadyEmpty(t *testing.T) {
	for _, pr := range []string{`{"id":9,"version":4,"title":"Old","reviewers":[],"toRef":{"id":"refs/heads/main"}}`,
		`{"id":9,"version":4,"title":"Old","description":"","reviewers":[],"toRef":{"id":"refs/heads/main"}}`} {
		reqs, done := editServer(t, pr)
		out, errOut := captureBoth(func() {
			if err := prEdit([]string{"P/r", "9", "--description", "", "--apply"}); err != nil {
				t.Fatal(err)
			}
		})
		done()
		if out != "" || errOut != "nothing to do: #9 unchanged\n" || find(*reqs, "PUT", prPath+"/9") != nil {
			t.Fatalf("%q %q %v", out, errOut, *reqs)
		}
	}
}

func TestPrEditClearDescriptionBothFlags(t *testing.T) {
	reqs, done := editServer(t, editPR)
	defer done()
	err := prEdit([]string{"P/r", "9", "--description", "", "--description-file", "f"})
	if !errors.As(err, new(usageError)) || len(*reqs) != 0 {
		t.Fatalf("%v %v", err, *reqs)
	}
}

// The server answers a create with an unknown reviewer with a message-less 409 (10.2.9);
// the explicit reviewers are looked up to say which one it is.
func TestPrCreateUnknownReviewer(t *testing.T) {
	routes := func(users string) map[string][]seqResp {
		return map[string][]seqResp{
			"GET /rest/api/1.0/projects/P/repos/r/default-branch": {{200, `{"id":"refs/heads/main"}`}},
			"POST " + prPath:          {{409, ``}},
			"GET /rest/api/1.0/users": {{200, users}},
		}
	}
	args := []string{"P/r", "--from", "f", "--title", "T", "--reviewer", "alice", "--reviewer", "ZED", "--apply"}
	reqs, done := prSeqServer(t, routes(`{"isLastPage":true,"values":[{"name":"alice","slug":"alice"},{"name":"zedd","slug":"zedd"}]}`))
	err := prCreate(args)
	done()
	var ce *client.Error
	if err == nil || !strings.HasPrefix(err.Error(), "no such user: ZED") || !errors.As(err, &ce) || ce.Status != 409 {
		t.Fatalf("%v %+v", err, *reqs)
	}
	if n := 0; true {
		for _, r := range *reqs {
			if r.path == "/rest/api/1.0/users" {
				n++
			}
		}
		if n != 2 {
			t.Fatalf("%d user lookups: %v", n, *reqs)
		}
	}
	// Every reviewer exists: the server's 409 stays as it is.
	_, done = prSeqServer(t, routes(`{"isLastPage":true,"values":[{"name":"alice","slug":"alice"},{"name":"zed","slug":"zed"}]}`))
	err = prCreate(args)
	done()
	if err == nil || strings.Contains(err.Error(), "no such user") || !errors.As(err, &ce) {
		t.Fatalf("%v", err)
	}
	// A failing lookup keeps the raw error too.
	r := routes(``)
	delete(r, "GET /rest/api/1.0/users")
	_, done = prSeqServer(t, r)
	err = prCreate(args)
	done()
	if err == nil || strings.Contains(err.Error(), "no such user") {
		t.Fatalf("%v", err)
	}
}
