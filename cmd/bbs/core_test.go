package main

import (
	"errors"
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
