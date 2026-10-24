package client

import "testing"

func TestErrorHTMLStatusLineDetailAndNonStandard(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{409, "<html><title>409 Conflict: repository is archived</title></html>", "bitbucket: HTTP 409: Conflict: repository is archived"},
		{409, "<html><title>409 Unknown Reason: repository is archived</title></html>", "bitbucket: HTTP 409: Conflict: repository is archived"},
		{520, "<html><title>520 Unknown Reason</title></html>", "bitbucket: HTTP 520: 520 Unknown Reason"},
		{520, "<html><title>520 Unknown Reason: origin down</title></html>", "bitbucket: HTTP 520: 520 Unknown Reason: origin down"},
	} {
		srv := statusServer(tc.status, tc.body)
		c := newClient(t, srv.URL)
		c.base = srv.URL
		if err := c.Get("/x", nil, nil); err == nil || err.Error() != tc.want {
			t.Errorf("%d %q: got %v, want %q", tc.status, tc.body, err, tc.want)
		}
		srv.Close()
	}
}
