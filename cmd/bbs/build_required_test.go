package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRefMatcherArg(t *testing.T) {
	cases := []struct {
		in   string
		want map[string]any
		str  string // refMatcherString of the built matcher
		bad  bool
	}{
		{"branch:main", map[string]any{"id": "refs/heads/main", "type": map[string]any{"id": "BRANCH"}}, "branch:main", false},
		{"branch:refs/heads/feature/x", map[string]any{"id": "refs/heads/feature/x", "type": map[string]any{"id": "BRANCH"}}, "branch:feature/x", false},
		{"pattern:release/*", map[string]any{"id": "release/*", "type": map[string]any{"id": "PATTERN"}}, "pattern:release/*", false},
		{"model:Production", map[string]any{"id": "production", "type": map[string]any{"id": "MODEL_BRANCH"}}, "model:production", false},
		{"any", map[string]any{"id": "ANY_REF_MATCHER_ID", "type": map[string]any{"id": "ANY_REF"}}, "any", false},
		{"", nil, "", true},
		{"main", nil, "", true},
		{"branch:", nil, "", true},
		{"pattern:", nil, "", true},
		{"model:", nil, "", true},
		{"tag:v1", nil, "", true},
		{"any:x", nil, "", true},
	}
	for _, tc := range cases {
		got, err := refMatcherArg("--ref", tc.in)
		var ue usageError
		if tc.bad {
			if !errors.As(err, &ue) || !strings.Contains(err.Error(), "--ref") {
				t.Errorf("%q: err %v, want a usage error naming --ref", tc.in, err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tc.want) || refMatcherString(got) != tc.str {
			t.Errorf("%q: %v %v (%q), want %v (%q)", tc.in, got, err, refMatcherString(got), tc.want, tc.str)
		}
	}
}

// Shapes recorded on the playground (~alice.example/bbs-playground, admin token): POST answers the
// condition with its id; a partial PUT is a 400 and a full PUT replaces everything; DELETE answers
// an empty body, also for an id that is gone (so the command reads first).
const (
	brCond  = "/rest/required-builds/latest/projects/P/repos/r/condition"
	brConds = brCond + "s"
	brOne   = `{"id":7,"buildParentKeys":["bbs-ci"],"refMatcher":{"id":"refs/heads/main","displayId":"main","type":{"id":"BRANCH","name":"Branch"}},` +
		`"exemptRefMatcher":{"id":"refs/heads/hotfix","displayId":"refs/heads/hotfix","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":false}`
	brList = `{"values":[` + brOne + `],"isLastPage":true}`
)

func TestBuildRequiredWrites(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		routes map[string][]seqResp
		out    string
		errOut string
		method string // the one write that must have been sent ("" = none)
		path   string
		body   string // JSON, compared structurally
		usage  bool
	}{
		{"add defaults", []string{"add", "P/r", "--key", "bbs-ci", "--ref", "branch:main", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":12}`}}},
			"added required build #12\n", "", "POST", brCond,
			`{"buildParentKeys":["bbs-ci"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}}}`, false},
		{"add all options", []string{"add", "P/r", "--key", "a", "--key", "b", "--ref", "pattern:release/*", "--exempt", "model:production", "--pr=false", "--queue=true", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":13}`}}},
			"added required build #13\n", "", "POST", brCond,
			`{"buildParentKeys":["a","b"],"refMatcher":{"id":"release/*","type":{"id":"PATTERN"}},"exemptRefMatcher":{"id":"production","type":{"id":"MODEL_BRANCH"}},"requiredForPullRequest":false,"requiredForMergeQueue":true}`, false},
		{"add any", []string{"add", "P/r", "--key", "a", "--ref", "any", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":14}`}}},
			"added required build #14\n", "", "POST", brCond,
			`{"buildParentKeys":["a"],"refMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}}}`, false},
		{"add dry run", []string{"add", "P/r", "--key", "bbs-ci", "--ref", "branch:main"},
			nil, "would add required build bbs-ci on branch:main (add --apply)\n", "", "", "", "", false},
		{"add json", []string{"add", "P/r", "--key", "a", "--ref", "any", "--apply", "--json"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":14,"buildParentKeys":["a"]}`}}},
			`{"buildParentKeys":["a"],"id":14}` + "\n", "", "POST", brCond,
			`{"buildParentKeys":["a"],"refMatcher":{"id":"ANY_REF_MATCHER_ID","type":{"id":"ANY_REF"}}}`, false},
		{"add no key", []string{"add", "P/r", "--ref", "any", "--apply"}, nil, "", "", "", "", "", true},
		{"add empty key", []string{"add", "P/r", "--key", "", "--ref", "any", "--apply"}, nil, "", "", "", "", "", true},
		{"add no ref", []string{"add", "P/r", "--key", "a", "--apply"}, nil, "", "", "", "", "", true},
		{"add bad ref", []string{"add", "P/r", "--key", "a", "--ref", "main", "--apply"}, nil, "", "", "", "", "", true},
		{"add bad pr", []string{"add", "P/r", "--key", "a", "--ref", "any", "--pr=maybe", "--apply"}, nil, "", "", "", "", "", true},
		{"add pr false", []string{"add", "P/r", "--key", "a", "--ref", "branch:main", "--pr=false", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":15}`}}},
			"added required build #15\n", "", "POST", brCond,
			`{"buildParentKeys":["a"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"requiredForPullRequest":false}`, false},
		{"add queue false", []string{"add", "P/r", "--key", "a", "--ref", "branch:main", "--queue=false", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":15}`}}},
			"added required build #15\n", "", "POST", brCond,
			`{"buildParentKeys":["a"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"requiredForMergeQueue":false}`, false},
		{"add bare pr before a positional", []string{"add", "--key", "a", "--ref", "branch:main", "--pr", "P/r", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":15}`}}},
			"added required build #15\n", "", "POST", brCond,
			`{"buildParentKeys":["a"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"requiredForPullRequest":true}`, false},
		{"add pr true queue false", []string{"add", "P/r", "--key", "a", "--ref", "branch:main", "--pr=true", "--queue=false", "--apply"},
			map[string][]seqResp{"POST " + brCond: {{200, `{"id":15}`}}},
			"added required build #15\n", "", "POST", brCond,
			`{"buildParentKeys":["a"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":false}`, false},
		{"add dry run shows sent fields", []string{"add", "P/r", "--key", "a", "--ref", "any", "--queue=false"},
			nil, "would add required build a on any, queue=false (add --apply)\n", "", "", "", "", false},
		{"add neither pr nor queue", []string{"add", "P/r", "--key", "a", "--ref", "any", "--pr=false", "--queue=false", "--apply"}, nil, "", "", "", "", "", true},
		{"edit neither pr nor queue given", []string{"edit", "P/r", "7", "--pr=false", "--queue=false", "--apply"}, nil, "", "", "", "", "", true},
		{"add old yes is rejected", []string{"add", "P/r", "--key", "a", "--ref", "any", "--pr=yes", "--apply"}, nil, "", "", "", "", "", true},
		{"edit bare queue", []string{"edit", "P/r", "7", "--queue", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "PUT " + brCond + "/7": {{200, brOne}}},
			"edited required build #7\n", "", "PUT", brCond + "/7",
			`{"buildParentKeys":["bbs-ci"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"exemptRefMatcher":{"id":"refs/heads/hotfix","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":true}`, false},
		{"edit ref and queue", []string{"edit", "P/r", "7", "--ref", "pattern:release/*", "--queue=true", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "PUT " + brCond + "/7": {{200, brOne}}},
			"edited required build #7\n", "", "PUT", brCond + "/7",
			// the exempt matcher is sent back: a full PUT drops an omitted one
			`{"buildParentKeys":["bbs-ci"],"refMatcher":{"id":"release/*","type":{"id":"PATTERN"}},"exemptRefMatcher":{"id":"refs/heads/hotfix","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":true}`, false},
		{"edit keys", []string{"edit", "P/r", "7", "--key", "x", "--key", "y", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "PUT " + brCond + "/7": {{200, brOne}}},
			"edited required build #7\n", "", "PUT", brCond + "/7",
			`{"buildParentKeys":["x","y"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"exemptRefMatcher":{"id":"refs/heads/hotfix","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":false}`, false},
		{"edit no exempt", []string{"edit", "P/r", "7", "--no-exempt", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "PUT " + brCond + "/7": {{200, brOne}}},
			"edited required build #7\n", "", "PUT", brCond + "/7",
			`{"buildParentKeys":["bbs-ci"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"requiredForPullRequest":true,"requiredForMergeQueue":false}`, false},
		{"edit exempt", []string{"edit", "P/r", "7", "--exempt", "branch:other", "--pr=false", "--queue=true", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "PUT " + brCond + "/7": {{200, brOne}}},
			"edited required build #7\n", "", "PUT", brCond + "/7",
			`{"buildParentKeys":["bbs-ci"],"refMatcher":{"id":"refs/heads/main","type":{"id":"BRANCH"}},"exemptRefMatcher":{"id":"refs/heads/other","type":{"id":"BRANCH"}},"requiredForPullRequest":false,"requiredForMergeQueue":true}`, false},
		{"edit unchanged", []string{"edit", "P/r", "7", "--ref", "branch:main", "--key", "bbs-ci", "--queue=false", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}},
			"", "nothing to do: required build #7 unchanged\n", "", "", "", false},
		{"edit dry run", []string{"edit", "P/r", "7", "--ref", "any", "--queue=true"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}},
			"would edit required build #7: ref, queue (add --apply)\n", "", "", "", "", false},
		{"edit unknown id", []string{"edit", "P/r", "99", "--ref", "any", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}},
			"", "", "", "", "", false}, // error, checked below
		{"edit nothing given", []string{"edit", "P/r", "7", "--apply"}, nil, "", "", "", "", "", true},
		{"edit exempt and no-exempt", []string{"edit", "P/r", "7", "--exempt", "any", "--no-exempt", "--apply"}, nil, "", "", "", "", "", true},
		{"edit bad id", []string{"edit", "P/r", "x", "--ref", "any", "--apply"}, nil, "", "", "", "", "", true},
		{"delete", []string{"delete", "P/r", "7", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "DELETE " + brCond + "/7": {{200, ""}}},
			"deleted required build #7\n", "", "DELETE", brCond + "/7", "", false},
		{"delete json", []string{"delete", "P/r", "7", "--apply", "--json"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}, "DELETE " + brCond + "/7": {{200, ""}}},
			`{"ok":true}` + "\n", "", "DELETE", brCond + "/7", "", false},
		{"delete unknown", []string{"delete", "P/r", "99", "--apply"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}},
			"", "nothing to do: no required build #99\n", "", "", "", false},
		{"delete dry run", []string{"delete", "P/r", "7"},
			map[string][]seqResp{"GET " + brConds: {{200, brList}}},
			"would delete required build #7 (add --apply)\n", "", "", "", "", false},
		{"delete bad id", []string{"delete", "P/r", "x", "--apply"}, nil, "", "", "", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, tc.routes)
			defer done()
			out, errOut, err := runBoth(append([]string{"build", "required"}, tc.args...)...)
			if tc.usage {
				var ue usageError
				if !errors.As(err, &ue) || len(*reqs) != 0 {
					t.Fatalf("err %v, %d requests", err, len(*reqs))
				}
				return
			}
			if tc.name == "edit unknown id" {
				if err == nil || !strings.Contains(err.Error(), "no required build #99") {
					t.Fatalf("err %v", err)
				}
				return
			}
			if err != nil || out != tc.out || errOut != tc.errOut {
				t.Fatalf("out %q err %q (%v)\nwant %q %q", out, errOut, err, tc.out, tc.errOut)
			}
			var writes []prReq
			for _, r := range *reqs {
				if r.method != "GET" {
					writes = append(writes, r)
				}
			}
			if tc.method == "" {
				if len(writes) != 0 {
					t.Fatalf("sent %v", writes)
				}
				return
			}
			if len(writes) != 1 || writes[0].method != tc.method || writes[0].path != tc.path {
				t.Fatalf("writes %v, want one %s %s", writes, tc.method, tc.path)
			}
			if tc.body == "" {
				return
			}
			var got, want any
			if err := json.Unmarshal([]byte(writes[0].body), &got); err != nil {
				t.Fatal(err, writes[0].body)
			}
			json.Unmarshal([]byte(tc.body), &want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("body %s\nwant %s", writes[0].body, tc.body)
			}
		})
	}
}

// The current condition 7 is PR true, queue false: turning PR off would leave neither.
func TestBuildRequiredEditResultingNeither(t *testing.T) {
	reqs, done := prSeqServer(t, map[string][]seqResp{"GET " + brConds: {{200, brList}}})
	defer done()
	_, _, err := runBoth("build", "required", "edit", "P/r", "7", "--pr=false", "--apply")
	var ue usageError
	if !errors.As(err, &ue) {
		t.Fatalf("err %v", err)
	}
	for _, r := range *reqs {
		if r.method != "GET" {
			t.Fatalf("a write was sent: %v", r)
		}
	}
}
