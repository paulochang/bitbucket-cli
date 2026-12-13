package main

import (
	"strings"
	"testing"
)

func TestPrViewHead(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	pr := `{"id":9,"title":"Ti","state":"MERGED","fromRef":{"displayId":"f","latestCommit":"` + sha + `"},"toRef":{"displayId":"main"}}`
	nohead := `{"id":10,"title":"Ti","state":"MERGED","fromRef":{"displayId":"f"},"toRef":{"displayId":"main"}}`
	_, done := prServer(t, map[string]string{"GET " + prPath + "/9": pr, "GET " + prPath + "/10": nohead})
	defer done()
	out := capture(func() {
		if err := prView([]string{"P/r", "9"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "from: f\nhead: 0123456789a\nto: main\n") {
		t.Fatalf("%q", out)
	}
	out = capture(func() {
		if err := prView([]string{"P/r", "10"}); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(out, "head:") || !strings.Contains(out, "from: f\nto: main\n") {
		t.Fatalf("%q", out)
	}
}

// withProperties=true adds properties{mergeResult, commentCount, openTaskCount, resolvedTaskCount, isQueued}
// to the single-PR GET (measured live on 10.2.9; without it `properties` is absent).
func TestPrViewProperties(t *testing.T) {
	pr := func(props string) string {
		return `{"id":9,"title":"Ti","state":"OPEN","fromRef":{"displayId":"f"},"toRef":{"displayId":"main"}` + props + `}`
	}
	props := func(queued string) string {
		return `,"properties":{"mergeResult":{"outcome":"CLEAN","current":true},"commentCount":4,"openTaskCount":1,"resolvedTaskCount":2,"isQueued":` + queued + `}`
	}
	merge := `{"canMerge":true,"conflicted":false,"vetoes":[]}`
	cases := []struct{ name, body, want, not string }{
		{"counts", pr(props("false")), "reviewers", "queued:"},
		{"queued", pr(props("true")), "queued: yes\nmerge: ok\n", ""},
		{"no properties", pr(""), "merge: ok\n", "comments:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, map[string][]seqResp{
				"GET " + prPath + "/9":       {{body: tc.body}},
				"GET " + prPath + "/9/merge": {{body: merge}},
			})
			defer done()
			out, se, err := runBoth("pr", "view", "P/r", "9")
			if err != nil || se != "" {
				t.Fatalf("%q %q %v", out, se, err)
			}
			if r := find(*reqs, "GET", prPath+"/9"); r == nil || r.query != "withProperties=true" {
				t.Fatalf("query: %v", *reqs)
			}
			if tc.name == "counts" {
				if !strings.Contains(out, "to: main\ncomments: 4\ntasks: 1 open, 2 resolved\nmerge: ok\n") {
					t.Fatalf("%q", out)
				}
			} else if !strings.Contains(out, tc.want) {
				t.Fatalf("%q", out)
			}
			if tc.not != "" && strings.Contains(out, tc.not) {
				t.Fatalf("%q", out)
			}
		})
	}
}
