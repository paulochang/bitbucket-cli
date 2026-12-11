package main

import (
	"strings"
	"testing"
)

func TestA2EmptyListsPrintArray(t *testing.T) {
	newFake(t, map[string]string{
		rb + "/files":  `{"values":[],"isLastPage":true}`,
		rb + "/browse": `{"children":{"values":[],"isLastPage":true}}`,
	})
	for _, args := range [][]string{
		{"file", "find", "P/r", "NOMATCH", "--json"},
		{"file", "ls", "P/r", "--json"},
		{"file", "ls", "P/r", "--raw"},
	} {
		out, _, err := runBoth(args...)
		if err != nil || strings.TrimSpace(out) != "[]" {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
}

func TestA2EmptyMapStaysObject(t *testing.T) {
	out := capture(func() { (&common{}).printGeneric(map[string]any{"a": ""}) })
	if strings.TrimSpace(out) != "{}" {
		t.Errorf("%q", out)
	}
	out = capture(func() { (&common{}).printGeneric([]any{"", nil}) })
	if strings.TrimSpace(out) != "[]" {
		t.Errorf("%q", out)
	}
}

func TestA2SearchJSON(t *testing.T) {
	newFake(t, map[string]string{
		"/rest/search/latest/search": `{"code":{"count":0,"isLastPage":true,"values":[]}}`,
	})
	out, _, err := runBoth("search", "foo", "--json")
	if err != nil || strings.TrimSpace(out) != `{"results":[],"total":0}` {
		t.Fatalf("%q %v", out, err)
	}
	newFake(t, map[string]string{
		"/rest/search/latest/search": `{"code":{"count":9,"isLastPage":false,"nextStart":3,"values":[{"file":"a.go","hitCount":3,"repository":{"slug":"r","project":{"key":"P"}},` +
			`"hitContexts":[[{"line":105,"text":"<em>c</em>"},{"line":23,"text":"<em>b</em>"},{"line":9,"text":"<em>a</em>"}]]}]}}`,
	})
	out, errOut, err := runBoth("search", "foo", "--json")
	if err != nil {
		t.Fatal(err)
	}
	want := `"lines":[{"line":9,"text":"a"},{"line":23,"text":"b"},{"line":105,"text":"c"}]`
	if !strings.Contains(out, want) || strings.Contains(out, `"next"`) {
		t.Errorf("stdout %q", out)
	}
	if errOut != "(more: --start 3)\n" {
		t.Errorf("stderr %q", errOut)
	}
}

func TestA2RawAddsNothing(t *testing.T) {
	newFake(t, map[string]string{rb: `{"slug":"r","project":{"key":"P"},"name":"r"}`})
	out, _, err := runBoth("repo", "view", "P/r", "--raw")
	if err != nil || strings.Contains(out, "defaultBranch") {
		t.Errorf("repo view --raw: %q %v", out, err)
	}
	out, _, err = runBoth("repo", "view", "P/r", "--json")
	if err != nil || strings.Contains(out, `"defaultBranch":""`) {
		t.Errorf("repo view --json: %q %v", out, err)
	}
	out, _, err = runBoth("serverinfo", "--raw")
	if err != nil || strings.Contains(out, "baseUrl") {
		t.Errorf("serverinfo --raw: %q %v", out, err)
	}
	out, _, err = runBoth("serverinfo", "--json")
	if err != nil || !strings.Contains(out, "baseUrl") {
		t.Errorf("serverinfo --json: %q %v", out, err)
	}
}

const a2FileBrowse = `{"lines":[{"text":"x"}],"size":1,"isLastPage":false}`

func TestA2FileLsOnFile(t *testing.T) {
	f := newFake(t, map[string]string{rb + "/browse/pom.xml": a2FileBrowse})
	out, _, err := runBoth("file", "ls", "P/r", "pom.xml", "--json")
	if err != nil || strings.TrimSpace(out) != `[{"name":"pom.xml","type":"FILE"}]` {
		t.Errorf("json: %q %v", out, err)
	}
	out, _, err = runBoth("file", "ls", "P/r", "pom.xml", "--raw")
	if err != nil || !strings.HasPrefix(out, `{"isLastPage":false,"lines":[`) {
		t.Errorf("raw: %q %v", out, err)
	}
	out, _, err = runBoth("file", "ls", "P/r", "pom.xml")
	if err != nil || out != "pom.xml\n" {
		t.Errorf("text: %q %v", out, err)
	}
	if !f.saw("limit=1") {
		t.Errorf("first request should probe with limit=1: %v", f.reqs)
	}
}

func TestA2ListFilesNoAdvance(t *testing.T) {
	newFake(t, map[string]string{rb + "/files": `{"values":["a","b"],"isLastPage":false,"nextPageStart":0}`})
	for _, args := range [][]string{{"file", "find", "P/r", "*"}, {"file", "ls", "P/r", "-r"}} {
		_, _, err := runBoth(args...)
		if err == nil || !strings.Contains(err.Error(), "did not advance paging") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
}

func TestA2CatLinesPastEOF(t *testing.T) {
	newFake(t, map[string]string{rb + "/raw/F.java": "a\nb\nc\n"})
	out, errOut, err := runBoth("file", "cat", "P/r", "F.java", "--lines", "5:9")
	if err != nil || out != "(file has 3 lines)\n" || errOut != "" {
		t.Errorf("text: %q %q %v", out, errOut, err)
	}
	out, errOut, err = runBoth("file", "cat", "P/r", "F.java", "--lines", "5:9", "--json")
	if err != nil || !strings.Contains(out, `"content":""`) || strings.Contains(out, "(file has") || errOut != "(file has 3 lines)\n" {
		t.Errorf("json: %q %q %v", out, errOut, err)
	}
	out, _, _ = runBoth("file", "cat", "P/r", "F.java", "--lines", "2:3")
	if out != "b\nc\n" {
		t.Errorf("in range: %q", out)
	}
}

func TestA2LimitHelp(t *testing.T) {
	for cmd, want := range map[string]string{"file find": "default 200", "file ls": "with --recursive default 1000"} {
		out, _, _ := runBoth(append(strings.Fields(cmd), "-h")...)
		if !strings.Contains(out, want) {
			t.Errorf("%s -h = %q, want %q", cmd, out, want)
		}
	}
}
