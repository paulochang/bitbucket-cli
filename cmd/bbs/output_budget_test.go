package main

// Output-budget tests: a byte budget per help node, no escape codes in stdout, and golden default
// output for a few representative commands. Everything runs in-process against the httptest fakes.
// Regenerate the goldens with: go test ./cmd/bbs -run Golden -update-golden  (then review the diff).

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite the golden files in testdata/golden")

const goldenDir = "testdata/golden"

// helpBudget is the byte budget of `bbs <node> -h` (stdout), per node of the help tree: today's size
// plus about 15%, rounded up to 10. The comment is the measured size (2026-12-13, 0.1.0). Trim the
// help instead of raising a budget; raise one only on purpose, with its measured size.
var helpBudget = map[string]int{
	"":                          12460, // 10508; 12449 with attachment (0.4.0)
	"api":                       550,   // 473
	"api delete":                490,   // 425
	"api get":                   410,   // 355
	"api post":                  490,   // 425
	"api put":                   490,   // 425
	"attachment":                390,   // 378 (0.4.0)
	"attachment get":            720,   // 703 (0.4.0)
	"branch":                    120,   // 100
	"branch list":               300,   // 260
	"build":                     950,   // 824
	"build required":            270,   // 230
	"build required add":        990,   // 860
	"build required delete":     230,   // 197
	"build required edit":       1010,  // 877
	"build status":              220,   // 190
	"check":                     340,   // 294 (0.3.0)
	"commit":                    330,   // 279
	"commit diff":               310,   // 266
	"commit list":               500,   // 434
	"commit view":               240,   // 207
	"compare":                   860,   // 746
	"file":                      510,   // 441
	"file cat":                  390,   // 331
	"file find":                 340,   // 287
	"file ls":                   670,   // 579
	"log":                       800,   // 693
	"login":                     380,   // 332 (0.3.0)
	"logout":                    140,   // 117 (0.3.0)
	"me":                        110,   // 95
	"pr":                        6020,  // 5229
	"pr approve":                340,   // 291
	"pr changes":                250,   // 214
	"pr comment":                1460,  // 1264
	"pr comment delete":         580,   // 505 (0.2.0: --reopen)
	"pr comment edit":           770,   // 668
	"pr comment view":           370,   // 321
	"pr comments":               470,   // 401
	"pr commits":                250,   // 214
	"pr create":                 710,   // 614
	"pr decline":                230,   // 197
	"pr diff":                   420,   // 360
	"pr edit":                   810,   // 700
	"pr list":                   740,   // 640
	"pr merge":                  630,   // 542
	"pr needs-work":             340,   // 291
	"pr reaction":               460,   // 397
	"pr reaction add":           390,   // 332
	"pr reaction remove":        320,   // 275
	"pr reviewer":               610,   // 529
	"pr reviewer add":           610,   // 526
	"pr reviewer remove":        310,   // 263
	"pr task":                   350,   // 299
	"pr task reopen":            470,   // 404
	"pr task resolve":           470,   // 404
	"pr thread":                 340,   // 289
	"pr thread reopen":          460,   // 394
	"pr thread resolve":         460,   // 394
	"pr unapprove":              340,   // 291
	"pr view":                   200,   // 170
	"project":                   60,    // 44
	"project list":              230,   // 200
	"repo":                      1140,  // 990
	"repo default-tasks":        360,   // 311
	"repo default-tasks add":    760,   // 657
	"repo default-tasks delete": 360,   // 310
	"repo default-tasks edit":   700,   // 608
	"repo list":                 290,   // 249
	"repo merge-queue":          210,   // 175
	"repo view":                 80,    // 65
	"search":                    540,   // 462
	"serverinfo":                140,   // 115
	"tag":                       70,    // 55
	"tag list":                  250,   // 215
	"version":                   130,   // 110
}

// Prevents: help growing without anyone deciding it should; agents read it whenever they are unsure.
func TestHelpByteBudget(t *testing.T) {
	code := codeInventory(t)
	nodes := map[string]bool{"": true}
	for p := range code.paths {
		nodes[p] = true
	}
	for g := range code.groups {
		nodes[g] = true
	}
	for _, n := range sortedKeys(nodes) {
		out, err := helpOut(t, append(strings.Fields(n), "-h")...)
		if err != nil {
			t.Errorf("`bbs %s -h`: %v", n, err)
			continue
		}
		want, ok := helpBudget[n]
		if !ok {
			t.Errorf("help node %q has no entry in helpBudget (output_budget_test.go): measured %d bytes", n, len(out))
			continue
		}
		if len(out) > want {
			t.Errorf("`bbs %s -h` is %d bytes, budget %d: trim it, and raise the budget only on purpose", n, len(out), want)
		}
	}
	for n := range helpBudget {
		if !nodes[n] {
			t.Errorf("helpBudget has an entry for %q, which is not a help node", n)
		}
	}
}

var ansiRe = regexp.MustCompile("\x1b\\[|\x1b\\]")

// goldenCases are the representative commands: each has its own fake server and fixed fixtures.
var goldenCases = []struct {
	name  string
	args  []string
	serve func(t *testing.T)
}{
	{"pr_list", []string{"pr", "list", "P/r"}, func(t *testing.T) {
		item := func(id, title, state string, draft bool, status string) string {
			return fmt.Sprintf(`{"id":%s,"title":%q,"state":%q,"draft":%v,"updatedDate":1781280768647,"author":{"user":{"name":"al"}},`+
				`"fromRef":{"displayId":"feature/x"},"toRef":{"displayId":"main","repository":{"slug":"r","project":{"key":"P"}}},`+
				`"reviewers":[{"user":{"name":"bob"},"status":%q},{"user":{"name":"cy"},"status":"UNAPPROVED"}]}`, id, title, state, draft, status)
		}
		prServer(t, map[string]string{"GET " + prPath: `{"values":[` + item("12", "Add the thing", "OPEN", false, "APPROVED") + `,` +
			item("9", "Work in progress", "OPEN", true, "NEEDS_WORK") + `],"isLastPage":true}`})
	}},
	{"pr_view", []string{"pr", "view", "P/r", "9"}, func(t *testing.T) {
		prServer(t, map[string]string{
			"GET " + prPath + "/9": `{"id":9,"version":3,"title":"Ti","state":"OPEN","draft":false,"description":"line1\nline2","createdDate":1781280768647,"updatedDate":1781280768647,` +
				`"author":{"user":{"name":"me"}},"fromRef":{"displayId":"f","latestCommit":"0123456789abcdef0123456789abcdef01234567"},"toRef":{"displayId":"main"},` +
				`"reviewers":[{"user":{"name":"x"},"status":"APPROVED"}],` +
				`"properties":{"mergeResult":{"outcome":"CLEAN","current":true},"commentCount":4,"openTaskCount":1,"resolvedTaskCount":2,"isQueued":false}}`,
			"GET " + prPath + "/9/merge":              `{"canMerge":true,"conflicted":false,"vetoes":[]}`,
			"GET " + prPath + "/9/diff-stats-summary": summaryBody,
		})
	}},
	{"pr_comments", []string{"pr", "comments", "P/r", "9"}, func(t *testing.T) {
		prServer(t, map[string]string{"GET " + prPath + "/9/activities": `{"isLastPage":true,"values":[
			{"action":"COMMENTED","commentAction":"ADDED","createdDate":1781280768100,"comment":{"id":1,"text":"first\nsecond","severity":"BLOCKER","state":"OPEN","createdDate":1781280768100,"author":{"name":"x"},
			"anchor":{"path":"a/b.go","line":12},"properties":{"reactions":[{"emoticon":{"shortcut":"thumbsup"},"users":[{"name":"a"},{"name":"b"}]}]},"comments":[{"id":2,"text":"reply","createdDate":1781280768500,"author":{"name":"me"}}]}}]}`})
	}},
	{"commit_list", []string{"commit", "list", "P/r"}, func(t *testing.T) {
		newFake(t, map[string]string{rb + "/commits": `{"values":[` +
			`{"id":"1234567890abcdef1234567890abcdef12345678","authorTimestamp":1781280768647,"author":{"displayName":"Ann"},"message":"first line\nsecond"},` +
			`{"id":"abcdef1234567890abcdef1234567890abcdef12","authorTimestamp":1781194368647,"author":{"displayName":"Bob"},"message":"fix the build"}],"isLastPage":true}`})
	}},
	{"file_ls", []string{"file", "ls", "P/r", "-l"}, func(t *testing.T) {
		newFake(t, map[string]string{rb + "/browse": `{"children":{"values":[{"path":{"name":"src"},"type":"DIRECTORY"},{"path":{"name":"README.md"},"type":"FILE","size":1234}],"isLastPage":true}}`})
	}},
	{"file_ls_empty", []string{"file", "ls", "P/r"}, func(t *testing.T) {
		newFake(t, map[string]string{rb + "/browse": `{"children":{"values":[],"isLastPage":true}}`})
	}},
}

// Prevents: a change to what an agent parses (columns, labels, status lines, exit code) going unnoticed:
// it shows up as a diff in review. Update the skill and the changelog, then regenerate with -update-golden.
func TestGoldenDefaultOutput(t *testing.T) {
	for _, g := range goldenCases {
		t.Run(g.name, func(t *testing.T) {
			g.serve(t)
			t.Setenv("BBS_LOG_FILE", "")
			t.Setenv("BBS_LOG", "")
			out, errOut, err := runBoth(g.args...)
			got := fmt.Sprintf("$ bbs %s\n# exit %d\n# stdout\n%s# stderr\n%s", strings.Join(g.args, " "), exitOf(err), out, errOut)
			if err != nil {
				got += "error: " + err.Error() + "\n"
			}
			file := filepath.Join(goldenDir, g.name+".txt")
			if *updateGolden {
				if err := os.MkdirAll(goldenDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, rerr := os.ReadFile(file)
			if rerr != nil {
				t.Fatalf("no golden file (run: go test ./cmd/bbs -run Golden -update-golden): %v", rerr)
			}
			if got != string(want) {
				t.Errorf("default output changed\n--- want\n%s--- got\n%s", want, got)
			}
		})
	}
}

// Prevents: colour or terminal control codes in stdout; the agent has no terminal and pays for every byte.
func TestNoANSIInStdout(t *testing.T) {
	code := codeInventory(t)
	runs := [][]string{{"-h"}, {"--version"}}
	for _, n := range sortedKeys(code.paths) {
		runs = append(runs, append(strings.Fields(n), "-h"))
	}
	for _, n := range sortedKeys(code.groups) {
		runs = append(runs, append(strings.Fields(n), "-h"))
	}
	for _, a := range runs {
		out, _ := helpOut(t, a...)
		if ansiRe.MatchString(out) {
			t.Errorf("`bbs %s`: stdout has an ANSI escape: %q", strings.Join(a, " "), out)
		}
	}
	for _, g := range goldenCases {
		g.serve(t)
		for _, extra := range [][]string{nil, {"--json"}} {
			out, _, _ := runBoth(append(append([]string{}, g.args...), extra...)...)
			if ansiRe.MatchString(out) {
				t.Errorf("`bbs %s %s`: stdout has an ANSI escape: %q", strings.Join(g.args, " "), strings.Join(extra, " "), out)
			}
		}
	}
}
