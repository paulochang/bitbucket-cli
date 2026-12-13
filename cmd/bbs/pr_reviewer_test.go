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
	out := capture(func() { err = run(append(append([]string{"pr", "reviewer", sub}, args...), "--apply")) })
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
		{"already, other case", "Bob.Example", "nothing to do: Bob.Example already a reviewer\n", 0},
		{"already, by slug", "bex", "nothing to do: bex already a reviewer\n", 0},
		{"already, by name", "bob.example", "nothing to do: bob.example already a reviewer\n", 0},
		{"author", "ME", "nothing to do: ME is the author\n", 0},
		{"new", "x", "added x\n", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, map[string][]seqResp{
				"GET " + rvPR:                    {{200, rvPRBody("me", "bob.example/bex")}},
				"POST " + rvPR + "/participants": {rvOK("x")},
			})
			defer done()
			out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", c.user, "--apply")
			if err != nil || out+errOut != c.out || len(rvWrites(*reqs)) != c.posts {
				t.Fatalf("%q %q %v %d", out, errOut, err, len(rvWrites(*reqs)))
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
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "Jo.Doe", "jdoe", "--apply")
	if err != nil || out != "added Jo.Doe\n" || errOut != "nothing to do: jdoe already a reviewer\n" || len(rvWrites(*reqs)) != 1 {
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
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "b", "c", "--json", "--apply")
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
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "--json", "--apply")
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
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "--json", "--apply")
	if err != nil || errOut != "nothing to do: a already a reviewer\n" || ceMethods(*reqs) != "GET" {
		t.Fatalf("%q %v %s", errOut, err, ceMethods(*reqs))
	}
	if !strings.HasPrefix(out, `[{`) {
		t.Fatal(out)
	}
}

func TestPrReviewerRawNoReviewers(t *testing.T) {
	_, done := prSeqServer(t, map[string][]seqResp{"GET " + rvPR: {{200, `{"id":9,"author":{"user":{"name":"me"}}}`}}})
	defer done()
	out, _, err := runBoth("pr", "reviewer", "remove", "P/r", "9", "a", "--raw", "--apply")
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
	out, _, err := runBoth("pr", "reviewer", "add", "P/r", "9", "a", "--json", "--apply")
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
	out, errOut, err := runBoth("pr", "reviewer", "remove", "P/r", "9", "Bob.Example", "B E", "--apply")
	if err != nil || out != "removed Bob.Example\n" || errOut != "nothing to do: B E not a reviewer\n" {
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
	out, errOut, err := runBoth("pr", "reviewer", "remove", "P/r", "9", "zed", "--apply")
	if err != nil || out != "" || errOut != "nothing to do: zed not a reviewer\n" || len(rvWrites(*reqs)) != 0 {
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

const rvSrc = prPath + "/93"

func rvSrcBody(users ...map[string]any) string {
	var revs []any
	for _, u := range users {
		revs = append(revs, map[string]any{"user": u, "role": "REVIEWER"})
	}
	b, _ := json.Marshal(map[string]any{"id": 93, "reviewers": revs})
	return string(b)
}

func TestPrReviewerAddFromPR(t *testing.T) {
	gone := rvUser("gone", "gone")
	gone["active"] = false
	noActive := map[string]any{"name": "keep", "slug": "keep"}
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:                    {{200, rvPRBody("me", "have")}},
		"GET " + rvSrc:                   {{200, rvSrcBody(rvUser("have", "have"), rvUser("ME", "me"), gone, noActive, rvUser("new", "new"), rvUser("x", "x"))}},
		"POST " + rvPR + "/participants": {rvOK("x"), rvOK("keep"), rvOK("new")},
	})
	defer done()
	out, errOut, err := runBoth("pr", "reviewer", "add", "P/r", "9", "x", "--from-pr", "#93", "--apply")
	want := "added x\nadded keep\nadded new\n"
	wantErr := "nothing to do: have already a reviewer\nnothing to do: ME is the author\nwarning: skipped gone (inactive)\n"
	if err != nil || out != want || errOut != wantErr {
		t.Fatalf("%q %q %v", out, errOut, err)
	}
	if w := rvWrites(*reqs); len(w) != 3 {
		t.Fatalf("%+v", w)
	}
	// only --from-pr, no USER
	if _, err := rvRun("add", "P/r", "9", "--from-pr", "93"); err != nil {
		t.Fatal(err)
	}
}

func TestPrReviewerAddFromPREmpty(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvPR:  {{200, rvPRBody("me", "have")}},
		"GET " + rvSrc: {{200, rvSrcBody()}},
	})
	defer done()
	_, err := rvRun("add", "P/r", "9", "--from-pr", "93")
	if err == nil || isUsage(err) || !strings.Contains(err.Error(), "PR #93 has no reviewers to copy") {
		t.Fatalf("%v", err)
	}
	if w := rvWrites(*reqs); len(w) != 0 {
		t.Fatalf("%+v", w)
	}
}

func TestPrReviewerFromPRUsage(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{})
	defer done()
	for _, a := range [][]string{
		{"add", "P/r", "95", "u", "--from-pr", "95"},
		{"add", "P/r", "#95", "--from-pr", "95"},
		{"add", "P/r", "95", "--from-pr", "#095"},
		{"add", "P/r", "95", "--from-pr", "abc"},
		{"add", "P/r", "95", "u", "--from-pr", "0"},
	} {
		if _, err := rvRun(a[0], a[1:]...); !isUsage(err) {
			t.Errorf("%v: %v", a, err)
		}
	}
	if len(*reqs) != 0 {
		t.Fatalf("%+v", *reqs)
	}
}

func rvCreate(args ...string) (string, error) {
	var err error
	out := capture(func() {
		err = run(append(append([]string{"pr", "create", "P/r", "--from", "f", "--title", "T"}, args...), "--apply"))
	})
	return out, err
}

func TestPrCreateReviewersFrom(t *testing.T) {
	gone := rvUser("gone", "gone")
	gone["active"] = false
	reqs, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvSrc: {{200, rvSrcBody(rvUser("A", "a"), rvUser("alice.example", "alice.example"), gone, rvUser("c", "c"))}},
		"GET /rest/api/1.0/projects/P/repos/r/default-branch": {{200, `{"id":"refs/heads/develop"}`}},
		"POST " + prPath: {{200, `{"id":12}`}},
	})
	defer done()
	out, err := rvCreate("--reviewer", "a", "--reviewer", "me", "--reviewers-from", "#93")
	if err != nil || out != "created #12\n" {
		t.Fatalf("%q %v", out, err)
	}
	var body map[string]any
	json.Unmarshal([]byte(find(*reqs, "POST", prPath).body), &body)
	var names []string
	for _, r := range body["reviewers"].([]any) {
		names = append(names, r.(map[string]any)["user"].(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "a,me,c" {
		t.Fatal(names)
	}
	// source read comes before the default-branch read
	var order []string
	for _, r := range *reqs {
		order = append(order, r.method+" "+r.path)
	}
	if i, j := strings.Index(strings.Join(order, "|"), rvSrc), strings.Index(strings.Join(order, "|"), "default-branch"); i < 0 || j < i {
		t.Fatal(order)
	}
}

func TestPrCreateReviewersFromStderr(t *testing.T) {
	gone := rvUser("gone", "gone")
	gone["active"] = false
	_, done := prSeqServer(t, map[string][]seqResp{
		"GET " + rvSrc: {{200, rvSrcBody(rvUser("Alice.Example", "x"), gone)}},
		"GET /rest/api/1.0/projects/P/repos/r/default-branch": {{200, `{"id":"refs/heads/develop"}`}},
		"POST " + prPath: {{200, `{"id":12}`}},
	})
	defer done()
	var err error
	_, errOut := captureBoth(func() { _, err = rvCreate("--reviewers-from", "93") })
	if err != nil || errOut != "warning: skipped Alice.Example (author)\nwarning: skipped gone (inactive)\n" {
		t.Fatalf("%q %v", errOut, err)
	}
}

func TestPrCreateReviewersFromBadID(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{})
	defer done()
	for _, v := range []string{"abc", "0", "-3"} {
		if _, err := rvCreate("--reviewers-from", v); !isUsage(err) {
			t.Errorf("%s: %v", v, err)
		}
	}
	if len(*reqs) != 0 {
		t.Fatalf("%+v", *reqs)
	}
}
