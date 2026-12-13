package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const roBase = prPath + "/9"

// roComment is a GET response of a comment (id, version, editable, thread state).
func roComment(id, version int, resolved bool) string {
	b, _ := json.Marshal(map[string]any{
		"id": id, "version": version, "text": "t", "threadResolved": resolved,
		"permittedOperations": map[string]any{"editable": true},
	})
	return string(b)
}

// roRootWithReply is the thread object of root 10 holding reply 11 (for the activities lookup).
func roRootWithReply(resolved bool) string {
	return `{"id":10,"version":3,"threadResolved":` + map[bool]string{true: "true", false: "false"}[resolved] +
		`,"comments":[{"id":11,"version":1}]}`
}

func roRun(args ...string) (string, string, error) {
	var err error
	out, errOut := captureBoth(func() { err = run(args) })
	return out, errOut, err
}

// roSeq lists the recorded requests as "METHOD /path-after-the-PR", without the user lookup.
func roSeq(reqs []prReq) string {
	var s []string
	for _, r := range reqs {
		if r.path != "/rest/api/1.0/application-properties" {
			s = append(s, r.method+" "+strings.TrimPrefix(r.path, roBase))
		}
	}
	return strings.Join(s, ", ")
}

func roBody(t *testing.T, r prReq) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.body), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func roPuts(reqs []prReq) []prReq {
	var p []prReq
	for _, r := range reqs {
		if r.method == "PUT" {
			p = append(p, r)
		}
	}
	return p
}

func TestPrCommentReplyDiagnosis(t *testing.T) {
	html400 := seqResp{400, `<html><body>Bad Request</body></html>`}
	t.Run("resolved thread", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"POST " + roBase + "/comments":   {html400},
			"GET " + roBase + "/comments/11": {{200, roComment(11, 1, true)}},
			"GET " + roBase + "/activities":  {{200, cvActivities(roRootWithReply(true))}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--body", "x", "--apply")
		want := "thread #10 is resolved; reopen it with bbs pr thread reopen or pass --reopen"
		if err == nil || err.Error() != want || errors.As(err, new(usageError)) {
			t.Fatal(err)
		}
		if got := roSeq(*reqs); got != "POST /comments, GET /comments/11, GET /activities" {
			t.Fatal(got)
		}
	})
	t.Run("open thread keeps the original error", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"POST " + roBase + "/comments":   {html400},
			"GET " + roBase + "/comments/11": {{200, roComment(11, 1, false)}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--body", "x", "--apply")
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "resolved") {
			t.Fatal(err)
		}
	})
	t.Run("failed diagnosis keeps the original error", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{"POST " + roBase + "/comments": {html400}})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--body", "x", "--apply")
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
			t.Fatal(err)
		}
	})
}

func roReplyRoutes(post seqResp, rootGets ...seqResp) map[string][]seqResp {
	return map[string][]seqResp{
		"GET " + roBase + "/activities":  {{200, cvActivities(roRootWithReply(true))}},
		"GET " + roBase + "/comments/10": rootGets,
		"PUT " + roBase + "/comments/10": {{200, `{"id":10}`}},
		"POST " + roBase + "/comments":   {post},
	}
}

func TestPrCommentReplyReopen(t *testing.T) {
	t.Run("happy path", func(t *testing.T) {
		// the reopen PUT uses the version of the root the activities returned;
		// only the final resolve re-reads it
		reqs, done := prSeqServer(t, roReplyRoutes(seqResp{200, `{"id":12,"version":0}`}, seqResp{200, roComment(10, 3, false)}))
		defer done()
		out, errOut, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--apply")
		if err != nil {
			t.Fatal(err)
		}
		if out != "reopened #10\nresolved #10\ncommented #12\n" || errOut != "" {
			t.Fatalf("%q / %q", out, errOut)
		}
		want := "GET /activities, PUT /comments/10, POST /comments, GET /comments/10, PUT /comments/10"
		if got := roSeq(*reqs); got != want {
			t.Fatal(got)
		}
		puts := roPuts(*reqs)
		if b := roBody(t, puts[0]); len(b) != 2 || b["version"] != float64(3) || b["threadResolved"] != false {
			t.Fatalf("%s", puts[0].body)
		}
		if b := roBody(t, puts[1]); len(b) != 2 || b["version"] != float64(3) || b["threadResolved"] != true {
			t.Fatalf("%s", puts[1].body)
		}
	})
	t.Run("post fails, resolve still sent", func(t *testing.T) {
		reqs, done := prSeqServer(t, roReplyRoutes(seqResp{500, `{"errors":[{"message":"boom"}]}`},
			seqResp{200, roComment(10, 3, true)}, seqResp{200, roComment(10, 3, false)}))
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--apply")
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatal(err)
		}
		if n := len(roPuts(*reqs)); n != 2 {
			t.Fatalf("%d PUTs", n)
		}
		if b := roBody(t, roPuts(*reqs)[1]); b["threadResolved"] != true {
			t.Fatal(b)
		}
	})
	t.Run("post and resolve both fail", func(t *testing.T) {
		routes := roReplyRoutes(seqResp{500, `{"errors":[{"message":"boom"}]}`},
			seqResp{200, roComment(10, 3, true)}, seqResp{200, roComment(10, 3, false)})
		routes["PUT "+roBase+"/comments/10"] = []seqResp{{200, `{"id":10}`}, {500, `{"errors":[{"message":"nope"}]}`}}
		_, done := prSeqServer(t, routes)
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--apply")
		if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "nope") {
			t.Fatal(err)
		}
	})
	t.Run("reopen fails, nothing posted", func(t *testing.T) {
		routes := roReplyRoutes(seqResp{200, `{"id":12}`}, seqResp{200, roComment(10, 3, true)})
		routes["PUT "+roBase+"/comments/10"] = []seqResp{{403, `{"errors":[{"message":"no way"}]}`}}
		reqs, done := prSeqServer(t, routes)
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--apply")
		if err == nil || !strings.Contains(err.Error(), "can't reopen thread #10: no way") {
			t.Fatal(err)
		}
		if find(*reqs, "POST", roBase+"/comments") != nil || len(roPuts(*reqs)) != 1 {
			t.Fatal(roSeq(*reqs))
		}
	})
	t.Run("open thread sends only the post", func(t *testing.T) {
		routes := roReplyRoutes(seqResp{200, `{"id":12}`})
		routes["GET "+roBase+"/activities"] = []seqResp{{200, cvActivities(roRootWithReply(false))}}
		reqs, done := prSeqServer(t, routes)
		defer done()
		out, _, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--apply")
		if err != nil || out != "commented #12\n" {
			t.Fatal(out, err)
		}
		if len(roPuts(*reqs)) != 0 || find(*reqs, "GET", roBase+"/comments/10") != nil {
			t.Fatal(roSeq(*reqs))
		}
	})
	t.Run("json keeps stdout to the comment", func(t *testing.T) {
		_, done := prSeqServer(t, roReplyRoutes(seqResp{200, `{"id":12,"version":0}`},
			seqResp{200, roComment(10, 3, true)}, seqResp{200, roComment(10, 3, false)}))
		defer done()
		out, errOut, err := roRun("pr", "comment", "P/r", "9", "--reply", "11", "--reopen", "--body", "x", "--json", "--apply")
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if json.Unmarshal([]byte(out), &m) != nil || m["id"] != float64(12) || strings.Contains(out, "reopened") {
			t.Fatalf("stdout %q", out)
		}
		if errOut != "reopened #10\nresolved #10\n" {
			t.Fatalf("stderr %q", errOut)
		}
	})
	t.Run("without --reply is a usage error", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{})
		defer done()
		_, _, err := roRun("pr", "comment", "P/r", "9", "--reopen", "--body", "x", "--apply")
		if err == nil || !errors.As(err, new(usageError)) || !strings.Contains(err.Error(), "--reopen") {
			t.Fatal(err)
		}
		if roSeq(*reqs) != "" {
			t.Fatal(roSeq(*reqs))
		}
	})
}

func TestPrCommentEditReopen(t *testing.T) {
	t.Run("root: the final resolve uses the re-read version", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/activities": {{200, cvActivities(roRootWithReply(true))}},
			"GET " + roBase + "/comments/10": {
				{200, roComment(10, 3, true)},  // editable check before touching the thread
				{200, roComment(10, 3, false)}, // the comment, after the reopen
				{200, roComment(10, 4, false)}, // root again: the edit bumped its version
			},
			"PUT " + roBase + "/comments/10": {{200, `{"id":10}`}, {200, `{"id":10,"version":4}`}, {200, `{"id":10}`}},
		})
		defer done()
		out, errOut, err := roRun("pr", "comment", "edit", "P/r", "9", "10", "--reopen", "--body", "new", "--apply")
		if err != nil {
			t.Fatal(err)
		}
		if out != "reopened #10\nresolved #10\nedited #10 (version 4)\n" || errOut != "" {
			t.Fatalf("%q / %q", out, errOut)
		}
		want := "GET /comments/10, GET /activities, PUT /comments/10, GET /comments/10, PUT /comments/10, GET /comments/10, PUT /comments/10"
		if got := roSeq(*reqs); got != want {
			t.Fatal(got)
		}
		puts := roPuts(*reqs)
		if b := roBody(t, puts[0]); b["version"] != float64(3) || b["threadResolved"] != false || len(b) != 2 {
			t.Fatal(puts[0].body)
		}
		if b := roBody(t, puts[1]); b["version"] != float64(3) || b["text"] != "new" || len(b) != 2 {
			t.Fatal(puts[1].body)
		}
		if b := roBody(t, puts[2]); b["version"] != float64(4) || b["threadResolved"] != true || len(b) != 2 {
			t.Fatal(puts[2].body)
		}
	})
	t.Run("reply", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/activities":  {{200, cvActivities(roRootWithReply(true))}},
			"GET " + roBase + "/comments/11": {{200, roComment(11, 1, true)}, {200, roComment(11, 1, false)}},
			"GET " + roBase + "/comments/10": {{200, roComment(10, 3, false)}},
			"PUT " + roBase + "/comments/10": {{200, `{"id":10}`}},
			"PUT " + roBase + "/comments/11": {{200, `{"id":11,"version":2}`}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "edit", "P/r", "9", "11", "--reopen", "--body", "new", "--apply")
		if err != nil {
			t.Fatal(err)
		}
		want := "GET /comments/11, GET /activities, PUT /comments/10, GET /comments/11, PUT /comments/11, GET /comments/10, PUT /comments/10"
		if got := roSeq(*reqs); got != want {
			t.Fatal(got)
		}
		if b := roBody(t, roPuts(*reqs)[2]); b["version"] != float64(3) || b["threadResolved"] != true {
			t.Fatal(b)
		}
	})
	t.Run("not editable: refused before the thread is touched", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/comments/11": {{200, `{"id":11,"version":1,"threadResolved":true,"permittedOperations":{"editable":false}}`}},
		})
		defer done()
		_, _, err := roRun("pr", "comment", "edit", "P/r", "9", "11", "--reopen", "--body", "new", "--apply")
		if err == nil || err.Error() != "can't edit #11: only its author can" {
			t.Fatal(err)
		}
		if roSeq(*reqs) != "GET /comments/11" {
			t.Fatal(roSeq(*reqs))
		}
	})
	t.Run("json: step lines on stderr", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{
			"GET " + roBase + "/activities":  {{200, cvActivities(roRootWithReply(true))}},
			"GET " + roBase + "/comments/10": {{200, roComment(10, 3, true)}, {200, roComment(10, 3, false)}, {200, roComment(10, 4, false)}},
			"PUT " + roBase + "/comments/10": {{200, `{"id":10}`}, {200, `{"id":10,"version":4}`}, {200, `{"id":10}`}},
		})
		defer done()
		out, errOut, err := roRun("pr", "comment", "edit", "P/r", "9", "10", "--reopen", "--body", "new", "--json", "--apply")
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if json.Unmarshal([]byte(out), &m) != nil || m["version"] != float64(4) {
			t.Fatalf("stdout %q", out)
		}
		if errOut != "reopened #10\nresolved #10\n" {
			t.Fatalf("stderr %q", errOut)
		}
	})
	t.Run("without --reopen the hint names it", func(t *testing.T) {
		reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + roBase + "/comments/10": {{200, roComment(10, 3, true)}}})
		defer done()
		_, _, err := roRun("pr", "comment", "edit", "P/r", "9", "10", "--body", "new", "--apply")
		want := "thread is resolved, so its comments can't be edited; reopen it with bbs pr thread reopen or pass --reopen"
		if err == nil || err.Error() != want {
			t.Fatal(err)
		}
		if roSeq(*reqs) != "GET /comments/10" {
			t.Fatal(roSeq(*reqs))
		}
	})
}
