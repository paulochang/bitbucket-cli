package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

const rvPR = prPath + "/9"

func rvUser(name, slug string) map[string]any {
	return map[string]any{"name": name, "slug": slug, "active": true}
}

// rvPRBody is a PR answer with the given reviewers ("name/slug" or "name") and author.
func rvPRBody(author string, reviewers ...string) string {
	var revs []any
	for _, r := range reviewers {
		name, slug, _ := strings.Cut(r, "/")
		if slug == "" {
			slug = name
		}
		revs = append(revs, map[string]any{"user": rvUser(name, slug), "role": "REVIEWER", "status": "UNAPPROVED"})
	}
	b, _ := json.Marshal(map[string]any{
		"id": 9, "version": 2, "author": map[string]any{"user": rvUser(author, author)}, "reviewers": revs,
	})
	return string(b)
}

func rvOK(name string) seqResp {
	b, _ := json.Marshal(map[string]any{"user": rvUser(name, name), "role": "REVIEWER", "status": "UNAPPROVED"})
	return seqResp{200, string(b)}
}

func rvRun(sub string, args ...string) (string, error) {
	var err error
	out := capture(func() { err = run(append([]string{"pr", "reviewer", sub}, args...)) })
	return out, err
}

func rvWrites(reqs []prReq) []prReq {
	var w []prReq
	for _, r := range reqs {
		if r.method != "GET" {
			w = append(w, r)
		}
	}
	return w
}

func TestPrReviewerAddTwo(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me")}},
		"POST " + rvPR + "/participants": {rvOK("a"), rvOK("b")},
	})
	defer done()
	out, err := rvRun("add", "P/r", "9", "a", "b")
	if err != nil || out != "added a\nadded b\n" {
		t.Fatalf("%q %v", out, err)
	}
	w := rvWrites(*reqs)
	if len(w) != 2 || w[0].body != `{"role":"REVIEWER","user":{"name":"a"}}` && w[0].body != `{"user":{"name":"a"},"role":"REVIEWER"}` {
		t.Fatalf("%+v", w)
	}
	var body map[string]any
	json.Unmarshal([]byte(w[1].body), &body)
	if body["role"] != "REVIEWER" || body["user"].(map[string]any)["name"] != "b" {
		t.Fatal(w[1].body)
	}
}

func TestPrReviewerAddDecisions(t *testing.T) {
	for _, c := range []struct {
		name, user, out string
		posts           int
	}{
		{"already, other case", "Bob.Example", "Bob.Example already a reviewer\n", 0},
		{"already, by slug", "bex", "bex already a reviewer\n", 0},
		{"already, by name", "bob.example", "bob.example already a reviewer\n", 0},
		{"author", "ME", "ME is the author\n", 0},
		{"new", "x", "added x\n", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, map[string][]seqResp{
				"GET " + rvPR:                    {{200, rvPRBody("me", "bob.example/bex")}},
				"POST " + rvPR + "/participants": {rvOK("x")},
			})
			defer done()
			out, err := rvRun("add", "P/r", "9", c.user)
			if err != nil || out != c.out || len(rvWrites(*reqs)) != c.posts {
				t.Fatalf("%q %v %d", out, err, len(rvWrites(*reqs)))
			}
		})
	}
}

func TestPrReviewerAddDedupeThroughResponse(t *testing.T) {
	// the same user typed by name and by slug: the POST answer carries the slug
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me")}},
		"POST " + rvPR + "/participants": {{200, `{"user":{"name":"Jo.Doe","slug":"jdoe","active":true},"role":"REVIEWER"}`}},
	})
	defer done()
	out, err := rvRun("add", "P/r", "9", "Jo.Doe", "jdoe")
	if err != nil || out != "added Jo.Doe\njdoe already a reviewer\n" || len(rvWrites(*reqs)) != 1 {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrReviewerAddPartialFailure(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR: {{200, rvPRBody("me")}, {200, rvPRBody("me", "a", "c")}},
		"POST " + rvPR + "/participants": {rvOK("a"),
			{400, `{"errors":[{"message":"User b is not active"}]}`}, rvOK("c")},
	})
	defer done()
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "b", "c", "--json")
	if out != `[{"role":"REVIEWER","status":"UNAPPROVED","user":{"active":true,"name":"a","slug":"a"}},{"role":"REVIEWER","status":"UNAPPROVED","user":{"active":true,"name":"c","slug":"c"}}]`+"\n" {
		t.Fatalf("stdout %q", out)
	}
	if errOut != "added a\nadded c\n" {
		t.Fatalf("stderr %q", errOut)
	}
	if err == nil || err.Error() != "reviewer changes failed: b: User b is not active" {
		t.Fatalf("%v", err)
	}
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Status != 400 {
		t.Fatalf("no *client.Error 400: %v", err)
	}
}

func TestPrReviewerAddPartialFailurePlain(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR: {{200, rvPRBody("me")}},
		"POST " + rvPR + "/participants": {rvOK("a"),
			{400, `{"errors":[{"message":"nope"}]}`}, {400, `{"errors":[{"message":"nah"}]}`}},
	})
	defer done()
	out, err := rvRun("add", "P/r", "9", "a", "b", "c")
	if out != "added a\n" || err == nil || err.Error() != "reviewer changes failed: b: nope; c: nah" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrReviewerAddBare404(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me")}},
		"POST " + rvPR + "/participants": {{404, `<html><body>Not Found</body></html>`}},
	})
	defer done()
	_, err := rvRun("add", "P/r", "9", "ghost")
	if err == nil || err.Error() != "reviewer changes failed: ghost: not found (no such user?)" {
		t.Fatalf("%v", err)
	}
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Status != 404 {
		t.Fatal("no 404 in chain")
	}
}

func TestPrReviewerJSON404MessageKept(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me")}},
		"POST " + rvPR + "/participants": {{404, `{"errors":[{"message":"User ghost does not exist"}]}`}},
	})
	defer done()
	_, err := rvRun("add", "P/r", "9", "ghost")
	if err == nil || err.Error() != "reviewer changes failed: ghost: User ghost does not exist" {
		t.Fatalf("%v", err)
	}
}

func TestPrReviewerJSON(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me")}, {200, rvPRBody("me", "a")}},
		"POST " + rvPR + "/participants": {rvOK("a")},
	})
	defer done()
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "--json")
	if err != nil || errOut != "added a\n" {
		t.Fatalf("%q %v", errOut, err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 {
		t.Fatalf("%q %v", out, err)
	}
	if ceMethods(*reqs) != "GET,POST,GET" {
		t.Fatal(ceMethods(*reqs))
	}
}

func TestPrReviewerJSONNoopNoReread(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + rvPR: {{200, rvPRBody("me", "a")}}})
	defer done()
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "--json")
	if err != nil || errOut != "a already a reviewer\n" || ceMethods(*reqs) != "GET" {
		t.Fatalf("%q %v %s", errOut, err, ceMethods(*reqs))
	}
	if !strings.HasPrefix(out, `[{`) {
		t.Fatal(out)
	}
}

func TestPrReviewerRawNoReviewers(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{"GET " + rvPR: {{200, `{"id":9,"author":{"user":{"name":"me"}}}`}}})
	defer done()
	out, _, err := runBoth("pr", "reviewer", "remove", "P/r", "9", "a", "--raw")
	if err != nil || out != "[]\n" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrReviewerJSONRereadFails(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me")}, {500, `{"errors":[{"message":"boom"}]}`}},
		"POST " + rvPR + "/participants": {rvOK("a")},
	})
	defer done()
	out, _, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "--json")
	if out != "" || err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrReviewerUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"add", "P/r", "9"},
		{"remove", "P/r", "9"},
		{"add", "P/r", "abc", "u"},
		{"add", "P/r", "0", "u"},
		{"remove", "P/r", "9", "u", "--from-pr", "3"},
	} {
		_, err := rvRun(args[0], args[1:]...)
		if !isUsage(err) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if err := run([]string{"pr", "reviewer"}); !isUsage(err) || !strings.Contains(err.Error(), "add|remove") {
		t.Errorf("%v", err)
	}
}

func TestPrReviewerRemove(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                          {{200, rvPRBody("me", "bob.example/b e")}},
		"DELETE " + rvPR + "/participants/b e": {{204, ``}},
	})
	defer done()
	out, err := rvRun("remove", "P/r", "9", "Bob.Example", "B E")
	if err != nil || out != "removed Bob.Example\nB E not a reviewer\n" {
		t.Fatalf("%q %v", out, err)
	}
	w := rvWrites(*reqs)
	if len(w) != 1 || w[0].method != "DELETE" || w[0].path != rvPR+"/participants/b e" {
		t.Fatalf("%+v", w)
	}
}

func TestPrReviewerRemoveNotReviewer(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + rvPR: {{200, rvPRBody("me", "a")}}})
	defer done()
	out, err := rvRun("remove", "P/r", "9", "zed")
	if err != nil || out != "zed not a reviewer\n" || len(rvWrites(*reqs)) != 0 {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrReviewerRemoveBare404(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                        {{200, rvPRBody("me", "a")}},
		"DELETE " + rvPR + "/participants/a": {{404, `<html>x</html>`}},
	})
	defer done()
	_, err := rvRun("remove", "P/r", "9", "a")
	if err == nil || err.Error() != "reviewer changes failed: a: not found (no such user?)" {
		t.Fatalf("%v", err)
	}
}

func TestPrReviewerHelp(t *testing.T) {
	out := capture(func() { run([]string{"pr", "reviewer", "-h"}) })
	if !strings.Contains(out, "pr reviewer add") || !strings.Contains(out, "pr reviewer remove") || strings.Contains(out, "pr list") {
		t.Fatalf("%q", out)
	}
	out = capture(func() { run([]string{"pr", "reviewer", "add", "-h"}) })
	if !strings.Contains(out, "pr reviewer add") || strings.Contains(out, "pr reviewer remove") {
		t.Fatalf("%q", out)
	}
}

func TestPrMergeUsers(t *testing.T) {
	got := prMergeUsers([]string{"A", "b", "a"}, []map[string]any{{"name": "B"}, {"name": "c", "active": false}})
	var names []string
	for _, c := range got {
		names = append(names, c.name)
	}
	if strings.Join(names, ",") != "A,b,c" || got[0].copied != nil || got[2].copied == nil {
		t.Fatalf("%+v", got)
	}
}
