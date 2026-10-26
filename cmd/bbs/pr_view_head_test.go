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
