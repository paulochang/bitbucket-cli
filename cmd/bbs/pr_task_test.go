package main

import (
	"encoding/json"
	"errors"
	"flag"
	"strings"
	"testing"
)

const tkCm = prPath + "/9/comments/12"

// tkTask is the GET response of task 12 (state as given, "" = no state field).
func tkTask(state string, version int, resolvedThread bool) string {
	m := map[string]any{
		"id": 12, "version": version, "text": "do it", "severity": "BLOCKER",
		"threadResolved": resolvedThread,
	}
	if state != "" {
		m["state"] = state
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func tkRun(sub string, args ...string) (string, error) {
	var err error
	out := capture(func() { err = run(append(append([]string{"pr", "task", sub}, args...), "--apply")) })
	return out, err
}

func tkRoutes(state string, version int, put seqResp) map[string][]seqResp {
	return map[string][]seqResp{
		"GET " + tkCm: {{200, tkTask(state, version, false)}},
		"PUT " + tkCm: {put},
	}
}

func TestPrTaskSet(t *testing.T) {
	for _, c := range []struct {
		sub, before, want, out string
		version                int
	}{
		{"resolve", "OPEN", "RESOLVED", "resolved task #12\n", 4},
		{"reopen", "RESOLVED", "OPEN", "reopened task #12\n", 4},
		{"resolve", "OPEN", "RESOLVED", "resolved task #12\n", 0},
	} {
		t.Run(c.sub+" v"+string(rune('0'+c.version)), func(t *testing.T) {
			reqs, done := prSeqServer(t, tkRoutes(c.before, c.version, seqResp{200, `{"id":12,"state":"` + c.want + `"}`}))
			defer done()
			out, err := tkRun(c.sub, "P/r", "9", "12")
			if err != nil || out != c.out {
				t.Fatalf("%q %v", out, err)
			}
			put := find(*reqs, "PUT", tkCm)
			if put == nil {
				t.Fatal("no PUT")
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(put.body), &body); err != nil {
				t.Fatal(err)
			}
			if len(body) != 2 || body["version"] != float64(c.version) || body["state"] != c.want {
				t.Fatalf("body %s", put.body)
			}
			if !strings.Contains(put.body, `"version":`+string(rune('0'+c.version))) {
				t.Fatalf("version not a number: %s", put.body)
			}
			if ceMethods(*reqs) != "GET,PUT" {
				t.Fatal(ceMethods(*reqs))
			}
		})
	}
}

func TestPrTaskNoop(t *testing.T) {
	for _, c := range []struct {
		sub, state, out string
	}{
		{"resolve", "RESOLVED", "nothing to do: #12 already resolved\n"},
		{"reopen", "OPEN", "nothing to do: #12 already open\n"},
		{"reopen", "", "nothing to do: #12 already open\n"},
	} {
		t.Run(c.sub+" "+c.state, func(t *testing.T) {
			reqs, done := prSeqServer(t, tkRoutes(c.state, 2, seqResp{200, `{}`}))
			defer done()
			out, errOut, err := runBoth("pr", "task", c.sub, "P/r", "9", "12", "--apply")
			if err != nil || out != "" || errOut != c.out {
				t.Fatalf("%q %q %v", out, errOut, err)
			}
			if find(*reqs, "PUT", tkCm) != nil {
				t.Fatal("PUT sent")
			}
			out, err = tkRun(c.sub, "P/r", "9", "12", "--json")
			if err != nil || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"id":12`) {
				t.Fatalf("--json %q %v", out, err)
			}
		})
	}
}

func TestPrTaskNoVersion(t *testing.T) {
	routes := tkRoutes("OPEN", 1, seqResp{200, `{}`})
	routes["GET "+tkCm] = []seqResp{{200, `{"id":12,"severity":"BLOCKER","state":"OPEN"}`}}
	reqs, done := prSeqServer(t, routes)
	defer done()
	_, err := tkRun("resolve", "P/r", "9", "12")
	if err == nil || !strings.Contains(err.Error(), "version") || find(*reqs, "PUT", tkCm) != nil {
		t.Fatal(err)
	}
}

func TestPrTaskNotATask(t *testing.T) {
	routes := map[string][]seqResp{"GET " + prPath + "/9/comments/10": {{200, thRoot(false)}}}
	reqs, done := prSeqServer(t, routes)
	defer done()
	_, err := tkRun("resolve", "P/r", "9", "10")
	if !errors.As(err, new(usageError)) || err.Error() != "#10 is not a task; use bbs pr thread" {
		t.Fatalf("%v", err)
	}
	if ceMethods(*reqs) != "GET" {
		t.Fatal(ceMethods(*reqs))
	}
	_, done2 := prSeqServer(t, map[string][]seqResp{})
	defer done2()
	for _, a := range [][]string{{"P/r", "9"}, {"P/r", "x", "12"}, {"P/r", "9", "0"}} {
		if _, err := tkRun("resolve", a...); !errors.As(err, new(usageError)) {
			t.Fatalf("%v: %v", a, err)
		}
	}
}

func TestPrTaskPutErrors(t *testing.T) {
	for _, c := range []struct {
		sub, state, name, want string
		resp                   seqResp
	}{
		{"resolve", "OPEN", "409", "comment #12 changed since it was read; run again", seqResp{409, `{"errors":[{"message":"version mismatch"}]}`}},
		{"resolve", "OPEN", "401 json", "can't resolve task #12: nope", seqResp{401, `{"errors":[{"message":"nope"}]}`}},
		{"reopen", "RESOLVED", "403 json", "can't reopen task #12: nope", seqResp{403, `{"errors":[{"message":"nope"}]}`}},
	} {
		t.Run(c.sub+" "+c.name, func(t *testing.T) {
			_, done := prSeqServer(t, tkRoutes(c.state, 1, c.resp))
			defer done()
			_, err := tkRun(c.sub, "P/r", "9", "12")
			if err == nil || err.Error() != c.want || errors.As(err, new(usageError)) {
				t.Fatalf("%v", err)
			}
		})
	}
}

func TestPrTaskDiagnosis(t *testing.T) {
	html400 := seqResp{400, `<html><body>Bad Request</body></html>`}
	t.Run("task in a resolved thread", func(t *testing.T) {
		task := tkTask("OPEN", 1, true)
		root := strings.Replace(cvRoot, "%REPLY%", task, 1)
		reqs, done := prSeqServer(t, map[string][]seqResp{
			"GET " + tkCm:                     {{200, task}},
			"PUT " + tkCm:                     {html400},
			"GET " + prPath + "/9/activities": {{200, cvActivities(root)}},
		})
		defer done()
		_, err := tkRun("resolve", "P/r", "9", "12")
		want := "thread #10 is resolved; reopen it with bbs pr thread reopen"
		if err == nil || err.Error() != want || errors.As(err, new(usageError)) {
			t.Fatal(err)
		}
		if ceMethods(*reqs) != "GET,PUT,GET,GET" {
			t.Fatal(ceMethods(*reqs))
		}
	})
	t.Run("task in an open thread keeps the error", func(t *testing.T) {
		_, done := prSeqServer(t, tkRoutes("OPEN", 1, html400))
		defer done()
		_, err := tkRun("resolve", "P/r", "9", "12")
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "resolved;") {
			t.Fatal(err)
		}
	})
}

func TestPrTaskJSON(t *testing.T) {
	_, done := prSeqServer(t, tkRoutes("OPEN", 1, seqResp{200, `{"id":12,"version":2,"state":"RESOLVED"}`}))
	defer done()
	out, err := tkRun("resolve", "P/r", "9", "12", "--json")
	if err != nil || !strings.Contains(out, `"state":"RESOLVED"`) {
		t.Fatalf("%q %v", out, err)
	}
}

func TestPrTaskHelp(t *testing.T) {
	const lead = "pr task reopen|resolve [PROJ/repo] ID TASK_ID"
	var err error
	out := capture(func() { err = run([]string{"pr", "task", "-h"}) })
	if err != nil || !strings.HasPrefix(out, lead) || strings.Count(out, "\n") != 1 {
		t.Fatalf("%q %v", out, err)
	}
	out = capture(func() { err = run([]string{"pr", "task", "resolve", "-h"}) })
	if err != nil && err != flag.ErrHelp {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, lead) || !strings.Contains(out, "(write)") || !strings.Contains(out, "--json") {
		t.Fatalf("%q", out)
	}
	err = run([]string{"pr", "task", "foo"})
	if err == nil || !strings.Contains(err.Error(), `unknown subcommand "foo" for pr task`) {
		t.Fatalf("%v", err)
	}
}
