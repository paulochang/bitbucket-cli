package main

import (
	"strings"
	"testing"
)

func isUsage(err error) bool {
	_, ok := err.(usageError)
	return ok
}

// cmpFake serves one commit and one change per list, both reported as truncated.
func cmpFake(t *testing.T) *fakeServer {
	return newFake(t, map[string]string{
		rb + "/compare/commits": `{"values":[{"id":"aaaaaaaaaaaaaaaa","authorTimestamp":0,"message":"m1","author":{"name":"x"}}],"isLastPage":false,"nextPageStart":1}`,
		rb + "/compare/changes": `{"values":[{"type":"ADD","path":{"toString":"n.txt"}}],"isLastPage":false,"nextPageStart":5}`,
		rb + "/compare/diff":    `{"diffs":[{"source":null,"destination":{"toString":"n.txt"},"hunks":[]}],"extra":{"keep":1}}`,
	})
}

func TestCompareDefaultModeHints(t *testing.T) {
	cmpFake(t)
	out, se, err := runBoth("compare", "P/r", "--from", "a", "--to", "b", "--limit", "1")
	if err != nil {
		t.Fatal(err)
	}
	if out != "HASH\tDATE\tAUTHOR\tMESSAGE\naaaaaaaaaaa\t\tx\tm1\n\nADD n.txt\n" || se != "(more: --commits --start 1)\n(more: --files --start 5)\n" {
		t.Fatalf("%q %q", out, se)
	}
	if strings.Contains(se, "(more: --start") {
		t.Fatalf("plain hint in default mode: %q", se)
	}
}

func TestCompareDefaultJSONHintsToStderr(t *testing.T) {
	cmpFake(t)
	out, errOut, err := runBoth("compare", "P/r", "--from", "a", "--to", "b", "--limit", "1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, `{"changes":[`) || !strings.Contains(out, `"commits":[`) || strings.Contains(out, "more:") {
		t.Fatalf("%q", out)
	}
	if errOut != "(more: --commits --start 1)\n(more: --files --start 5)\n" {
		t.Fatalf("%q", errOut)
	}
}

func TestCompareSingleListModes(t *testing.T) {
	f := cmpFake(t)
	out, se, err := runBoth("compare", "P/r", "--from", "a", "--to", "b", "--commits", "--limit", "1", "--start", "0")
	if err != nil || out != "HASH\tDATE\tAUTHOR\tMESSAGE\naaaaaaaaaaa\t\tx\tm1\n" || se != "(more: --start 1)\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	if f.saw("/compare/changes") {
		t.Error("--commits fetched changes")
	}
	out, se, err = runBoth("compare", "P/r", "--from", "a", "--to", "b", "--files", "--limit", "1", "--start", "3")
	if err != nil || out != "ADD n.txt\n" || se != "(more: --start 5)\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	if !f.saw("/compare/changes?from=b&limit=1&start=3&to=a") {
		t.Error("--start not sent for --files")
	}
	out, errOut, err := runBoth("compare", "P/r", "--from", "a", "--to", "b", "--files", "--limit", "1", "--json")
	if err != nil || !strings.HasPrefix(out, "[{") || strings.Contains(out, "more:") || errOut != "(more: --start 5)\n" {
		t.Fatalf("%q %q %v", out, errOut, err)
	}
	out, errOut, err = runBoth("compare", "P/r", "--from", "a", "--to", "b", "--commits", "--limit", "1", "--raw")
	if err != nil || !strings.HasPrefix(out, `[{"author"`) || errOut != "(more: --start 1)\n" {
		t.Fatalf("%q %q %v", out, errOut, err)
	}
}

func TestCompareModeUsageErrors(t *testing.T) {
	cmpFake(t)
	base := []string{"compare", "P/r", "--from", "a", "--to", "b"}
	for _, extra := range [][]string{
		{"--commits", "--files"}, {"--commits", "--stat"}, {"--files", "--diff"}, {"--stat", "--diff"},
	} {
		if _, _, err := runBoth(append(base, extra...)...); !isUsage(err) {
			t.Errorf("%v: want usage error, got %v", extra, err)
		}
	}
	_, _, err := runBoth(append(base, "--start", "5")...)
	if !isUsage(err) || !strings.Contains(err.Error(), "--start needs --commits or --files") {
		t.Fatalf("%v", err)
	}
}

func TestCommitViewJSONMoreHint(t *testing.T) {
	newFake(t, map[string]string{
		rb + "/commits/abcdef1":         `{"id":"abcdef1","parents":[{"id":"p1"}]}`,
		rb + "/commits/abcdef1/changes": `{"values":[{"type":"ADD","path":{"toString":"n.txt"}}],"isLastPage":false,"nextPageStart":1}`,
	})
	out, errOut, err := runBoth("commit", "view", "P/r", "abcdef1", "--limit", "1", "--json")
	if err != nil || !strings.Contains(out, `"changes":[`) || errOut != "(more: --start 1)\n" {
		t.Fatalf("%q %q %v", out, errOut, err)
	}
}

func TestDiffRawKeepsUnknownFields(t *testing.T) {
	cmpFake(t)
	out, _, err := runBoth("compare", "P/r", "--from", "a", "--to", "b", "--diff", "--raw")
	if err != nil || !strings.Contains(out, `"extra":{"keep":1}`) {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = runBoth("compare", "P/r", "--from", "a", "--to", "b", "--diff", "--json")
	if err != nil || strings.Contains(out, "extra") || !strings.Contains(out, `"diffs"`) {
		t.Fatalf("--json should stay narrow: %q %v", out, err)
	}
}

func TestCommitDiffRawUsesJSON(t *testing.T) {
	newFake(t, map[string]string{
		rb + "/commits/abcdef1":      `{"id":"abcdef1","parents":[{"id":"p1"}]}`,
		rb + "/commits/abcdef1/diff": `{"diffs":[],"extra":7}`,
	})
	out, _, err := runBoth("commit", "diff", "P/r", "abcdef1", "--raw")
	if err != nil || !strings.Contains(out, `"extra":7`) {
		t.Fatalf("%q %v", out, err)
	}
}

func TestSearchRawIsServerValues(t *testing.T) {
	newFake(t, map[string]string{
		"/rest/search/latest/search": `{"code":{"count":7,"isLastPage":false,"nextStart":2,"values":[{"file":"a/b.go","hitCount":1,"unknown":"u","repository":{"slug":"r","project":{"key":"P"}},"hitContexts":[[{"line":2,"text":"x <em>foo</em>"}]]}]}}`,
	})
	out, errOut, err := runBoth("search", "foo", "--raw")
	if err != nil {
		t.Fatal(err)
	}
	// HTML escaping is off, so <em> arrives literally, not as \u003cem\u003e
	for _, want := range []string{`"unknown":"u"`, `<em>foo</em>`, `"hitContexts"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %q", want, out)
		}
	}
	if !strings.HasPrefix(out, "[{") || errOut != "(more: --start 2)\n" {
		t.Fatalf("%q %q", out, errOut)
	}
	out, _, err = runBoth("search", "foo", "--json")
	if err != nil || !strings.Contains(out, `"results":[{"repo":"P/r","file":"a/b.go","hits":1,`) || strings.Contains(out, "unknown") {
		t.Fatalf("%q %v", out, err)
	}
}

const c2Diff = `{"diffs":[{"source":{"toString":"a.txt"},"destination":{"toString":"a.txt"},"binary":false,"hunks":[{"sourceLine":1,"sourceSpan":1,"destinationLine":1,"destinationSpan":2,"segments":[{"type":"REMOVED","lines":[{"line":"old"}]},{"type":"ADDED","lines":[{"line":"new"},{"line":"new2"}]}]}]}],"truncated":false}`

func c2Fake(t *testing.T) {
	t.Helper()
	newFake(t, map[string]string{
		"/rest/api/1.0/projects/P/repos/r/compare/diff": c2Diff,
	})
}

func TestCompareStatJSON(t *testing.T) {
	c2Fake(t)
	for _, flag := range []string{"--json", "--raw"} {
		out := runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--stat", flag)
		if strings.TrimSpace(out) != `[{"added":2,"deleted":1,"path":"a.txt"}]` {
			t.Errorf("%s: %s", flag, out)
		}
	}
	out := runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--stat")
	if !strings.Contains(out, "+2 -1 a.txt") || !strings.Contains(out, "1 files, +2 -1") {
		t.Errorf("%s", out)
	}
}

func TestCompareRejectsPathContextWithoutDiff(t *testing.T) {
	c2Fake(t)
	for _, extra := range [][]string{{"--path", "x"}, {"--context", "5"}} {
		for _, mode := range []string{"--stat", "--files", "--commits", ""} {
			args := append([]string{"compare", "P/r", "--from", "a", "--to", "b"}, extra...)
			if mode != "" {
				args = append(args, mode)
			}
			_, _, err := runBoth(args...)
			if err == nil || !strings.Contains(err.Error(), "--path and --context need --diff") {
				t.Errorf("%v: err = %v", args, err)
			}
		}
	}
}

func TestDiffJSONLean(t *testing.T) {
	c2Fake(t)
	out := strings.TrimSpace(runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--diff", "--json"))
	want := `{"diffs":[{"source":"a.txt","destination":"a.txt","hunks":[{"sourceLine":1,"sourceSpan":1,"destinationLine":1,"destinationSpan":2,"segments":[{"type":"REMOVED","lines":["old"]},{"type":"ADDED","lines":["new","new2"]}]}]}]}`
	if out != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
	raw := runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--diff", "--raw")
	if strings.TrimSpace(raw) != c2Diff {
		t.Errorf("raw changed: %s", raw)
	}
}

func TestDiffJSONKeepsBlankLinesAndEmptyList(t *testing.T) {
	newFake(t, map[string]string{
		"/rest/api/1.0/projects/P/repos/r/compare/diff": `{"diffs":[{"destination":{"toString":"a.txt"},"hunks":[{"sourceLine":1,"sourceSpan":3,"destinationLine":1,"destinationSpan":3,"segments":[{"type":"CONTEXT","lines":[{"line":"a"},{"line":""},{"line":"b"}]}]}]}]}`,
	})
	out := runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--diff", "--json")
	if !strings.Contains(out, `"lines":["a","","b"]`) {
		t.Errorf("blank line lost: %s", out)
	}
	newFake(t, map[string]string{"/rest/api/1.0/projects/P/repos/r/compare/diff": `{"diffs":[]}`})
	if out := strings.TrimSpace(runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--diff", "--json")); out != `{"diffs":[]}` {
		t.Errorf("empty diff: %s", out)
	}
}

func TestCompareJSONEmptyListsStayLists(t *testing.T) {
	empty := `{"values":[],"isLastPage":true}`
	newFake(t, map[string]string{
		"/rest/api/1.0/projects/P/repos/r/compare/commits": empty,
		"/rest/api/1.0/projects/P/repos/r/compare/changes": empty,
	})
	if out := strings.TrimSpace(runOut(t, "compare", "P/r", "--from", "a", "--to", "b", "--json")); out != `{"changes":[],"commits":[]}` {
		t.Errorf("%s", out)
	}
}

// compare/diff-stats-summary has the same inverted from/to as /compare (live, 10.2.9):
// bbs --from BASE --to TIP must send from=TIP&to=BASE.
func TestCompareShortstat(t *testing.T) {
	f := newFake(t, map[string]string{
		rb + "/compare/diff-stats-summary":          summaryBody,
		rb + "/compare/diff-stats-summary/dir/a.md": `{"filesChanged":1,"totalDeletions":5,"totalInsertions":10}`,
	})
	base := []string{"compare", "P/r", "--from", "main", "--to", "HEAD", "--shortstat"}
	out, se, err := runBoth(base...)
	if err != nil || out != "6 files, +72 -19\n" || se != "" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	if !f.saw("/compare/diff-stats-summary?from=HEAD&to=main") {
		t.Fatalf("from/to not swapped: %v", f.reqs)
	}
	out, _, err = runBoth(append(base, "--path", "dir/a.md")...)
	if err != nil || out != "1 files, +10 -5\n" || !f.saw("/compare/diff-stats-summary/dir/a.md?from=HEAD&to=main") {
		t.Fatalf("%q %v %v", out, err, f.reqs)
	}
	out, _, err = runBoth(append(base, "--json")...)
	if err != nil || out != `{"files":6,"added":72,"deleted":19}`+"\n" {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = runBoth(append(base, "--raw")...)
	if err != nil || out != summaryBody+"\n" {
		t.Fatalf("%q %v", out, err)
	}
	for _, extra := range [][]string{{"--commits"}, {"--files"}, {"--stat"}, {"--diff"}, {"--context", "1"}} {
		if _, _, err := runBoth(append(base, extra...)...); !isUsage(err) {
			t.Errorf("%v: want usage error, got %v", extra, err)
		}
	}
}

// A truncated compare diff makes the summed totals incomplete: the per-file lines stay as
// counted, the totals line comes from compare/diff-stats-summary (live shape, 10.2.9).
func TestCompareStatTruncatedTotals(t *testing.T) {
	trunc := `{"diffs":[` +
		`{"source":null,"destination":{"toString":"a"},"hunks":[{"segments":[{"type":"ADDED","lines":[{"line":"x"}]}]}]},` +
		`{"source":null,"destination":{"toString":"b"},"hunks":[{"segments":[{"type":"ADDED","lines":[{"line":"x"},{"line":"y"}]}]}]}],"truncated":true}`
	f := newFake(t, map[string]string{
		rb + "/compare/diff":               trunc,
		rb + "/compare/diff-stats-summary": `{"filesChanged":40,"totalDeletions":100,"totalInsertions":500}`,
	})
	out, se, err := runBoth("compare", "P/r", "--from", "main", "--to", "HEAD", "--stat")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "+1 -0 a\n+2 -0 b\n40 files, +500 -100\n") || strings.Contains(out, "2 files") {
		t.Fatalf("%q", out)
	}
	// status lines go to stderr: stdout carries records only
	if se != "(diff truncated by server: per-file counts incomplete, totals from the server)\n" || strings.Contains(out, "truncated") {
		t.Fatalf("note placement: %q %q", out, se)
	}
	if !f.saw("/compare/diff-stats-summary?from=HEAD&to=main") {
		t.Fatalf("summary query: %v", f.reqs)
	}
	// not truncated: no summary request, summed totals
	f2 := newFake(t, map[string]string{rb + "/compare/diff": c2Diff})
	out, _, err = runBoth("compare", "P/r", "--from", "a", "--to", "b", "--stat")
	if err != nil || out != "+2 -1 a.txt\n1 files, +2 -1\n" || f2.saw("diff-stats-summary") {
		t.Fatalf("%q %v %v", out, err, f2.reqs)
	}
	// the summary failing falls back to the summed totals and the old note
	newFake(t, map[string]string{rb + "/compare/diff": trunc})
	out, se, err = runBoth("compare", "P/r", "--from", "a", "--to", "b", "--stat")
	if err != nil || !strings.HasSuffix(out, "2 files, +3 -0\n") || se != "(diff truncated by server: counts incomplete)\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	// --diff: the note is on stderr too, in text mode; --json stays silent about it on stdout
	out, se, err = runBoth("compare", "P/r", "--from", "a", "--to", "b", "--diff")
	if err != nil || strings.Contains(out, "truncated") || se != "(diff truncated by server)\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
}
