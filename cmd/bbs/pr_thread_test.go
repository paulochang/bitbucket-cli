package main

import (
	"encoding/json"
	"errors"
	"flag"
	"strings"
	"testing"
)

const thCm = prPath + "/9/comments/10"

// thRoot is the GET response of root comment 10 (version 3, no replies).
func thRoot(resolved bool) string {
	b, _ := json.Marshal(map[string]any{
		"id": 10, "version": 3, "text": "t", "threadResolved": resolved,
		"permittedOperations": map[string]any{"editable": true, "transitionable": true},
	})
	return string(b)
}

func thRun(sub string, args ...string) (string, error) {
	var err error
	out := capture(func() { err = run(append(append([]string{"pr", "thread", sub}, args...), "--apply")) })
	return out, err
}

func thRoutes(resolved bool, put seqResp) map[string][]seqResp {
	return map[string][]seqResp{
		"GET " + thCm:                     {{200, thRoot(resolved)}},
		"GET " + prPath + "/9/activities": {{200, cvActivities(thRoot(resolved))}},
		"PUT " + thCm:                     {put},
	}
}

func TestPrThreadSet(t *testing.T) {
	for _, c := range []struct {
		sub      string
		resolved bool // state before
		want     bool
		out      string
	}{
		{"resolve", false, true, "resolved #10\n"},
		{"reopen", true, false, "reopened #10\n"},
	} {
		t.Run(c.sub, func(t *testing.T) {
			reqs, done := prSeqServer(t, thRoutes(c.resolved, seqResp{200, `{"id":10,"version":3,"threadResolved":` + map[bool]string{true: "true", false: "false"}[c.want] + `}`}))
			defer done()
			out, err := thRun(c.sub, "P/r", "9", "10")
			if err != nil {
				t.Fatal(err)
			}
			if out != c.out {
				t.Fatalf("%q want %q", out, c.out)
			}
			put := find(*reqs, "PUT", thCm)
			if put == nil {
				t.Fatal("no PUT")
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(put.body), &body); err != nil {
				t.Fatal(err)
			}
			if len(body) != 2 || body["version"] != float64(3) || body["threadResolved"] != c.want {
				t.Fatalf("body %s", put.body)
			}
			if !strings.Contains(put.body, `"version":3`) {
				t.Fatalf("version not a number: %s", put.body)
			}
		})
	}
}

func TestPrThreadVersionZero(t *testing.T) {
	routes := thRoutes(false, seqResp{200, `{"id":10}`})
	routes["GET "+thCm] = []seqResp{{200, `{"id":10,"version":0,"threadResolved":false}`}}
	reqs, done := prSeqServer(t, routes)
	defer done()
	if _, err := thRun("resolve", "P/r", "9", "10"); err != nil {
		t.Fatal(err)
	}
	if put := find(*reqs, "PUT", thCm); put == nil || !strings.Contains(put.body, `"version":0`) {
		t.Fatalf("%+v", put)
	}
}

func TestPrThreadNoVersion(t *testing.T) {
	routes := thRoutes(false, seqResp{200, `{}`})
	routes["GET "+thCm] = []seqResp{{200, `{"id":10,"threadResolved":false}`}}
	reqs, done := prSeqServer(t, routes)
	defer done()
	_, err := thRun("resolve", "P/r", "9", "10")
	if err == nil || !strings.Contains(err.Error(), "version") || find(*reqs, "PUT", thCm) != nil {
		t.Fatal(err)
	}
}

func TestPrThreadNoop(t *testing.T) {
	for _, c := range []struct {
		sub      string
		resolved bool
		out      string
	}{
		{"resolve", true, "nothing to do: #10 already resolved\n"},
		{"reopen", false, "nothing to do: #10 already open\n"},
	} {
		t.Run(c.sub, func(t *testing.T) {
			reqs, done := prSeqServer(t, thRoutes(c.resolved, seqResp{200, `{}`}))
			defer done()
			out, errOut, err := runBoth("pr", "thread", c.sub, "P/r", "9", "10", "--apply")
			if err != nil || out != "" || errOut != c.out {
				t.Fatalf("%q %q %v", out, errOut, err)
			}
			if find(*reqs, "PUT", thCm) != nil {
				t.Fatal("PUT sent")
			}
			// --json keeps stdout JSON: the unchanged comment.
			out, err = thRun(c.sub, "P/r", "9", "10", "--json")
			if err != nil || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"id":10`) {
				t.Fatalf("--json %q %v", out, err)
			}
		})
	}
}

func TestPrThreadRefusals(t *testing.T) {
	t.Run("reply", func(t *testing.T) {
		routes := map[string][]seqResp{
			"GET " + prPath + "/9/comments/11": {{200, cvReply}},
			"GET " + prPath + "/9/activities":  {{200, cvActivities(cvThread())}},
		}
		reqs, done := prSeqServer(t, routes)
		defer done()
		_, err := thRun("resolve", "P/r", "9", "11")
		if !errors.As(err, new(usageError)) || err.Error() != "#11 is a reply in thread #10; pass the root id" {
			t.Fatalf("%v", err)
		}
		if ceMethods(*reqs) != "GET,GET" {
			t.Fatal(ceMethods(*reqs))
		}
	})
	t.Run("task", func(t *testing.T) {
		routes := map[string][]seqResp{"GET " + prPath + "/9/comments/12": {{200, cvTask}}}
		reqs, done := prSeqServer(t, routes)
		defer done()
		_, err := thRun("reopen", "P/r", "9", "12")
		if !errors.As(err, new(usageError)) || err.Error() != "#12 is a task; use bbs pr task" {
			t.Fatalf("%v", err)
		}
		if ceMethods(*reqs) != "GET" {
			t.Fatal(ceMethods(*reqs))
		}
	})
	t.Run("usage", func(t *testing.T) {
		_, done := prSeqServer(t, map[string][]seqResp{})
		defer done()
		for _, a := range [][]string{{"P/r", "9"}, {"P/r", "x", "10"}, {"P/r", "9", "0"}} {
			if _, err := thRun("resolve", a...); !errors.As(err, new(usageError)) {
				t.Fatalf("%v: %v", a, err)
			}
		}
	})
}

func TestPrThreadPutErrors(t *testing.T) {
	for _, c := range []struct {
		sub, name, want string
		resp            seqResp
		resolved        bool
	}{
		{"resolve", "409", "comment #10 changed since it was read; run again", seqResp{409, `{"errors":[{"message":"version mismatch"}]}`}, false},
		{"resolve", "401 json", "can't resolve thread #10: nope", seqResp{401, `{"errors":[{"message":"nope"}]}`}, false},
		{"reopen", "403 json", "can't reopen thread #10: nope", seqResp{403, `{"errors":[{"message":"nope"}]}`}, true},
	} {
		t.Run(c.sub+" "+c.name, func(t *testing.T) {
			_, done := prSeqServer(t, thRoutes(c.resolved, c.resp))
			defer done()
			_, err := thRun(c.sub, "P/r", "9", "10")
			if err == nil || err.Error() != c.want || errors.As(err, new(usageError)) {
				t.Fatalf("%v", err)
			}
		})
	}
}

func TestPrThreadJSON(t *testing.T) {
	_, done := prSeqServer(t, thRoutes(false, seqResp{200, `{"id":10,"version":3,"threadResolved":true}`}))
	defer done()
	out, err := thRun("resolve", "P/r", "9", "10", "--json")
	if err != nil || !strings.Contains(out, `"threadResolved":true`) {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrThreadHelp(t *testing.T) {
	var err error
	out := capture(func() { err = run([]string{"pr", "thread", "-h"}) })
	if err != nil || !strings.HasPrefix(out, "pr thread reopen|resolve [PROJ/repo] ID ROOT_COMMENT_ID") || strings.Count(out, "\n") != 1 {
		t.Fatalf("%q %v", out, err)
	}
	out = capture(func() { err = run([]string{"pr", "thread", "resolve", "-h"}) })
	if err != nil && err != flag.ErrHelp {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "pr thread reopen|resolve [PROJ/repo] ID ROOT_COMMENT_ID") || !strings.Contains(out, "(write)") || !strings.Contains(out, "--json") {
		t.Fatalf("%q", out)
	}
	err = run([]string{"pr", "thread", "foo"})
	if err == nil || !strings.Contains(err.Error(), `unknown subcommand "foo" for pr thread`) {
		t.Fatalf("%v", err)
	}
}
