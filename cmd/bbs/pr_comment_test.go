package main

import (
	"encoding/json"
	"flag"
	"strings"
	"testing"
)

// Fixture thread: root 10 (resolved) with reply 11 (version 0). Task 12 is a root of its own.
const (
	cvRoot  = `{"id":10,"version":3,"text":"root text","createdDate":1781280768647,"author":{"name":"al"},"threadResolved":true,"threadResolvedDate":1781380768647,"threadResolver":{"name":"bo"},"permittedOperations":{"editable":true,"transitionable":true,"deletable":true},"comments":[%REPLY%]}`
	cvReply = `{"id":11,"version":0,"text":"reply text","createdDate":1781280768647,"author":{"name":"bo"},"threadResolved":true,"links":{"self":[{"href":"x"}]},"permittedOperations":{"editable":false,"transitionable":true,"deletable":false},"comments":[]}`
	cvTask  = `{"id":12,"version":1,"text":"do it","createdDate":1781280768647,"author":{"name":"al"},"severity":"BLOCKER","state":"RESOLVED","resolver":{"name":"cy"},"resolvedDate":1781380768647,"threadResolved":false,"permittedOperations":{"editable":true},"comments":[]}`
)

// cvAnchored is root 13 with a multi-line anchor on the comment itself (10.2 also carries `anchor` there).
// cvReacted is root 14 with reactions (properties.reactions[]).
const cvReacted = `{"id":14,"version":0,"text":"nice","createdDate":1781280768647,"author":{"name":"al"},"threadResolved":false,"permittedOperations":{"editable":false},"comments":[],` + reactionsProps + `}`

const cvAnchored = `{"id":13,"version":0,"text":"range","createdDate":1781280768647,"author":{"name":"al"},"threadResolved":false,"permittedOperations":{"editable":true},"comments":[],"anchor":{"path":"a.go","line":15,"lineType":"REMOVED","fileType":"FROM","multilineMarker":{"startLine":10,"startLineType":"REMOVED"}}}`

func cvThread() string { return strings.Replace(cvRoot, "%REPLY%", cvReply, 1) }

// cvActivities wraps comments as the activity page of the PR.
func cvActivities(comments ...string) string {
	var vs []string
	for _, c := range comments {
		vs = append(vs, `{"action":"COMMENTED","commentAction":"ADDED","comment":`+c+`}`)
	}
	return `{"isLastPage":true,"values":[` + strings.Join(vs, ",") + `]}`
}

func cvRoutes() map[string]string {
	return map[string]string{
		"GET " + prPath + "/9/comments/10": cvThread(),
		"GET " + prPath + "/9/comments/11": cvReply,
		"GET " + prPath + "/9/comments/12": cvTask,
		"GET " + prPath + "/9/comments/13": cvAnchored,
		"GET " + prPath + "/9/comments/14": cvReacted,
		"GET " + prPath + "/9/activities":  cvActivities(cvTask, cvThread(), cvAnchored, cvReacted),
	}
}

func cvRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var err error
	out := capture(func() { err = run(append([]string{"pr", "comment", "view"}, args...)) })
	return out, err
}

func TestPrCommentRoot(t *testing.T) {
	root := func(t *testing.T, cid string) (map[string]any, error) {
		cl, err := (&common{}).client()
		if err != nil {
			t.Fatal(err)
		}
		return prCommentRoot(cl, "/rest/api/1.0/projects/P/repos/r/pull-requests/9", cid)
	}
	t.Run("fast path: one limited request", func(t *testing.T) {
		reqs, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": cvActivities(cvThread())})
		defer done()
		got, err := root(t, "11")
		if err != nil || str(got, "id") != "10" {
			t.Fatalf("%v %v", got, err)
		}
		var acts []prReq
		for _, r := range *reqs {
			if strings.HasSuffix(r.path, "/activities") {
				acts = append(acts, r)
			}
		}
		if len(acts) != 1 || !strings.Contains(acts[0].query, "fromId=11") || !strings.Contains(acts[0].query, "fromType=COMMENT") || !strings.Contains(acts[0].query, "limit=1") {
			t.Fatalf("%+v", acts)
		}
		if strings.Contains(acts[0].query, "start=") {
			t.Fatalf("not a plain Get: %q", acts[0].query)
		}
	})
	t.Run("a root is its own root", func(t *testing.T) {
		_, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": cvActivities(cvTask)})
		defer done()
		if got, err := root(t, "12"); err != nil || str(got, "id") != "12" {
			t.Fatalf("%v %v", got, err)
		}
	})
	t.Run("containment miss falls back to the full walk", func(t *testing.T) {
		// first value is another thread (server ignored fromId): the walk finds 10
		reqs, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": cvActivities(cvTask, cvThread())})
		defer done()
		got, err := root(t, "11")
		if err != nil || str(got, "id") != "10" {
			t.Fatalf("%v %v", got, err)
		}
		var qs []string
		for _, r := range *reqs {
			if strings.HasSuffix(r.path, "/activities") {
				qs = append(qs, r.query)
			}
		}
		if len(qs) != 2 || !strings.Contains(qs[0], "fromId=11") || strings.Contains(qs[1], "fromId") {
			t.Fatalf("%q", qs)
		}
	})
	t.Run("unknown id, 404 on the lookup", func(t *testing.T) {
		_, done := prServer(t, map[string]string{})
		defer done()
		if _, err := root(t, "99"); err == nil || err.Error() != "comment #99 not found in PR 9" {
			t.Fatal(err)
		}
	})
	t.Run("unknown id, absent after the full walk", func(t *testing.T) {
		_, done := prServer(t, map[string]string{"GET " + prPath + "/9/activities": cvActivities(cvTask)})
		defer done()
		if _, err := root(t, "99"); err == nil || err.Error() != "comment #99 not found in PR 9" {
			t.Fatal(err)
		}
	})
}

func TestPrThreadIndex(t *testing.T) {
	var a map[string]any
	json.Unmarshal([]byte(`{"comment":{"id":1,"comments":[{"id":2,"comments":[{"id":3}]}]}}`), &a)
	nested, rootOf := prThreadIndex([]map[string]any{a})
	if nested["1"] || !nested["2"] || !nested["3"] || rootOf["2"] != "1" || rootOf["3"] != "1" || len(rootOf) != 2 {
		t.Fatal(nested, rootOf)
	}
}

func TestPrCommentViewText(t *testing.T) {
	d, r := day(1781280768647), day(1781380768647)
	cases := []struct{ name, id, want string }{
		{"root", "10", "id: 10\nauthor: al\ndate: " + d + "\nversion: 3\nthread-resolved: true\nresolver: bo\nresolved: " + r + "\neditable: true\n\nroot text\n"},
		{"reply", "11", "id: 11\nauthor: bo\ndate: " + d + "\nversion: 0\nroot: 10\nthread-resolved: true\neditable: false\n\nreply text\n"},
		{"anchored", "13", "id: 13\nauthor: al\ndate: " + d + "\nlocation: a.go:10-15 (old)\nversion: 0\nthread-resolved: false\neditable: true\n\nrange\n"},
		{"reactions", "14", "id: 14\nauthor: al\ndate: " + d + "\nversion: 0\nthread-resolved: false\neditable: false\nreactions: thumbsup 2 (a, b); heart 1 (c)\n\nnice\n"},
		{"task", "12", "id: 12\nauthor: al\ndate: " + d + "\nversion: 1\nthread-resolved: false\neditable: true\nseverity: BLOCKER\nstate: RESOLVED\ntask-resolver: cy " + r + "\n\ndo it\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			routes := cvRoutes()
			// the lookup answers with the thread that holds the comment
			routes["GET "+prPath+"/9/activities"] = cvActivities(map[string]string{"10": cvThread(), "11": cvThread(), "12": cvTask, "13": cvAnchored, "14": cvReacted}[c.id])
			_, done := prServer(t, routes)
			defer done()
			out, err := cvRun(t, "P/r", "9", c.id)
			if err != nil || out != c.want {
				t.Fatalf("%v\n got %q\nwant %q", err, out, c.want)
			}
		})
	}
}

func TestPrCommentViewJSONAndRaw(t *testing.T) {
	routes := cvRoutes()
	routes["GET "+prPath+"/9/activities"] = cvActivities(cvThread())
	reqs, done := prServer(t, routes)
	defer done()

	// --json: pruned object plus root; version 0 survives pruning
	out, err := cvRun(t, "P/r", "9", "11", "--json")
	var m map[string]any
	if err != nil || json.Unmarshal([]byte(out), &m) != nil {
		t.Fatalf("%v %q", err, out)
	}
	if v, ok := m["version"].(float64); !ok || v != 0 {
		t.Fatalf("version 0 lost: %q", out)
	}
	if m["root"] != float64(10) || m["id"] != float64(11) || m["links"] != nil || m["text"] != "reply text" {
		t.Fatalf("%q", out)
	}
	if _, ok := m["permittedOperations"]; !ok {
		t.Fatalf("%q", out)
	}
	// a root has no root key
	out, _ = cvRun(t, "P/r", "9", "10", "--json")
	m = nil
	json.Unmarshal([]byte(out), &m)
	if _, has := m["root"]; has || m["id"] != float64(10) {
		t.Fatalf("%q", out)
	}

	// --raw: the server's object unchanged, no lookup request
	*reqs = nil
	out, err = cvRun(t, "P/r", "9", "11", "--raw")
	var got, want any
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || json.Unmarshal([]byte(cvReply), &want) != nil {
		t.Fatalf("%v %q", err, out)
	}
	if a, _ := json.Marshal(got); string(a) != func() string { b, _ := json.Marshal(want); return string(b) }() {
		t.Fatalf("raw changed: %s", out)
	}
	for _, r := range *reqs {
		if strings.HasSuffix(r.path, "/activities") {
			t.Fatalf("--raw should not look up the root: %+v", *reqs)
		}
	}
}

func TestPrCommentViewUsageErrors(t *testing.T) {
	for _, a := range [][]string{{"P/r", "9"}, {"P/r", "x", "5"}, {"P/r", "9", "0"}, {"P/r", "9", "5", "6"}} {
		if _, err := cvRun(t, a...); err == nil {
			t.Errorf("%v: no error", a)
		} else if _, ok := err.(usageError); !ok {
			t.Errorf("%v: not a usage error: %T %v", a, err, err)
		}
	}
	// a positional "view" after the repo or flags is a hint, not a PR-id error
	err := run([]string{"pr", "comment", "P/r", "view", "9", "5"})
	if _, ok := err.(usageError); !ok || !strings.Contains(err.Error(), "bbs pr comment view") {
		t.Fatalf("%v", err)
	}
	err = run([]string{"pr", "comment", "--body", "x", "view", "9", "5"})
	if _, ok := err.(usageError); !ok || !strings.Contains(err.Error(), "bbs pr comment view") {
		t.Fatalf("%v", err)
	}
}

func TestNestedHelp(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
		not  []string
	}{
		{[]string{"pr", "comment", "view", "-h"}, "pr comment view [PROJ/repo] ID COMMENT_ID", []string{"--body"}},
		{[]string{"pr", "comment", "-h"}, "pr comment [PROJ/repo] ID (--body B", []string{"pr comment view"}},
		{[]string{"pr", "view", "-h"}, "pr view [PROJ/repo] ID", nil},
	} {
		var err error
		out := capture(func() { err = run(c.args) })
		if err != nil && err != flag.ErrHelp {
			t.Errorf("%v: %v", c.args, err)
		}
		if !strings.HasPrefix(out, c.want) {
			t.Errorf("%v: want first line %q, got %q", c.args, c.want, out)
		}
		for _, n := range c.not {
			if strings.Contains(out, n) {
				t.Errorf("%v: unexpected %q in %q", c.args, n, out)
			}
		}
	}
	if u := registry["pr"].usage; strings.Index(u, "\npr comment [") > strings.Index(u, "\npr comment view") {
		t.Error("pr comment view must come after the plain pr comment line")
	}
}

func TestDispatchNestedHelp(t *testing.T) {
	registry["zz"] = cmd{name: "zz", usage: "zz a [X]\nzz b one|two [Y]\nzz b three [Z]"}
	defer delete(registry, "zz")
	out := capture(func() {
		if err := dispatch("zz b", subs{"one": nil}, []string{"-h"}); err != nil {
			t.Error(err)
		}
	})
	if out != "zz b one|two [Y]\nzz b three [Z]\n" {
		t.Fatalf("%q", out)
	}
	if out := capture(func() { dispatch("zz", subs{"a": nil}, []string{"help"}) }); strings.Count(out, "\n") != 3 {
		t.Fatalf("%q", out)
	}
}

func TestNum(t *testing.T) {
	m := map[string]any{"zero": float64(0), "two": float64(2), "s": "x"}
	if v, ok := num(m, "zero"); !ok || v != 0 {
		t.Error("zero must count as present")
	}
	if v, ok := num(m, "two"); !ok || v != 2 {
		t.Error(v, ok)
	}
	if _, ok := num(m, "missing"); ok {
		t.Error("missing")
	}
	if _, ok := num(m, "s"); ok {
		t.Error("string is not a number")
	}
}
