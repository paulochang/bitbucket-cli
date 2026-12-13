package main

import (
	"errors"
	"strings"
	"testing"
)

// Shapes observed on the playground (~alice.example/bbs-playground, 10.2.9): PUT answers 200 with
// {emoticon, user, ...}, DELETE answers an empty body (also when there was nothing to remove),
// an unknown shortcut is a message-less 400. The search answer shape is assumed (no live sample).
const (
	rxCm     = prPath + "/9/comments/10"
	rxLikes  = "/rest/comment-likes/latest/projects/P/repos/r/pull-requests/9/comments/10/reactions/"
	rxSearch = "/rest/emoticons/latest/search"
	rxBody   = `{"id":10,"version":0,"text":"t","properties":{"reactions":[` +
		`{"emoticon":{"shortcut":"thumbsup","url":"u"},"users":[{"name":"alice.example"},{"name":"bob"}]},` +
		`{"emoticon":{"shortcut":"heart","url":"u"},"users":[{"name":"bob"}]}]}}`
	rxPutOK = `{"emoticon":{"shortcut":"heart"},"user":{"name":"alice.example"}}`
	rx400   = `<html><body>400 Unknown Reason</body></html>`
)

func TestPrReaction(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		routes map[string][]seqResp
		out    string
		errOut string
		method string // the write that must have been sent ("" = none)
		path   string
		usage  bool
	}{
		{"add", []string{"add", "P/r", "9", "10", "heart", "--apply"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}, "PUT " + rxLikes + "heart": {{200, rxPutOK}}},
			"reacted heart on #10\n", "", "PUT", rxLikes + "heart", false},
		{"add plus sign", []string{"add", "P/r", "9", "10", "+1", "--apply"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}, "PUT " + rxLikes + "+1": {{200, rxPutOK}}},
			"reacted +1 on #10\n", "", "PUT", rxLikes + "+1", false},
		{"remove", []string{"remove", "P/r", "9", "10", "thumbsup", "--apply"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}, "DELETE " + rxLikes + "thumbsup": {{200, ""}}},
			"removed thumbsup from #10\n", "", "DELETE", rxLikes + "thumbsup", false},
		{"add already", []string{"add", "P/r", "9", "10", "thumbsup", "--apply"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}},
			"", "nothing to do: you already reacted thumbsup on #10\n", "", "", false},
		{"remove not reacted", []string{"remove", "P/r", "9", "10", "heart", "--apply"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}},
			"", "nothing to do: you have no heart reaction on #10\n", "", "", false},
		{"dry run add", []string{"add", "P/r", "9", "10", "heart"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}},
			"would react heart on #10 (add --apply)\n", "", "", "", false},
		{"dry run remove", []string{"remove", "P/r", "9", "10", "thumbsup"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}},
			"would remove thumbsup from #10 (add --apply)\n", "", "", "", false},
		{"json add", []string{"add", "P/r", "9", "10", "heart", "--apply", "--json"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}, "PUT " + rxLikes + "heart": {{200, rxPutOK}}},
			`{"emoticon":{"shortcut":"heart"},"user":{"name":"alice.example"}}` + "\n", "", "PUT", rxLikes + "heart", false},
		{"json remove", []string{"remove", "P/r", "9", "10", "thumbsup", "--apply", "--json"},
			map[string][]seqResp{"GET " + rxCm: {{200, rxBody}}, "DELETE " + rxLikes + "thumbsup": {{200, ""}}},
			`{"ok":true}` + "\n", "", "DELETE", rxLikes + "thumbsup", false},
		{"bad emoticon", []string{"add", "P/r", "9", "10", "Bad Emoji!", "--apply"}, nil, "", "", "", "", true},
		{"upper case", []string{"add", "P/r", "9", "10", "Heart", "--apply"}, nil, "", "", "", "", true},
		{"missing emoticon", []string{"add", "P/r", "9", "10", "--apply"}, nil, "", "", "", "", true},
		{"bad comment id", []string{"add", "P/r", "9", "x", "heart", "--apply"}, nil, "", "", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs, done := prSeqServer(t, tc.routes)
			defer done()
			out, errOut, err := runBoth(append([]string{"pr", "reaction"}, tc.args...)...)
			if tc.usage {
				var ue usageError
				if !errors.As(err, &ue) || len(*reqs) != 0 {
					t.Fatalf("err %v, %d requests", err, len(*reqs))
				}
				return
			}
			if err != nil || out != tc.out || errOut != tc.errOut {
				t.Fatalf("out %q err %q (%v)\nwant %q %q", out, errOut, err, tc.out, tc.errOut)
			}
			var sent []string
			for _, r := range *reqs {
				if r.method != "GET" {
					sent = append(sent, r.method+" "+r.path)
				}
			}
			want := ""
			if tc.method != "" {
				want = tc.method + " " + tc.path
			}
			if strings.Join(sent, ",") != want {
				t.Fatalf("writes sent %q, want %q", sent, want)
			}
		})
	}
}

func TestPrReactionUnknownEmoticon(t *testing.T) {
	routes := map[string][]seqResp{
		"GET " + rxCm:                  {{200, rxBody}},
		"PUT " + rxLikes + "thumbsp":   {{400, rx400}},
		"GET " + rxSearch:              {{200, `{"size":4,"limit":25,"isLastPage":true,"values":[{"shortcut":"thumbsup","url":"u"},{"shortcut":"thumbsdown","url":"u"},{"shortcut":"thumbs_up","url":"u"},{"shortcut":"x4","url":"u"}],"start":0}`}},
		"PUT " + rxLikes + "zzzzzzzzz": {{400, rx400}},
	}
	reqs, done := prSeqServer(t, routes)
	defer done()
	_, _, err := runBoth("pr", "reaction", "add", "P/r", "9", "10", "thumbsp", "--apply")
	if err == nil || err.Error() != "unknown emoticon thumbsp; try thumbsup, thumbsdown, thumbs_up" {
		t.Fatalf("%v", err)
	}
	if r := find(*reqs, "GET", rxSearch); r == nil || r.query != "query=thumbsp" {
		t.Fatalf("search request %+v", r)
	}
	// no suggestion (the search fails or is empty): just the cause
	delete(routes, "GET "+rxSearch)
	_, _, err = runBoth("pr", "reaction", "add", "P/r", "9", "10", "zzzzzzzzz", "--apply")
	if err == nil || err.Error() != "unknown emoticon zzzzzzzzz" {
		t.Fatalf("%v", err)
	}
}

// The observed answer of GET /rest/emoticons/latest/search?query=thumbs (10.2.9).
func TestPrReactionSearchShape(t *testing.T) {
	body := `{"size":2,"limit":25,"isLastPage":true,"values":[{"shortcut":"thumbs_down","url":"https://h/1f44e.svg"},{"shortcut":"thumbsup","url":"https://h/1f44d.svg"}],"start":0}`
	if got := prEmoticonNames([]byte(body)); strings.Join(got, ",") != "thumbs_down,thumbsup" {
		t.Errorf("%v", got)
	}
	for _, empty := range []string{`{"size":0,"limit":25,"isLastPage":true,"values":[],"start":0}`, `[]`, `x`} {
		if got := prEmoticonNames([]byte(empty)); len(got) != 0 {
			t.Errorf("%q: %v", empty, got)
		}
	}
}
