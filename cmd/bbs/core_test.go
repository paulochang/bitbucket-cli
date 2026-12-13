package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Shapes recorded on the playground (~alice.example/bbs-playground, 10.2.9, admin token); the
// project-level answer is the same page, verified for reads only (ACME, empty).
const (
	dtRepo    = "/rest/default-tasks/latest/projects/P/repos/r/tasks"
	dtProject = "/rest/default-tasks/latest/projects/P/tasks"
	dtPage    = `{"values":[` +
		`{"id":3,"description":"Update the changelog\nand the docs","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"refs/heads/main","displayId":"main","type":{"id":"BRANCH"}},"scope":{"type":"REPOSITORY","resourceId":4}},` +
		`{"id":4,"description":"Check the release notes","sourceMatcher":{"id":"feature/*","type":{"id":"PATTERN"}},"targetMatcher":{"id":"production","displayId":"Production","type":{"id":"MODEL_BRANCH"}}}],"isLastPage":true}`
)

func TestRepoDefaultTasks(t *testing.T) {
	want := "ID\tSOURCE\tTARGET\tDESCRIPTION\n" +
		"3\tany\tbranch:main\tUpdate the changelog and the docs\n" +
		"4\tpattern:feature/*\tmodel:production\tCheck the release notes\n"
	f := newFake(t, map[string]string{dtRepo: dtPage, dtProject: dtPage})
	if out := runOut(t, "repo", "default-tasks", "P/r"); out != want {
		t.Fatalf("%q", out)
	}
	if out := runOut(t, "repo", "default-tasks", "--project", "P"); out != want {
		t.Fatalf("project: %q", out)
	}
	if !f.saw("GET "+dtProject) || !f.saw("GET "+dtRepo) {
		t.Errorf("%v", f.reqs)
	}
	if out := runOut(t, "repo", "default-tasks", "P/r", "--json"); !strings.HasPrefix(out, "[") || !strings.Contains(out, `"description":"Update the changelog\nand the docs"`) {
		t.Fatalf("json: %q", out)
	}
	for _, args := range [][]string{
		{"repo", "default-tasks", "--project", "~alice.example"},
		{"repo", "default-tasks", "P/r", "--project", "P"},
		{"repo", "default-tasks", "P/r", "extra"},
	} {
		if _, _, err := runBoth(args...); !errors.As(err, new(usageError)) {
			t.Errorf("%v: err %v, want a usage error", args, err)
		}
	}
	newFake(t, map[string]string{dtRepo: `{"values":[],"isLastPage":true}`})
	if out, se, err := runBoth("repo", "default-tasks", "P/r"); err != nil || out != "" || se != "no results\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	if out, se, _ := runBoth("repo", "default-tasks", "P/r", "--json"); out != "[]\n" || se != "" {
		t.Fatalf("%q %q", out, se)
	}
}

// Shapes recorded on the playground (admin token): POST needs description, sourceMatcher and
// targetMatcher and answers the task with its id; a partial PUT is a 400, a full PUT works;
// DELETE answers an empty body, also for a missing id. Project level was not written (reads only).
func TestRepoDefaultTaskWrites(t *testing.T) {
	one := `{"id":3,"description":"Update the changelog","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","displayId":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF","name":"Any"}},` +
		`"targetMatcher":{"id":"refs/heads/main","displayId":"main","type":{"id":"BRANCH"}},"scope":{"type":"REPOSITORY","resourceId":4}}`
	list := `{"values":[` + one + `],"isLastPage":true}`
	cases := []struct {
		name   string
		args   []string
		routes map[string][]seqResp
		out    string
		errOut string
		writes []string // "METHOD path body" of every non-GET request, in order
		usage  bool
		fail   string // error text expected
	}{
		{"add defaults to any", []string{"add", "P/r", "--description", "Do it", "--apply"},
			map[string][]seqResp{"POST " + dtRepo: {{200, `{"id":5}`}}},
			"added default task #5\n", "",
			[]string{`POST ` + dtRepo + ` {"description":"Do it","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}}}`}, false, ""},
		{"add matchers", []string{"add", "P/r", "--description", "Do it", "--source", "pattern:feature/*", "--target", "branch:main", "--apply"},
			map[string][]seqResp{"POST " + dtRepo: {{200, `{"id":6}`}}},
			"added default task #6\n", "",
			[]string{`POST ` + dtRepo + ` {"description":"Do it","sourceMatcher":{"id":"feature/*","type":{"id":"PATTERN"}},"targetMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}}}`}, false, ""},
		{"add project", []string{"add", "--project", "P", "--description", "Do it", "--apply"},
			map[string][]seqResp{"POST " + dtProject: {{200, `{"id":7}`}}},
			"added default task #7\n", "",
			[]string{`POST ` + dtProject + ` {"description":"Do it","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}}}`}, false, ""},
		{"add dry run", []string{"add", "P/r", "--description", "Do it", "--target", "branch:main"},
			nil, "would add default task Do it (any -> branch:main) (add --apply)\n", "", nil, false, ""},
		{"add no description", []string{"add", "P/r", "--apply"}, nil, "", "", nil, true, ""},
		{"add bad matcher", []string{"add", "P/r", "--description", "d", "--source", "main", "--apply"}, nil, "", "", nil, true, ""},
		{"add personal project", []string{"add", "--project", "~alice.example", "--description", "d", "--apply"}, nil, "", "", nil, true, ""},
		{"edit description", []string{"edit", "P/r", "3", "--description", "New text", "--apply"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}, "PUT " + dtRepo + "/3": {{200, one}}},
			"edited default task #3\n", "",
			[]string{`PUT ` + dtRepo + `/3 {"description":"New text","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}}}`}, false, ""},
		{"edit target", []string{"edit", "P/r", "3", "--target", "model:production", "--apply"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}, "PUT " + dtRepo + "/3": {{200, one}}},
			"edited default task #3\n", "",
			[]string{`PUT ` + dtRepo + `/3 {"description":"Update the changelog","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"production","type":{"id":"MODEL_BRANCH"}}}`}, false, ""},
		{"edit project", []string{"edit", "--project", "P", "3", "--description", "New", "--apply"},
			map[string][]seqResp{"GET " + dtProject: {{200, list}}, "PUT " + dtProject + "/3": {{200, one}}},
			"edited default task #3\n", "",
			[]string{`PUT ` + dtProject + `/3 {"description":"New","sourceMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}},"targetMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}}}`}, false, ""},
		{"edit unchanged", []string{"edit", "P/r", "3", "--description", "Update the changelog", "--target", "branch:main", "--apply"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}},
			"", "nothing to do: default task #3 unchanged\n", nil, false, ""},
		{"edit dry run", []string{"edit", "P/r", "3", "--source", "any", "--target", "any"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}},
			"would edit default task #3: target (add --apply)\n", "", nil, false, ""},
		{"edit unknown id", []string{"edit", "P/r", "99", "--description", "x", "--apply"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}}, "", "", nil, false, "no default task #99"},
		{"edit nothing given", []string{"edit", "P/r", "3", "--apply"}, nil, "", "", nil, true, ""},
		{"edit bad id", []string{"edit", "P/r", "x", "--description", "d", "--apply"}, nil, "", "", nil, true, ""},
		{"delete", []string{"delete", "P/r", "3", "--apply"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}, "DELETE " + dtRepo + "/3": {{200, ""}}},
			"deleted default task #3\n", "", []string{"DELETE " + dtRepo + "/3 "}, false, ""},
		{"delete several, one unknown", []string{"delete", "P/r", "99", "3", "--apply"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}, "DELETE " + dtRepo + "/3": {{200, ""}}},
			"deleted default task #3\n", "nothing to do: no default task #99\n", []string{"DELETE " + dtRepo + "/3 "}, false, ""},
		{"delete project", []string{"delete", "--project", "P", "3", "--apply"},
			map[string][]seqResp{"GET " + dtProject: {{200, list}}, "DELETE " + dtProject + "/3": {{200, ""}}},
			"deleted default task #3\n", "", []string{"DELETE " + dtProject + "/3 "}, false, ""},
		{"delete dry run", []string{"delete", "P/r", "3"},
			map[string][]seqResp{"GET " + dtRepo: {{200, list}}},
			"would delete default task #3 (add --apply)\n", "", nil, false, ""},
		{"delete no id", []string{"delete", "P/r", "--apply"}, nil, "", "", nil, true, ""},
		{"delete bad id", []string{"delete", "P/r", "x", "--apply"}, nil, "", "", nil, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, tc.routes)
			defer done()
			out, errOut, err := runBoth(append([]string{"repo", "default-tasks"}, tc.args...)...)
			if tc.usage {
				if !errors.As(err, new(usageError)) || len(*reqs) != 0 {
					t.Fatalf("err %v, %d requests", err, len(*reqs))
				}
				return
			}
			if tc.fail != "" {
				if err == nil || !strings.Contains(err.Error(), tc.fail) {
					t.Fatalf("err %v, want %q", err, tc.fail)
				}
				return
			}
			if err != nil || out != tc.out || errOut != tc.errOut {
				t.Fatalf("out %q err %q (%v)\nwant %q %q", out, errOut, err, tc.out, tc.errOut)
			}
			var writes []string
			for _, r := range *reqs {
				if r.method != "GET" {
					writes = append(writes, r.method+" "+r.path+" "+r.body)
				}
			}
			if len(writes) != len(tc.writes) {
				t.Fatalf("writes %q, want %q", writes, tc.writes)
			}
			for i, w := range tc.writes {
				if !jsonLineEqual(writes[i], w) {
					t.Errorf("write %d: %s\nwant %s", i, writes[i], w)
				}
			}
		})
	}
}

// jsonLineEqual compares "METHOD path JSON" lines, the JSON structurally.
func jsonLineEqual(a, b string) bool {
	ah, aj, _ := strings.Cut(strings.TrimSuffix(a, " "), "{")
	bh, bj, _ := strings.Cut(strings.TrimSuffix(b, " "), "{")
	if ah != bh {
		return false
	}
	if aj == "" || bj == "" {
		return aj == bj
	}
	var x, y any
	return json.Unmarshal([]byte("{"+aj), &x) == nil && json.Unmarshal([]byte("{"+bj), &y) == nil && reflect.DeepEqual(x, y)
}

// Shape recorded on the playground (enabled for any branch, 2 concurrent items): a list of
// {id, enabled, maxConcurrentItems, branchMatcher}. Whether it is a page, a bare array or one
// bare object was not recorded, so the three are read.
func TestRepoMergeQueue(t *testing.T) {
	const path = "/rest/merge-queue/latest/projects/P/repos/r/settings"
	row := `{"id":1,"enabled":true,"maxConcurrentItems":2,"branchMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}}}`
	row2 := `{"id":2,"enabled":false,"maxConcurrentItems":5,"branchMatcher":{"id":"refs/heads/main","displayId":"main","type":{"id":"BRANCH"}}}`
	want := "ID\tBRANCH\tENABLED\tMAX\n1\tany\ttrue\t2\n2\tbranch:main\tfalse\t5\n"
	for name, body := range map[string]string{
		"page":   `{"values":[` + row + `,` + row2 + `],"isLastPage":true}`,
		"array":  `[` + row + `,` + row2 + `]`,
		"object": row,
	} {
		t.Run(name, func(t *testing.T) {
			newFake(t, map[string]string{path: body})
			out, se, err := runBoth("repo", "merge-queue", "P/r")
			w := want
			if name == "object" {
				w = "ID\tBRANCH\tENABLED\tMAX\n1\tany\ttrue\t2\n"
			}
			if err != nil || out != w || se != "" {
				t.Fatalf("%q %q %v\nwant %q", out, se, err, w)
			}
			if j := runOut(t, "repo", "merge-queue", "P/r", "--json"); !strings.HasPrefix(j, "[") || !strings.Contains(j, `"maxConcurrentItems":2`) {
				t.Fatalf("json %q", j)
			}
		})
	}
	for name, body := range map[string]string{"empty page": `{"values":[],"isLastPage":true}`, "empty array": `[]`} {
		t.Run(name, func(t *testing.T) {
			newFake(t, map[string]string{path: body})
			if out, se, err := runBoth("repo", "merge-queue", "P/r"); err != nil || out != "" || se != "no results\n" {
				t.Fatalf("%q %q %v", out, se, err)
			}
			if out, se, _ := runBoth("repo", "merge-queue", "P/r", "--json"); out != "[]\n" || se != "" {
				t.Fatalf("%q %q", out, se)
			}
		})
	}
	if _, _, err := runBoth("repo", "merge-queue", "P/r", "extra"); !errors.As(err, new(usageError)) {
		t.Errorf("extra argument: %v", err)
	}
}
