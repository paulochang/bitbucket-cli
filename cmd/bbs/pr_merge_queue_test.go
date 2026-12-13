package main

import (
	"strings"
	"testing"
)

// Shapes observed on the playground (~alice.example/bbs-playground, 10.2.9) with the merge queue on.
const (
	mqMerge   = prPath + "/9/merge"
	mqQueued  = `{"id":9,"version":5,"state":"OPEN","properties":{"isQueued":true}}`
	mqMerged  = `{"id":9,"version":5,"state":"MERGED"}`
	mqNoBody  = `<html><body>409 Unknown Reason</body></html>`
	mqNoBody1 = `<html><body>401 Unknown Reason</body></html>`
)

func mqRoutes(post seqResp, mergeInfo string) map[string][]seqResp {
	r := map[string][]seqResp{
		"GET " + prPath + "/9": {{200, wmPR("9", "OPEN")}},
		"POST " + mqMerge:      {post},
	}
	if mergeInfo != "" {
		r["GET "+mqMerge] = []seqResp{{200, mergeInfo}}
	}
	return r
}

func TestPrMergeQueued(t *testing.T) {
	cases := []struct {
		name string
		args []string
		post seqResp
		out  string
	}{
		{"queued", nil, seqResp{200, mqQueued}, "queued #9 (merge queue)\n"},
		{"merged", nil, seqResp{200, mqMerged}, "merged #9\n"},
		{"queued json", []string{"--json"}, seqResp{200, mqQueued}, `{"id":9,"properties":{"isQueued":true},"state":"OPEN","version":5}` + "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, done := prSeqServer(t, mqRoutes(tc.post, ""))
			defer done()
			args := append([]string{"merge", "P/r", "9", "--apply"}, tc.args...)
			if out := runOut(t, "pr", args...); out != tc.out {
				t.Fatalf("%q want %q", out, tc.out)
			}
		})
	}
}

// Prevents: "merged #N" for a 200 that left the PR OPEN without isQueued, or with no state.
func TestPrMergeNotMerged(t *testing.T) {
	for name, body := range map[string]string{
		"open":      `{"id":9,"state":"OPEN"}`,
		"open json": `{"id":9,"state":"OPEN","properties":{"isQueued":false}}`,
		"no state":  `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, done := prSeqServer(t, mqRoutes(seqResp{200, body}, ""))
			defer done()
			out, _, err := runBoth("pr", "merge", "P/r", "9", "--apply")
			want := "#9 is not merged: the server answered OPEN"
			if name == "no state" {
				want = "#9 is not merged: the server answered no state"
			}
			if err == nil || err.Error() != want || strings.Contains(out, "merged #9") {
				t.Fatalf("out %q err %v", out, err)
			}
		})
	}
}

func TestPrMergeBypassQueue(t *testing.T) {
	t.Run("body and dry run", func(t *testing.T) {
		reqs, done := prSeqServer(t, mqRoutes(seqResp{200, mqMerged}, ""))
		defer done()
		out := runOut(t, "pr", "merge", "P/r", "9", "--bypass-queue", "--strategy", "squash")
		if out != "would merge #9 into main (squash), bypassing the merge queue (add --apply)\n" || find(*reqs, "POST", mqMerge) != nil {
			t.Fatalf("%q", out)
		}
		if out := runOut(t, "pr", "merge", "P/r", "9", "--bypass-queue", "--apply"); out != "merged #9\n" {
			t.Fatalf("%q", out)
		}
		b := prBody(t, find(*reqs, "POST", mqMerge))
		if b["bypassMergeQueue"] != true {
			t.Fatal(b)
		}
	})
	t.Run("not sent by default", func(t *testing.T) {
		reqs, done := prSeqServer(t, mqRoutes(seqResp{200, mqMerged}, ""))
		defer done()
		runOut(t, "pr", "merge", "P/r", "9", "--apply")
		if _, ok := prBody(t, find(*reqs, "POST", mqMerge))["bypassMergeQueue"]; ok {
			t.Fatal("bypassMergeQueue sent without the flag")
		}
	})
	errCases := []struct {
		name      string
		args      []string
		post      seqResp
		mergeInfo string
		want      string
	}{
		{"401 needs admin", []string{"--bypass-queue"}, seqResp{401, mqNoBody1}, "",
			"forbidden: bypassing the merge queue needs repo admin"},
		{"401 without the flag", nil, seqResp{401, mqNoBody1}, "",
			"bitbucket: HTTP 401: forbidden: the token for alice.example lacks permission for this (repo admin?)"},
		{"409 conflicted", nil, seqResp{409, mqNoBody}, `{"canMerge":false,"conflicted":true,"vetoes":[]}`,
			"#9 conflicts with main or with a PR ahead of it in the merge queue"},
		{"409 vetoes under bypass", []string{"--bypass-queue"}, seqResp{409, mqNoBody},
			`{"canMerge":false,"conflicted":false,"vetoes":[{"summaryMessage":"Successful build of bbs-ci for the latest commit is required before this pull request can be merged."}]}`,
			"can't merge #9: Successful build of bbs-ci for the latest commit is required before this pull request can be merged."},
		{"409 unexplained", nil, seqResp{409, mqNoBody}, `{"canMerge":true,"conflicted":false,"vetoes":[]}`,
			"bitbucket: HTTP 409: Conflict"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, done := prSeqServer(t, mqRoutes(tc.post, tc.mergeInfo))
			defer done()
			_, _, err := runBoth(append([]string{"pr", "merge", "P/r", "9", "--apply"}, tc.args...)...)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("%v\nwant %q", err, tc.want)
			}
		})
	}
}

// Shapes from the playground: MERGE_QUEUE_ADDED has no extra fields, MERGE_QUEUE_EJECTED has
// reason and detailsUrl, MERGED carries mergeQueueDurationMs (null after a bypass).
func TestPrCommentsAllMergeQueue(t *testing.T) {
	acts := `{"isLastPage":true,"values":[
	{"action":"MERGED","createdDate":1781280770000,"user":{"name":"al"},"mergeQueueDurationMs":31651},
	{"action":"MERGE_QUEUE_ADDED","createdDate":1781280769000,"user":{"name":"al"}},
	{"action":"MERGE_QUEUE_EJECTED","createdDate":1781280768500,"user":{"name":"bitbucket.system-user"},"reason":"One or more required builds have failed: bbs-ci.","detailsUrl":"https://x/builds"},
	{"action":"MERGE_QUEUE_ADDED","createdDate":1781280768000,"user":{"name":"al"}}
	]}`
	_, done := prSeqServer(t, map[string][]seqResp{"GET " + prPath + "/9/activities": {{200, acts}}})
	defer done()
	out := runOut(t, "pr", "comments", "P/r", "9", "--all")
	for _, w := range []string{
		"- 2026-06-12 MERGE_QUEUE_ADDED al\n",
		"- 2026-06-12 MERGE_QUEUE_EJECTED bitbucket.system-user: One or more required builds have failed: bbs-ci.\n",
		"- 2026-06-12 MERGED al (queued 32s)\n",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("lacks %q in %q", w, out)
		}
	}
	if strings.Contains(out, "detailsUrl") || strings.Contains(out, "https://x") {
		t.Errorf("%q", out)
	}
}

func TestPrQueueDuration(t *testing.T) {
	for ms, want := range map[float64]string{150: "150ms", 999: "999ms", 1000: "1s", 31651: "32s", 130000: "2m10s"} {
		if got := prQueueDuration(ms); got != want {
			t.Errorf("%v: %q want %q", ms, got, want)
		}
	}
}
