package main

import (
	"errors"
	"testing"
)

func TestPrListFrom(t *testing.T) {
	page := `{"values":[],"isLastPage":true}`
	reqs, done := prServer(t, map[string]string{"GET " + prPath: page, "GET /rest/api/1.0/dashboard/pull-requests": page})
	defer done()
	last := func() string { return (*reqs)[len(*reqs)-1].query }

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"P/r", "--from", "feature/x"}, "at=refs%2Fheads%2Ffeature%2Fx&direction=OUTGOING&limit=25&start=0&state=OPEN"},
		{[]string{"P/r", "--from", "refs/heads/x"}, "at=refs%2Fheads%2Fx&direction=OUTGOING&limit=25&start=0&state=OPEN"},
		{[]string{"P/r", "--at", "main"}, "at=refs%2Fheads%2Fmain&limit=25&start=0&state=OPEN"},
	}
	for _, c := range cases {
		if err := prList(c.args); err != nil {
			t.Fatal(err)
		}
		if got := last(); got != c.want {
			t.Errorf("%v: query %q, want %q", c.args, got, c.want)
		}
	}
	n := len(*reqs)
	for _, args := range [][]string{
		{"P/r", "--from", "x", "--at", "main"},
		{"--role", "author", "--from", "x"},
	} {
		err := prList(args)
		if !errors.As(err, new(usageError)) {
			t.Errorf("%v: err %v, want usage error", args, err)
		}
	}
	if len(*reqs) != n {
		t.Errorf("rejected calls sent requests")
	}
}
