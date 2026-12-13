package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "pr", order: 40, usage: `pr list [PROJ/repo] [--state OPEN|MERGED|DECLINED|ALL] [--author USER] [--at BRANCH | --from BRANCH] | --role author|reviewer|participant [--state S]   ID, AUTHOR, FROM>TO, REVIEW, UPDATED, TITLE; --at = target branch, --from = source branch; --role = dashboard across repos (no repo arg; adds REPO column)
pr view [PROJ/repo] ID                   key: value lines (incl. comments, tasks, diff totals, merge status), then description
pr diff [PROJ/repo] ID [--path P] [--context N (default 3)] [--stat|--shortstat]   unified diff as a/ b/ paths; --stat = per-file +/- (fetched with no context); --shortstat = totals only
pr changes [PROJ/repo] ID [--limit N] [--start N]   TYPE PATH (MOVE b (from a)); default all
pr comments [PROJ/repo] ID [--all] [--limit N]   always fetches all activities; --limit N caps root threads (default all, hint "(more: N threads, --limit 0)"); threads: #id author date [path:line[-END]] [TASK OPEN|RESOLVED] [emoticon N, ...]: text; --all adds approvals etc.
pr commits [PROJ/repo] ID [--limit N] [--start N]   default all; HASH, DATE, AUTHOR, MESSAGE
pr create [PROJ/repo] --from BRANCH --title T [--to BRANCH] [--description D | --description-file PATH|-] [--reviewer USER]... [--reviewers-from ID] [--draft] [--apply]   (write)
pr edit [PROJ/repo] ID [--title T] [--description D | --description-file PATH|-] [--to BRANCH] [--draft | --ready] [--apply]   change the title, description, target branch or draft state (version read first); every other field, reviewers included, is sent back as read; --description "" (or an empty file) clears the description; prints "edited #N (version V)"; "#N unchanged" is a nothing-to-do (stderr); reviewers: use pr reviewer   (write)
pr comment [PROJ/repo] ID (--body B | --body-file PATH|-) [--file PATH --line N|START-END [--line-type ADDED|REMOVED|CONTEXT] [--start-line-type T]] [--reply ID [--reopen]] [--task] [--apply]   START-END comments a range (--line-type is the last line's; --start-line-type only when the first is on the other side); --reopen: a resolved thread rejects replies, so reopen it, reply, resolve it again (the resolver becomes the token's user); step lines go to stderr under --json; if the comment landed but re-resolving the thread failed, the error says so and gives the pr thread resolve command to run: do not retry   (write)
pr comment view [PROJ/repo] ID COMMENT_ID   key: value lines (id author date [location] version [root] thread-resolved [resolver resolved] editable [severity state task-resolver] [reactions]), blank line, text; root = id of the thread's root comment, omitted for a root; --json adds root the same way
pr comment edit [PROJ/repo] ID COMMENT_ID (--body B | --body-file PATH|-) [--reopen] [--apply]   edit your own comment (version read first); prints "edited #id (version N)"; refused when it is not yours or its thread is resolved, unless --reopen reopens the thread and resolves it again afterwards (the resolver becomes the token's user); a stale version is "changed since it was read; run again"   (write)
pr comment delete [PROJ/repo] ID COMMENT_ID [--reopen] [--apply]   delete a comment or task (version read first); prints "deleted #id"; refused when it has replies or you may not delete it; a resolved thread refuses a delete, so --reopen reopens it and resolves it again afterwards (the resolver becomes the token's user)   (write)
pr thread reopen|resolve [PROJ/repo] ID ROOT_COMMENT_ID [--apply]   reopen or resolve a comment thread by its root comment (version read first); prints "reopened #id" / "resolved #id"; "#id already open|resolved" is a nothing-to-do; refuses a task and a reply (pass the root id)   (write)
pr task reopen|resolve [PROJ/repo] ID TASK_ID [--apply]   reopen or resolve a task (a comment with severity BLOCKER; version read first); prints "reopened task #id" / "resolved task #id"; "#id already open|resolved" is a nothing-to-do; refuses a comment that is not a task (use pr thread)   (write)
pr reviewer add [PROJ/repo] ID [USER]... [--from-pr ID] [--apply]   add reviewers (no PR version needed); --from-pr copies PR ID's reviewers in the same repo (skips the author and inactive users, with a warning); prints "added USER"; "USER already a reviewer" / "USER is the author" are nothing-to-do; one failing user doesn't stop the rest (exit 1 at the end)   (write)
pr reviewer remove [PROJ/repo] ID USER... [--apply]   prints "removed USER"; "USER not a reviewer" is a nothing-to-do; the user stays a participant   (write)
pr reaction add [PROJ/repo] ID COMMENT_ID EMOTICON [--apply]   react to a comment (thumbsup, heart, tada, +1...); prints "reacted E on #C"; "you already reacted" is a nothing-to-do; a bad shortcut suggests close ones   (write)
pr reaction remove [PROJ/repo] ID COMMENT_ID EMOTICON [--apply]   remove your reaction; prints "removed E from #C"; "you have no E reaction" is a nothing-to-do   (write)
pr approve|unapprove|needs-work [PROJ/repo] ID... [--apply]   one or more PR ids (a first word with "/" is the repo); one failing id does not stop the rest (exit 1 at the end); your own PR is refused   (write)
pr merge [PROJ/repo] ID... [--strategy ID] [--message M] [--bypass-queue] [--apply]   a PR already MERGED is a nothing-to-do; a queued one prints "queued #N (merge queue)"; --bypass-queue skips the queue, needs repo admin; --strategy and --message can't be empty   (write)
pr decline [PROJ/repo] ID... [--apply]   a PR already DECLINED is a nothing-to-do   (write)`, run: prMain})
}

func prMain(args []string) error {
	return dispatch("pr", subs{
		"list": prList, "view": prView, "diff": prDiff, "changes": prChanges,
		"comments": prComments, "commits": prCommits,
		"create": prCreate, "edit": prEdit,
		"comment": func(a []string) error {
			return dispatchOr("pr comment", subs{"view": prCommentView, "edit": prCommentEdit, "delete": prCommentDelete}, prComment, a)
		},
		"thread": func(a []string) error {
			return dispatch("pr thread", subs{
				"reopen":  func(a []string) error { return prThreadSet(a, false) },
				"resolve": func(a []string) error { return prThreadSet(a, true) },
			}, a)
		},
		"task": func(a []string) error {
			return dispatch("pr task", subs{
				"reopen":  func(a []string) error { return prTaskSet(a, "OPEN") },
				"resolve": func(a []string) error { return prTaskSet(a, "RESOLVED") },
			}, a)
		},
		"reviewer": func(a []string) error {
			return dispatch("pr reviewer", subs{
				"add":    func(a []string) error { return prReviewerSet(a, true) },
				"remove": func(a []string) error { return prReviewerSet(a, false) },
			}, a)
		},
		"reaction": func(a []string) error {
			return dispatch("pr reaction", subs{
				"add":    func(a []string) error { return prReactionSet(a, true) },
				"remove": func(a []string) error { return prReactionSet(a, false) },
			}, a)
		},
		"approve":    func(a []string) error { return prReview("approve", "APPROVED", "approved", a) },
		"unapprove":  func(a []string) error { return prReview("unapprove", "UNAPPROVED", "unapproved", a) },
		"needs-work": func(a []string) error { return prReview("needs-work", "NEEDS_WORK", "needs-work", a) },
		"merge":      prMerge, "decline": prDecline,
	}, args)
}

// ---- helpers ----

type prMulti []string

func (m *prMulti) String() string     { return strings.Join(*m, ",") }
func (m *prMulti) Set(v string) error { *m = append(*m, v); return nil }

// prID parses a PR or comment id ("#" allowed, above zero) and returns it
// canonical ("010" and "+10" are 10): ids are compared with the server's.
// label names the id in the usage error.
func prID(s, label string) (string, error) {
	n, e := strconv.Atoi(strings.TrimPrefix(s, "#"))
	if e != nil || n <= 0 {
		return "", usageError("invalid " + label + " " + s)
	}
	return strconv.Itoa(n), nil
}

// prWhich parses repo + PR id from positionals.
func prWhich(pos []string) (base, id string, err error) {
	proj, slug, rest, err := repoArg(pos)
	if err != nil {
		return "", "", err
	}
	if len(rest) != 1 {
		return "", "", usageError("expected exactly one PR ID")
	}
	if id, err = prID(rest[0], "PR ID"); err != nil {
		return "", "", err
	}
	return repo{proj, slug}.base() + "/pull-requests/" + id, id, nil
}

// prWhich2 parses repo, PR id and comment id from positionals. Both ids come
// back canonical, because they are compared with the server's.
func prWhich2(pos []string) (base, id, cid string, err error) {
	proj, slug, rest, err := repoArgN(pos, 2)
	if err != nil {
		return "", "", "", err
	}
	if id, err = prID(rest[0], "PR ID"); err != nil {
		return "", "", "", err
	}
	if cid, err = prID(rest[1], "comment ID"); err != nil {
		return "", "", "", err
	}
	return repo{proj, slug}.base() + "/pull-requests/" + id, id, cid, nil
}

// allFlags is pageFlags for commands that list everything by default: the
// flag itself is registered with default 0 so -h tells the truth.
func allFlags(fs *flag.FlagSet) *paging {
	pg := pageFlags(fs)
	pg.limit = 0
	f := fs.Lookup("limit")
	f.DefValue = "0"
	f.Usage = "max results (0 = all, the default)"
	return pg
}

func prRef(m map[string]any, key string) string { return str(m, key, "displayId") }

func prReviewSummary(m map[string]any) string {
	revs, _ := m["reviewers"].([]any)
	if len(revs) == 0 {
		return "-"
	}
	ok, nw := 0, 0
	for _, r := range revs {
		switch str(r.(map[string]any), "status") {
		case "APPROVED":
			ok++
		case "NEEDS_WORK":
			nw++
		}
	}
	s := fmt.Sprintf("%d/%dok", ok, len(revs))
	if nw > 0 {
		s += fmt.Sprintf(",%dnw", nw)
	}
	return s
}

func prMillis(m map[string]any, key string) int64 {
	f, _ := m[key].(float64)
	return int64(f)
}

func prTitle(m map[string]any) string {
	t := trim(str(m, "title"), 90)
	if d, _ := m["draft"].(bool); d {
		t = "[draft] " + t
	}
	if props, ok := m["properties"].(map[string]any); ok {
		if q, _ := props["isQueued"].(bool); q {
			t = "[queued] " + t
		}
	}
	return t
}

// ---- list ----

func prList(args []string) error {
	fs, c := newFlags("pr list")
	pg := pageFlags(fs)
	state := fs.String("state", "OPEN", "OPEN|MERGED|DECLINED|ALL")
	author := fs.String("author", "", "filter by author username")
	at := fs.String("at", "", "target branch")
	from := fs.String("from", "", "source branch")
	role := fs.String("role", "", "author|reviewer|participant: your PRs across all repos (dashboard)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	*state = strings.ToUpper(*state)
	if *state != "OPEN" && *state != "MERGED" && *state != "DECLINED" && *state != "ALL" {
		return usageError("--state must be OPEN, MERGED, DECLINED or ALL")
	}
	if *from != "" && *at != "" {
		return usageError("--from and --at can't be combined")
	}
	var path string
	q := url.Values{}
	dash := *role != ""
	if dash {
		r := strings.ToUpper(*role)
		if r != "AUTHOR" && r != "REVIEWER" && r != "PARTICIPANT" {
			return usageError("--role must be author, reviewer or participant")
		}
		if len(pos) > 0 || *author != "" || *at != "" || *from != "" {
			return usageError("--role (dashboard) takes no repo, --author, --at or --from")
		}
		path = client.API + "/dashboard/pull-requests"
		q.Set("role", r)
		if *state != "ALL" {
			q.Set("state", *state)
		}
	} else {
		proj, slug, rest, err := repoArg(pos)
		if err != nil {
			return err
		}
		if len(rest) > 0 {
			return usageError("unexpected argument " + rest[0])
		}
		path = repo{proj, slug}.base() + "/pull-requests"
		q.Set("state", *state)
		if *author != "" {
			q.Set("role.1", "AUTHOR")
			q.Set("username.1", *author)
		}
		if *at != "" {
			if !strings.HasPrefix(*at, "refs/") {
				*at = "refs/heads/" + *at
			}
			q.Set("at", *at)
		}
		if *from != "" {
			if !strings.HasPrefix(*from, "refs/") {
				*from = "refs/heads/" + *from
			}
			q.Set("at", *from)
			q.Set("direction", "OUTGOING")
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	vals, next, err := cl.GetPaged(path, q, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	header := []string{"ID"}
	if dash {
		header = append(header, "REPO")
	}
	header = append(header, "AUTHOR")
	if *state == "ALL" {
		header = append(header, "STATE")
	}
	header = append(header, "FROM>TO", "REVIEW", "UPDATED", "TITLE")
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		row := []string{str(m, "id")}
		if dash {
			row = append(row, repoString(prMap(prMap(m, "toRef"), "repository")))
		}
		row = append(row, str(m, "author", "user", "name"))
		if *state == "ALL" {
			row = append(row, str(m, "state"))
		}
		row = append(row, prRef(m, "fromRef")+">"+prRef(m, "toRef"), prReviewSummary(m), day(prMillis(m, "updatedDate")), prTitle(m))
		rows = append(rows, row)
	}
	printTSV(header, rows)
	moreHint(next)
	return nil
}

func prMap(m map[string]any, key string) map[string]any {
	r, _ := m[key].(map[string]any)
	return r
}

// ---- view ----

func prView(args []string) error {
	fs, c := newFlags("pr view")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var pr map[string]any
	if err := cl.Get(base, url.Values{"withProperties": {"true"}}, &pr); err != nil {
		return err
	}
	var merge map[string]any
	if str(pr, "state") == "OPEN" && !c.raw { // --raw drops merge info: skip the request
		if err := cl.Get(base+"/merge", nil, &merge); err != nil {
			merge = nil // merge info is best-effort
		}
	}
	var sum *diffSummary
	if !c.raw { // totals are best-effort too, and --raw is the server's PR as is
		var d diffSummary
		if err := cl.Get(base+"/diff-stats-summary", nil, &d); err == nil {
			sum = &d
		}
	}
	if c.json {
		if merge != nil {
			pr["merge"] = merge
		}
		if sum != nil {
			pr["diffStats"] = shortstatJSON(*sum)
		}
		return c.printJSON(pr)
	}
	state := str(pr, "state")
	if d, _ := pr["draft"].(bool); d {
		state += " (draft)"
	}
	var revs []string
	for _, r := range prSlice(pr, "reviewers") {
		revs = append(revs, str(r, "user", "name")+":"+str(r, "status"))
	}
	kv("pr", str(pr, "id"), "title", str(pr, "title"), "state", state,
		"author", str(pr, "author", "user", "name"),
		"from", prRef(pr, "fromRef"), "head", short(str(pr, "fromRef", "latestCommit")), "to", prRef(pr, "toRef"),
		"created", day(prMillis(pr, "createdDate")), "updated", day(prMillis(pr, "updatedDate")),
		"reviewers", strings.Join(revs, ","))
	if props, ok := pr["properties"].(map[string]any); ok {
		if _, ok := props["commentCount"]; ok {
			kv("comments", str(props, "commentCount"))
		}
		if _, ok := props["openTaskCount"]; ok {
			kv("tasks", str(props, "openTaskCount")+" open, "+str(props, "resolvedTaskCount")+" resolved")
		}
		if q, _ := props["isQueued"].(bool); q {
			kv("queued", "yes")
		}
	}
	if sum != nil {
		kv("diff", strings.TrimSpace(formatTotals(sum.Files, sum.Added, sum.Deleted)))
	}
	if merge != nil {
		s := "ok"
		if cm, _ := merge["canMerge"].(bool); !cm {
			s = "blocked"
			if cf, _ := merge["conflicted"].(bool); cf {
				s += " conflicted"
			}
			var vs []string
			for _, v := range prSlice(merge, "vetoes") {
				vs = append(vs, str(v, "summaryMessage"))
			}
			if len(vs) > 0 {
				s += ": " + strings.Join(vs, "; ")
			}
		}
		kv("merge", s)
	}
	if d, _ := pr["description"].(string); strings.TrimSpace(d) != "" {
		fmt.Println()
		fmt.Println(strings.TrimSpace(d))
	}
	return nil
}

func prSlice(m map[string]any, key string) []map[string]any {
	var out []map[string]any
	arr, _ := m[key].([]any)
	for _, x := range arr {
		if mm, ok := x.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

// ---- diff ----

func prDiff(args []string) error {
	fs, c := newFlags("pr diff")
	path := fs.String("path", "", "only this file")
	ctx := fs.Int("context", 3, "context lines")
	stat := fs.Bool("stat", false, "only per-file +/- counts")
	short := fs.Bool("shortstat", false, "only the totals")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *short {
		ctxSet := false
		fs.Visit(func(f *flag.Flag) { ctxSet = ctxSet || f.Name == "context" })
		if *stat || ctxSet {
			return usageError("pr diff: --shortstat can't be combined with --stat or --context")
		}
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if *short {
		ep := base + "/diff-stats-summary"
		if p := cleanPath(*path); p != "" {
			ep += "/" + escPath(p)
		}
		return printShortstat(c, cl, ep, nil)
	}
	ep := base + ".diff"
	if p := cleanPath(*path); p != "" {
		ep = base + "/diff/" + escPath(p) // server-side single-file text diff
	}
	q := url.Values{}
	if *stat {
		q.Set("contextLines", "0") // only +/- counts are needed
	} else if *ctx >= 0 {
		q.Set("contextLines", strconv.Itoa(*ctx))
	}
	if c.json && !*stat {
		// structured diff: the JSON endpoint is /diff, whole PR or one file
		jep := base + "/diff"
		if p := cleanPath(*path); p != "" {
			jep += "/" + escPath(p)
		}
		return printDiff(c, cl, jep, q)
	}
	text, err := cl.GetPlain(ep, q)
	if err != nil {
		return err
	}
	text = prRewriteDiff(text)
	if *stat {
		if c.json {
			rows := []map[string]any{}
			for _, f := range prDiffFiles(text) {
				rows = append(rows, map[string]any{"path": f.path, "added": f.add, "deleted": f.d})
			}
			return writeJSON(rows)
		}
		if s := prDiffStat(text); s != "" {
			fmt.Print(s)
		} else {
			noResults()
		}
		return nil
	}
	if text == "" {
		if p := cleanPath(*path); p != "" {
			fmt.Printf("(no diff for %s; paths are repo-relative, see 'bbs pr changes')\n", p)
			return nil
		}
		noResults()
		return nil
	}
	fmt.Print(text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Println()
	}
	return nil
}

// prRewriteDiff turns src:// and dst:// prefixes in diff headers into a/ and b/.
func prRewriteDiff(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			l = strings.Replace(l, " src://", " a/", 1)
			l = strings.Replace(l, " dst://", " b/", 1)
		case strings.HasPrefix(l, "--- src://"):
			l = "--- a/" + l[len("--- src://"):]
		case strings.HasPrefix(l, "+++ dst://"):
			l = "+++ b/" + l[len("+++ dst://"):]
		default:
			continue
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

type fstat struct {
	path   string
	add, d int
}

// formatStat renders per-file counts and totals; "" when there are no files.
func formatStat(files []fstat) string {
	if len(files) == 0 {
		return ""
	}
	ta, td := 0, 0
	for _, f := range files {
		ta += f.add
		td += f.d
	}
	return formatStatLines(files) + formatTotals(len(files), ta, td)
}

// formatStatLines renders the per-file "+A -D path" lines only, without the totals line.
func formatStatLines(files []fstat) string {
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "+%d -%d %s\n", f.add, f.d, f.path)
	}
	return b.String()
}

// formatTotals is the totals line shared by --stat and --shortstat: "6 files, +72 -19".
func formatTotals(files, add, del int) string {
	return fmt.Sprintf("%d files, +%d -%d\n", files, add, del)
}

// diffSummary is the measured shape of the 10.2 diff-stats-summary endpoints (the spec schema is empty).
type diffSummary struct {
	Files   int `json:"filesChanged"`
	Added   int `json:"totalInsertions"`
	Deleted int `json:"totalDeletions"`
}

// shortstatJSON is the --json shape of the totals; field order is the output order.
type shortstatJSON struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
}

// printShortstat fetches a diff-stats-summary endpoint and prints the totals: a line, --json
// {files,added,deleted}, or --raw the server body. Zero files is "no results" in text mode.
func printShortstat(c *common, cl *client.Client, ep string, q url.Values) error {
	var body json.RawMessage
	if err := cl.Get(ep, q, &body); err != nil {
		return err
	}
	if c.raw {
		fmt.Println(string(body))
		return nil
	}
	var d diffSummary
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	if c.json {
		return writeJSON(shortstatJSON(d))
	}
	if d.Files == 0 {
		noResults()
		return nil
	}
	fmt.Print(formatTotals(d.Files, d.Added, d.Deleted))
	return nil
}

func prDiffStat(text string) string { return formatStat(prDiffFiles(text)) }

// prDiffFiles counts added/deleted lines per file in a unified diff.
func prDiffFiles(text string) []fstat {
	var files []fstat
	inHunk := false
	for _, l := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			inHunk = false
			p := l
			if i := strings.LastIndex(l, " b/"); i >= 0 {
				p = l[i+3:]
			} else if i := strings.LastIndex(l, " dst://"); i >= 0 {
				p = l[i+7:]
			}
			files = append(files, fstat{path: p})
		case len(files) == 0:
		case strings.HasPrefix(l, "@@"):
			inHunk = true
		case inHunk && strings.HasPrefix(l, "+"):
			files[len(files)-1].add++
		case inHunk && strings.HasPrefix(l, "-"):
			files[len(files)-1].d++
		}
	}
	return files
}

// ---- changes ----

func prChanges(args []string) error {
	fs, c := newFlags("pr changes")
	pg := allFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	vals, next, err := cl.GetPaged(base+"/changes", nil, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	printChanges(vals)
	moreHint(next)
	return nil
}

// ---- commits ----

func prCommits(args []string) error {
	fs, c := newFlags("pr commits")
	pg := allFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	vals, next, err := cl.GetPaged(base+"/commits", nil, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	printTSV([]string{"HASH", "DATE", "AUTHOR", "MESSAGE"}, commitRows(vals))
	moreHint(next)
	return nil
}

// ---- comments ----

type prEvent struct {
	ts   int64
	text string
	id   string // root comment id for thread events
}

func prComments(args []string) error {
	fs, c := newFlags("pr comments")
	limit := fs.Int("limit", 0, "max root threads shown (default all; 0 = all)")
	all := fs.Bool("all", false, "include approvals, rescopes, merges, ...")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	// Always fetch every activity: threads span pages (a reply and its root, or the
	// EDITED and ADDED activities of one comment, can land on different pages).
	vals, _, err := cl.GetPaged(base+"/activities", nil, 0, 0)
	if err != nil {
		return err
	}
	if c.raw {
		_, err := c.emitList(vals, nil)
		return err
	}
	acts := make([]map[string]any, len(vals))
	for i, v := range vals {
		acts[i] = decode(v)
	}
	nested, rootOf := prThreadIndex(acts)
	anchors := map[string]map[string]any{} // from any activity of the comment (edits may omit it)
	for _, a := range acts {
		if an := prMap(a, "commentAnchor"); an != nil {
			if id := str(prMap(a, "comment"), "id"); id != "" && anchors[id] == nil {
				anchors[id] = an
			}
		}
	}
	rootID := func(a map[string]any) string {
		id := str(prMap(a, "comment"), "id")
		if r, ok := rootOf[id]; ok {
			return r
		}
		return id
	}
	// activities arrive newest first: the first sighting of a comment id is its
	// latest state (edits) or its deletion; later sightings are skipped.
	seen := map[string]bool{}
	var events []prEvent
	var threads []prEvent // events that are root comment threads
	for _, a := range acts {
		action := str(a, "action")
		if action != "COMMENTED" {
			if *all {
				events = append(events, prEvent{ts: prMillis(a, "createdDate"), text: prActivityLine(a)})
			}
			continue
		}
		cm := prMap(a, "comment")
		id := str(cm, "id")
		if id == "" || seen[id] || nested[id] {
			continue
		}
		seen[id] = true
		if str(a, "commentAction") == "DELETED" {
			continue
		}
		var b strings.Builder
		prWriteComment(&b, cm, 0, anchors[id])
		threads = append(threads, prEvent{prMillis(cm, "createdDate"), strings.TrimRight(b.String(), "\n"), id})
	}
	sort.SliceStable(threads, func(i, j int) bool { return threads[i].ts < threads[j].ts })
	hidden := 0
	dropped := map[string]bool{}
	if *limit > 0 && len(threads) > *limit {
		for _, t := range threads[*limit:] {
			dropped[t.id] = true
		}
		hidden = len(threads) - *limit
		threads = threads[:*limit]
	}
	hint := func() {
		if hidden > 0 {
			fmt.Fprintf(os.Stderr, "(more: %d threads, --limit 0)\n", hidden)
		}
	}
	if c.json {
		kept := make([]json.RawMessage, 0, len(vals))
		for i, v := range vals {
			if str(acts[i], "action") == "COMMENTED" && dropped[rootID(acts[i])] {
				continue
			}
			kept = append(kept, v)
		}
		_, err := c.emitList(kept, nil)
		hint()
		return err
	}
	events = append(events, threads...)
	if len(events) == 0 {
		noResults()
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].ts < events[j].ts })
	for _, e := range events {
		fmt.Println(e.text)
	}
	if hidden > 0 {
		fmt.Fprintf(os.Stderr, "(more: %d threads, --limit 0)\n", hidden)
	}
	return nil
}

// prThreadIndex indexes the comment threads of a list of activities: nested
// holds the ids of all replies, rootOf maps each reply id to its root comment id.
func prThreadIndex(acts []map[string]any) (nested map[string]bool, rootOf map[string]string) {
	nested = map[string]bool{}
	rootOf = map[string]string{}
	var walk func(cm map[string]any, root string)
	walk = func(cm map[string]any, root string) {
		for _, r := range prSlice(cm, "comments") {
			nested[str(r, "id")] = true
			rootOf[str(r, "id")] = root
			walk(r, root)
		}
	}
	for _, a := range acts {
		top := prMap(a, "comment")
		walk(top, str(top, "id"))
	}
	return nested, rootOf
}

func prActivityLine(a map[string]any) string {
	s := "- " + day(prMillis(a, "createdDate")) + " " + str(a, "action") + " " + str(a, "user", "name")
	switch str(a, "action") {
	case "MERGE_QUEUE_EJECTED":
		if r := str(a, "reason"); r != "" {
			s += ": " + r
		}
	case "MERGED":
		if ms, ok := a["mergeQueueDurationMs"].(float64); ok {
			s += " (queued " + prQueueDuration(ms) + ")"
		}
	case "RESCOPED":
		var parts []string
		if n := len(prSlice(prMap(a, "added"), "commits")); n > 0 {
			parts = append(parts, fmt.Sprintf("+%d commits", n))
		}
		if n := len(prSlice(prMap(a, "removed"), "commits")); n > 0 {
			parts = append(parts, fmt.Sprintf("-%d commits", n))
		}
		if len(parts) > 0 {
			s += " " + strings.Join(parts, " ")
		}
	}
	return s
}

type prReaction struct {
	name  string
	users []string
}

// prReactions reads properties.reactions[] ({emoticon:{shortcut,url}, users:[user...]}) of a comment,
// in the server's order; reactions with no users are skipped.
func prReactions(cm map[string]any) []prReaction {
	var out []prReaction
	for _, r := range prSlice(prMap(cm, "properties"), "reactions") {
		var users []string
		for _, u := range prSlice(r, "users") {
			users = append(users, str(u, "name"))
		}
		if name := str(r, "emoticon", "shortcut"); name != "" && len(users) > 0 {
			out = append(out, prReaction{name, users})
		}
	}
	return out
}

// prLocation renders a comment anchor as path[:LINE[-END]][ (old)][ (outdated)]. The anchor's
// line is the last line of a range; multilineMarker.startLine is the first (10.2, built from the
// spec: assumed, not verified live). Sides: the end is old when fileType is FROM, the start when
// startLineType is REMOVED (CONTEXT follows the end). Same side: one " (old)" suffix. Different
// sides: the old end is marked on its own number, "12(old)-15" or "12-9(old)".
func prLocation(anchor map[string]any) string {
	if anchor == nil {
		return ""
	}
	loc := str(anchor, "path")
	endOld := str(anchor, "fileType") == "FROM" // line refers to the pre-change file
	suffix := ""
	if l := str(anchor, "line"); l != "" {
		loc += ":"
		start := str(prMap(anchor, "multilineMarker"), "startLine")
		if start == "" || start == l {
			loc += l
			if endOld {
				suffix = " (old)"
			}
		} else {
			startOld := endOld
			if t := str(prMap(anchor, "multilineMarker"), "startLineType"); t == "REMOVED" || t == "ADDED" {
				startOld = t == "REMOVED"
			}
			switch {
			case startOld == endOld:
				loc += start + "-" + l
				if endOld {
					suffix = " (old)"
				}
			case startOld:
				loc += start + "(old)-" + l
			default:
				loc += start + "-" + l + "(old)"
			}
		}
	} else if endOld && loc != "" {
		suffix = " (old)"
	}
	if loc == "" {
		return ""
	}
	loc += suffix
	if o, _ := anchor["orphaned"].(bool); o {
		loc += " (outdated)"
	}
	return loc
}

// prWriteComment renders a comment and its replies. The anchor of an inline
// comment lives on the activity (commentAnchor), not on the comment itself.
func prWriteComment(b *strings.Builder, cm map[string]any, depth int, anchor map[string]any) {
	ind := strings.Repeat("  ", depth)
	head := ind + "#" + str(cm, "id") + " " + str(cm, "author", "name") + " " + day(prMillis(cm, "createdDate"))
	if anchor == nil {
		anchor = prMap(cm, "anchor")
	}
	if loc := prLocation(anchor); loc != "" {
		head += " " + loc
	}
	if str(cm, "severity") == "BLOCKER" {
		st := str(cm, "state")
		if st == "" {
			st = "OPEN"
		}
		head += " TASK " + st
	} else if r, _ := cm["threadResolved"].(bool); r && depth == 0 {
		head += " [resolved]"
	}
	if rs := prReactions(cm); len(rs) > 0 {
		var parts []string
		for _, r := range rs {
			parts = append(parts, r.name+" "+strconv.Itoa(len(r.users)))
		}
		head += " [" + strings.Join(parts, ", ") + "]"
	}
	text := strings.TrimRight(strings.ReplaceAll(str2(cm, "text"), "\r\n", "\n"), "\n")
	lines := strings.Split(text, "\n")
	b.WriteString(head + ": " + strings.TrimRight(lines[0], " \t") + "\n")
	for _, l := range lines[1:] {
		b.WriteString(strings.TrimRight(ind+"  "+l, " \t") + "\n")
	}
	for _, r := range prSlice(cm, "comments") {
		prWriteComment(b, r, depth+1, nil)
	}
}

// str2 returns a string field without collapsing whitespace.
func str2(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// ---- write commands ----

// prDone prints the confirmation line (or the response with --json).
func prDone(c *common, line string, resp any) error {
	if c.json {
		if resp == nil {
			resp = map[string]any{"ok": true}
		}
		return c.printJSON(resp)
	}
	fmt.Println(line)
	return nil
}

// prStep prints a progress line of a multi-request command: on stderr under
// --json, so stdout stays the one JSON object, otherwise on stdout.
func prStep(c *common, line string) {
	if c.json {
		fmt.Fprintln(os.Stderr, line)
		return
	}
	fmt.Println(line)
}

func prBranch(b string) string {
	if strings.HasPrefix(b, "refs/") {
		return b
	}
	return "refs/heads/" + b
}

func prCreate(args []string) error {
	fs, c := newFlags("pr create")
	applyFlag(fs, c)
	from := fs.String("from", "", "source branch")
	to := fs.String("to", "", "target branch (default: repo default branch)")
	title := fs.String("title", "", "title")
	desc := fs.String("description", "", "description")
	descFile := fs.String("description-file", "", "read the description from a file (- for stdin)")
	draft := fs.Bool("draft", false, "create as draft")
	var reviewers prMulti
	fs.Var(&reviewers, "reviewer", "reviewer username (repeatable)")
	revFrom := fs.String("reviewers-from", "", "also add the reviewers of this PR (same repo)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	proj, slug, rest, err := repoArg(pos)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return usageError("unexpected argument " + rest[0])
	}
	if *from == "" || *title == "" {
		return usageError("pr create needs --from and --title")
	}
	// An explicit empty --description is still treated as absent; an empty file is an error.
	description, err := readBody(*desc, *descFile, "--description", "--description-file", "")
	if err != nil {
		return err
	}
	src := ""
	if *revFrom != "" {
		if src, err = prID(*revFrom, "PR ID"); err != nil {
			return err
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	base := repo{proj, slug}.base()
	var cands []prCand
	if src != "" {
		var sp map[string]any
		if err := cl.Get(base+"/pull-requests/"+src, nil, &sp); err != nil {
			return err
		}
		cands = prMergeUsers(reviewers, prReviewerUsers(sp))
		if prHasCopied(cands) {
			me, err := cl.Username()
			if err != nil {
				return err
			}
			cands = prDropCopied(cands, me)
		}
	} else {
		cands = prMergeUsers(reviewers, nil)
	}
	if *to == "" {
		var db map[string]any
		if err := cl.Get(base+"/default-branch", nil, &db); err != nil {
			return err
		}
		*to = str(db, "id")
	}
	repo := map[string]any{"slug": slug, "project": map[string]any{"key": proj}}
	body := map[string]any{
		"title":   *title,
		"fromRef": map[string]any{"id": prBranch(*from), "repository": repo},
		"toRef":   map[string]any{"id": prBranch(*to), "repository": repo},
	}
	if description != "" {
		body["description"] = description
	}
	if *draft {
		body["draft"] = true
	}
	if len(cands) > 0 {
		var rs []any
		for _, cd := range cands {
			rs = append(rs, map[string]any{"user": map[string]any{"name": cd.name}})
		}
		body["reviewers"] = rs
	}
	if !c.apply {
		what := "create PR in " + proj + "/" + slug + ": " + strings.TrimPrefix(*from, "refs/heads/") + " -> " + strings.TrimPrefix(*to, "refs/heads/")
		if n := len(cands); n == 1 {
			what += ", 1 reviewer"
		} else if n > 1 {
			what += fmt.Sprintf(", %d reviewers", n)
		}
		return c.would(what)
	}
	var out map[string]any
	if err := cl.Post(base+"/pull-requests", body, &out); err != nil {
		return prDiagnoseReviewers(cl, cands, err)
	}
	href := ""
	if l := prSlice(prMap(out, "links"), "self"); len(l) > 0 {
		href = str(l[0], "href")
	}
	return prDone(c, strings.TrimSpace("created #"+str(out, "id")+" "+href), out)
}

// prEdit changes the title, description, target branch or draft state of a PR.
// The PUT carries {version, title, description, reviewers} as read (reviewers by
// name only), plus toRef/draft only when asked; it is skipped when nothing differs.
func prEdit(args []string) error {
	fs, c := newFlags("pr edit")
	applyFlag(fs, c)
	title := fs.String("title", "", "new title")
	desc := fs.String("description", "", "new description")
	descFile := fs.String("description-file", "", "read the description from a file (- for stdin)")
	to := fs.String("to", "", "new target branch")
	draft := fs.Bool("draft", false, "make it a draft")
	ready := fs.Bool("ready", false, "make it ready for review")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, id, err := prWhich(pos)
	if err != nil {
		return err
	}
	titleSet := false
	fs.Visit(func(f *flag.Flag) { titleSet = titleSet || f.Name == "title" })
	if titleSet && *title == "" {
		return usageError("--title can't be empty")
	}
	if *draft && *ready {
		return usageError("--draft and --ready are mutually exclusive")
	}
	// A description given empty (the flag, or an empty file) clears it: the server
	// removes it for description "" and keeps it when the field is omitted (10.2.9).
	var descSet, descFileSet bool
	fs.Visit(func(f *flag.Flag) {
		descSet = descSet || f.Name == "description"
		descFileSet = descFileSet || f.Name == "description-file"
	})
	if descSet && descFileSet {
		return usageError("--description and --description-file are mutually exclusive")
	}
	description := *desc
	if descFileSet {
		if description, err = readBodyOpt("", *descFile, "--description", "--description-file", "", true); err != nil {
			return err
		}
	}
	descGiven := descSet || descFileSet
	if !titleSet && !descGiven && *to == "" && !*draft && !*ready {
		return usageError("pr edit needs --title, --description, --description-file, --to, --draft or --ready")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var pr map[string]any
	if err := cl.Get(base, nil, &pr); err != nil {
		return err
	}
	v, ok := num(pr, "version")
	if !ok {
		return fmt.Errorf("PR #%s has no version in the server's answer; can't edit it safely", id)
	}
	body := map[string]any{"version": v, "title": str2(pr, "title")}
	if d, ok := pr["description"].(string); ok {
		body["description"] = d
	}
	rs := []any{}
	for _, r := range prSlice(pr, "reviewers") {
		if n := str(r, "user", "name"); n != "" {
			rs = append(rs, map[string]any{"user": map[string]any{"name": n}})
		}
	}
	body["reviewers"] = rs
	var fields []string
	if titleSet && *title != str2(pr, "title") {
		body["title"] = *title
		fields = append(fields, "title")
	}
	if descGiven && description != str2(pr, "description") {
		body["description"] = description
		fields = append(fields, "description")
	}
	if *to != "" && prBranch(*to) != str(prMap(pr, "toRef"), "id") {
		rp := prMap(prMap(pr, "toRef"), "repository")
		body["toRef"] = map[string]any{"id": prBranch(*to), "repository": map[string]any{
			"slug": str(rp, "slug"), "project": map[string]any{"key": str(rp, "project", "key")}}}
		fields = append(fields, "target branch")
	}
	cur, _ := pr["draft"].(bool)
	if (*draft && !cur) || (*ready && cur) {
		body["draft"] = *draft
		fields = append(fields, "draft state")
	}
	if len(fields) == 0 {
		return prNoop(c, "#"+id+" unchanged", pr)
	}
	if !c.apply {
		return c.would("edit #" + id + ": " + joinSteps(fields))
	}
	var out map[string]any
	if err := cl.Put(base, body, &out); err != nil {
		// Only a stale version is ours to explain; the other 409s (duplicate
		// target, nothing to merge, reviewer can't be added) keep the server's text.
		var ae *client.Error
		if errors.As(err, &ae) && ae.Status == 409 {
			for _, s := range append(append([]string{}, ae.Exceptions...), ae.Messages...) {
				l := strings.ToLower(s)
				if strings.Contains(l, "out of date") || strings.Contains(l, "outofdate") {
					return prWrapErr("PR #"+id+" changed since it was read; run again", err)
				}
			}
		}
		return err
	}
	nv, _ := num(out, "version")
	return prDone(c, "edited #"+id+" (version "+strconv.FormatFloat(nv, 'f', -1, 64)+")", out)
}

// prHasCopied reports whether any candidate came from a source PR.
func prHasCopied(cands []prCand) bool {
	for _, cd := range cands {
		if cd.copied != nil {
			return true
		}
	}
	return false
}

// prDropCopied removes the copied users that cannot be reviewers of a new PR:
// the token's user (its author) and inactive ones, each with a stderr line.
// Explicit users stay, so the server still judges them.
func prDropCopied(cands []prCand, me string) []prCand {
	var out []prCand
	for _, cd := range cands {
		switch {
		case cd.copied == nil:
		case strings.EqualFold(cd.name, me) || strings.EqualFold(str(cd.copied, "slug"), me):
			warn("skipped " + cd.name + " (author)")
			continue
		case cd.copied["active"] == false:
			warn("skipped " + cd.name + " (inactive)")
			continue
		}
		out = append(out, cd)
	}
	return out
}

var prLineRe = regexp.MustCompile(`^(\d+)(?:-(\d+))?$`)

// prCommentAnchor builds the write anchor of pr comment from --file, --line (N or
// START-END) and the two line types. A range is sent as the playground accepted it
// (10.2.9): line/lineType are the LAST line, and both multilineMarker and
// multilineSpan are needed (either alone is a 400). The span carries only the side(s)
// the range covers: dst* for ADDED/CONTEXT (TO side), src* for REMOVED (FROM side),
// both pairs when the first line is on the other side than the last.
func prCommentAnchor(file, lineSpec, lineType, startType string) (map[string]any, error) {
	m := prLineRe.FindStringSubmatch(lineSpec)
	if m == nil {
		return nil, usageError("--line must be N or START-END (positive line numbers)")
	}
	start, _ := strconv.Atoi(m[1])
	end := start
	if m[2] != "" {
		end, _ = strconv.Atoi(m[2])
	}
	if start == 0 || end == 0 {
		return nil, usageError("--line numbers start at 1")
	}
	if start > end {
		return nil, usageError("--line START-END needs START <= END")
	}
	norm := func(v, flagName string) (string, error) {
		v = strings.ToUpper(v)
		if v != "ADDED" && v != "REMOVED" && v != "CONTEXT" {
			return "", usageError(flagName + " must be ADDED, REMOVED or CONTEXT")
		}
		return v, nil
	}
	t, err := norm(lineType, "--line-type")
	if err != nil {
		return nil, err
	}
	ft := "TO"
	if t == "REMOVED" {
		ft = "FROM"
	}
	a := map[string]any{"path": file, "line": end, "lineType": t, "fileType": ft, "diffType": "EFFECTIVE"}
	if m[2] == "" || start == end {
		if startType != "" {
			return nil, usageError("--start-line-type goes with --line START-END")
		}
		return a, nil
	}
	st := t
	if startType != "" {
		if st, err = norm(startType, "--start-line-type"); err != nil {
			return nil, err
		}
	}
	a["multilineMarker"] = map[string]any{"startLine": start, "startLineType": st}
	side := func(lt string) string {
		if lt == "REMOVED" {
			return "src"
		}
		return "dst"
	}
	span := map[string]any{}
	if side(st) == side(t) {
		span[side(t)+"SpanStart"], span[side(t)+"SpanEnd"] = start, end
	} else {
		span[side(st)+"SpanStart"], span[side(st)+"SpanEnd"] = start, start
		span[side(t)+"SpanStart"], span[side(t)+"SpanEnd"] = end, end
	}
	a["multilineSpan"] = span
	return a, nil
}

func prComment(args []string) error {
	fs, c := newFlags("pr comment")
	applyFlag(fs, c)
	text := fs.String("body", "", "comment text")
	textFile := fs.String("body-file", "", "read the comment text from a file (- for stdin)")
	file := fs.String("file", "", "file path for an inline comment")
	lineSpec := fs.String("line", "", "line N, or START-END for a multi-line comment, on an inline comment")
	lt := fs.String("line-type", "ADDED", "ADDED|REMOVED|CONTEXT (of the last line)")
	slt := fs.String("start-line-type", "", "ADDED|REMOVED|CONTEXT of the first line of START-END (default --line-type)")
	reply := fs.Int("reply", 0, "reply to this comment ID")
	task := fs.Bool("task", false, "make it a task (severity BLOCKER)")
	reopen := fs.Bool("reopen", false, "with --reply: reopen a resolved thread, reply, then resolve it again")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if inList(pos, "view") {
		return usageError(`"view" is a subcommand and goes first: bbs pr comment view [PROJ/repo] ID COMMENT_ID`)
	}
	if inList(pos, "delete") {
		return usageError(`"delete" is a subcommand and goes first: bbs pr comment delete [PROJ/repo] ID COMMENT_ID`)
	}
	if inList(pos, "edit") {
		return usageError(`"edit" is a subcommand and goes first: bbs pr comment edit [PROJ/repo] ID COMMENT_ID (--body B | --body-file PATH|-) [--reopen]`)
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	if *reopen && *reply == 0 {
		return usageError("--reopen goes with --reply")
	}
	comment, err := readBody(*text, *textFile, "--body", "--body-file", "pr comment")
	if err != nil {
		return err
	}
	if (*file == "") != (*lineSpec == "") {
		return usageError("--file and --line go together")
	}
	body := map[string]any{"text": comment}
	var anchor map[string]any
	if *file != "" {
		anchor, err = prCommentAnchor(*file, *lineSpec, *lt, *slt)
		if err != nil {
			return err
		}
		body["anchor"] = anchor
	} else if *slt != "" {
		return usageError("--start-line-type goes with --file and --line START-END")
	}
	if *reply > 0 {
		body["parent"] = map[string]any{"id": *reply}
	}
	if *task {
		body["severity"] = "BLOCKER"
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if !c.apply {
		return prCommentDryRun(c, cl, base, comment, *reply, *task, *reopen, prLocation(anchor))
	}
	var out map[string]any
	post := func() error {
		err := cl.Post(base+"/comments", body, &out)
		if err != nil && *reply > 0 {
			err = prDiagnoseResolved(cl, base, strconv.Itoa(*reply), err, true)
		}
		return err
	}
	if *reopen {
		err = withThreadOpen(cl, c, base, strconv.Itoa(*reply), post, func() string { return "commented #" + str(out, "id") })
	} else {
		err = post()
	}
	if out != nil { // posted, even when resolving the thread again failed
		if derr := prDone(c, "commented #"+str(out, "id"), out); derr != nil {
			return derr
		}
	}
	return err
}

// prCommentDryRun is the dry run of pr comment: the one read --reopen needs
// (is the thread resolved?) and a single `would` line naming every step.
func prCommentDryRun(c *common, cl *client.Client, base, text string, reply int, task, reopen bool, loc string) error {
	_, id := prRepoID(base)
	var steps []string
	rid := ""
	if reopen {
		root, err := prCommentRoot(cl, base, strconv.Itoa(reply))
		if err != nil {
			return err
		}
		if resolved, _ := root["threadResolved"].(bool); resolved {
			rid = str(root, "id")
			steps = append(steps, "reopen #"+rid)
		}
	}
	what := "comment on #" + id
	switch {
	case reply > 0 && task:
		what = "reply to #" + strconv.Itoa(reply) + " with a task on #" + id
	case reply > 0:
		what = "reply to #" + strconv.Itoa(reply) + " on #" + id
	case task:
		what = "add a task on #" + id
	}
	if loc != "" {
		what += " at " + loc
	}
	steps = append(steps, what+": "+chars(text))
	if rid != "" {
		steps = append(steps, "resolve #"+rid+" again")
	}
	return c.would(joinSteps(steps))
}

var prBaseRe = regexp.MustCompile(`/projects/([^/]+)/repos/([^/]+)/pull-requests/(\d+)$`)

// prRepoID returns "PROJ/repo" and the PR id of a PR base path.
func prRepoID(base string) (spec, id string) {
	m := prBaseRe.FindStringSubmatch(base)
	if m == nil {
		return "", base[strings.LastIndex(base, "/")+1:]
	}
	unesc := func(s string) string {
		if u, err := url.PathUnescape(s); err == nil {
			return u
		}
		return s
	}
	return unesc(m[1]) + "/" + unesc(m[2]), m[3]
}

// prDiagnoseResolved explains a 400 on a write into the thread of comment cid:
// a resolved thread rejects new replies (observed: an HTML 400 with no message).
// It reads cid, which reports its thread's state, and names the root when the
// thread is resolved; hasReopen adds the --reopen hint for commands that have
// the flag. Any other error, a 400 on an open thread and a failed diagnosis
// included, comes back unchanged.
func prDiagnoseResolved(cl *client.Client, base, cid string, err error, hasReopen bool) error {
	var ae *client.Error
	if !errors.As(err, &ae) || ae.Status != 400 {
		return err
	}
	var cm map[string]any
	if cl.Get(base+"/comments/"+cid, nil, &cm) != nil {
		return err
	}
	if resolved, _ := cm["threadResolved"].(bool); !resolved {
		return err
	}
	root, rerr := prCommentRoot(cl, base, cid)
	if rerr != nil {
		return err
	}
	msg := "thread #" + str(root, "id") + " is resolved; reopen it with bbs pr thread reopen"
	if hasReopen {
		msg += " or pass --reopen"
	}
	return prWrapErr(msg, err)
}

// prMsgError is an error that prints as msg but keeps err in its chain, so
// errors.As still finds a *client.Error (the usage log reads its status).
type prMsgError struct {
	msg string
	err error
}

func (e prMsgError) Error() string { return e.msg }
func (e prMsgError) Unwrap() error { return e.err }

func prWrapErr(msg string, err error) error { return prMsgError{msg, err} }

// prPutVersioned PUTs fields plus the version of comment cm (cid's own GET
// answer) to comment cid. A version is a JSON number, 0 included; one that is
// missing is an error naming what ("change its thread") could not be done safely.
func prPutVersioned(cl *client.Client, base, cid string, cm map[string]any, fields map[string]any, what string, out *map[string]any) error {
	v, ok := num(cm, "version")
	if !ok {
		return fmt.Errorf("comment #%s has no version in the server's answer; can't %s safely", cid, what)
	}
	body := map[string]any{"version": v}
	for k, x := range fields {
		body[k] = x
	}
	var sink map[string]any
	if out == nil {
		out = &sink
	}
	return cl.Put(base+"/comments/"+cid, body, out)
}

// prThreadVerb is the verb of a thread flip: reopen (want false) or resolve.
func prThreadVerb(want bool) string {
	if want {
		return "resolve"
	}
	return "reopen"
}

// prThreadPut is the PUT shared by pr thread and --reopen: exactly
// {version, threadResolved}, its errors mapped by prMapWriteErr. cm is the
// root's current state, which carries the version.
func prThreadPut(cl *client.Client, base, rid string, cm map[string]any, want bool, out *map[string]any) error {
	err := prPutVersioned(cl, base, rid, cm, map[string]any{"threadResolved": want}, "change its thread", out)
	return prMapWriteErr(err, rid, "can't "+prThreadVerb(want)+" thread #"+rid)
}

// prThreadFlip sets threadResolved on root comment rid. The PUT carries the
// version of cm when it has one (the root object prCommentRoot already read);
// otherwise, or when cm is nil, the comment is read first.
func prThreadFlip(cl *client.Client, base, rid string, want bool, cm map[string]any) error {
	if _, ok := num(cm, "version"); !ok {
		cm = nil
		if err := cl.Get(base+"/comments/"+rid, nil, &cm); err != nil {
			return err
		}
	}
	return prThreadPut(cl, base, rid, cm, want, nil)
}

// withThreadOpen runs fn with the thread of comment cid open. A resolved thread
// is reopened first and resolved again afterwards, also when fn failed (the
// errors are joined); an open thread just runs fn. The reopen PUT uses the
// version of the root prCommentRoot returned; the final resolve re-reads the
// root, since the edit of a root bumps its version. If the reopen fails, fn is
// not run. Resolving again records the token's user as the resolver.
//
// When fn succeeded and only resolving again failed, the write has landed: the
// error then says so (landed names it, e.g. "commented #12"), warns against a
// retry and gives the command that resolves the thread.
func withThreadOpen(cl *client.Client, c *common, base, cid string, fn func() error, landed func() string) error {
	root, err := prCommentRoot(cl, base, cid)
	if err != nil {
		return err
	}
	if resolved, _ := root["threadResolved"].(bool); !resolved {
		return fn()
	}
	rid := str(root, "id")
	if err := prThreadFlip(cl, base, rid, false, root); err != nil {
		return err
	}
	prStep(c, "reopened #"+rid)
	ferr := fn()
	rerr := prThreadFlip(cl, base, rid, true, nil)
	if rerr == nil {
		prStep(c, "resolved #"+rid)
	}
	if ferr == nil && rerr != nil {
		spec, id := prRepoID(base)
		if spec != "" {
			spec += " "
		}
		return prWrapErr(fmt.Sprintf("%s, but resolving thread #%s again failed: %v; do not retry, run bbs pr thread resolve %s%s %s --apply",
			landed(), rid, rerr, spec, id, rid), rerr)
	}
	return errors.Join(ferr, rerr)
}

// prCommentRoot returns the root comment of the thread holding comment cid (the
// comment itself when it is a root), as the full thread object. The single-comment
// GET carries no parent, so it asks for the activities starting at cid: the server
// starts that page at the thread's root activity (one request). If the page does
// not hold cid (server behaviour changed), it walks all activities as pr comments does.
func prCommentRoot(cl *client.Client, base, cid string) (map[string]any, error) {
	missing := func(cause error) error {
		return prWrapErr(fmt.Sprintf("comment #%s not found in PR %s", cid, base[strings.LastIndex(base, "/")+1:]), cause)
	}
	var page map[string]any
	q := url.Values{"fromType": {"COMMENT"}, "fromId": {cid}, "limit": {"1"}}
	err := cl.Get(base+"/activities", q, &page)
	var ae *client.Error
	if errors.As(err, &ae) && ae.Status == 404 { // Error.Path has no query, so map it here
		if prNoSuchPRorRepo(ae) {
			return nil, err
		}
		if len(ae.Messages) == 0 && len(ae.Exceptions) == 0 { // a bare 404: ask the PR, which it may be about
			var pr map[string]any
			if perr := cl.Get(base, nil, &pr); perr != nil {
				var pe *client.Error
				if errors.As(perr, &pe) && pe.Status == 404 {
					return nil, perr
				}
			}
		}
		return nil, missing(err)
	}
	if err != nil {
		return nil, err
	}
	if vals := prSlice(page, "values"); len(vals) > 0 {
		if top := prMap(vals[0], "comment"); top != nil {
			_, rootOf := prThreadIndex([]map[string]any{{"comment": top}})
			if _, reply := rootOf[cid]; reply || str(top, "id") == cid {
				return top, nil
			}
		}
	}
	vals, _, err := cl.GetPaged(base+"/activities", nil, 0, 0)
	if err != nil {
		return nil, err
	}
	acts := make([]map[string]any, len(vals))
	for i, v := range vals {
		acts[i] = decode(v)
	}
	_, rootOf := prThreadIndex(acts)
	rid, reply := rootOf[cid]
	if !reply {
		rid = cid
	}
	for _, a := range acts { // newest first: the first sighting is the latest state
		if cm := prMap(a, "comment"); cm != nil && str(cm, "id") == rid {
			return cm, nil
		}
	}
	return nil, missing(nil)
}

// prNoSuchPRorRepo reports whether a 404 names a missing pull request,
// repository or project (by exceptionName), as opposed to a missing comment.
func prNoSuchPRorRepo(ae *client.Error) bool {
	for _, x := range ae.Exceptions {
		for _, k := range []string{"NoSuchPullRequest", "NoSuchRepository", "NoSuchProject"} {
			if strings.Contains(x, k) {
				return true
			}
		}
	}
	return false
}

// prCommentView prints one comment with its thread context.
func prCommentView(args []string) error {
	fs, c := newFlags("pr comment view")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, _, cid, err := prWhich2(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var cm map[string]any
	if err := cl.Get(base+"/comments/"+cid, nil, &cm); err != nil {
		return err
	}
	if c.raw { // --raw is the server's object: skip the root lookup
		return c.printJSON(cm)
	}
	root := cm // a draft (PENDING) is no activity until published: it is its own root
	if str(cm, "state") != "PENDING" {
		if root, err = prCommentRoot(cl, base, cid); err != nil {
			return err
		}
	}
	rid := str(root, "id")
	isReply := rid != "" && rid != cid
	if c.json {
		if isReply {
			cm["root"] = root["id"]
		}
		return c.printJSON(cm)
	}
	flagStr := func(m map[string]any, key string) string {
		if b, ok := m[key].(bool); ok {
			return strconv.FormatBool(b)
		}
		return ""
	}
	pairs := []string{"id", str(cm, "id"), "author", str(cm, "author", "name"), "date", day(prMillis(cm, "createdDate")),
		"location", prLocation(prMap(cm, "anchor")), "version", str(cm, "version")}
	if isReply {
		pairs = append(pairs, "root", rid)
	}
	pairs = append(pairs, "thread-resolved", flagStr(cm, "threadResolved"))
	if !isReply { // the resolver is recorded on the root only
		pairs = append(pairs, "resolver", str(root, "threadResolver", "name"), "resolved", day(prMillis(root, "threadResolvedDate")))
	}
	pairs = append(pairs, "editable", flagStr(prMap(cm, "permittedOperations"), "editable"))
	switch st := str(cm, "state"); {
	case str(cm, "severity") == "BLOCKER":
		if st == "" {
			st = "OPEN"
		}
		pairs = append(pairs, "severity", "BLOCKER", "state", st)
		if r := str(cm, "resolver", "name"); r != "" {
			pairs = append(pairs, "task-resolver", strings.TrimSpace(r+" "+day(prMillis(cm, "resolvedDate"))))
		}
	case st == "PENDING": // draft review comment
		pairs = append(pairs, "state", st)
	}
	if rs := prReactions(cm); len(rs) > 0 {
		var parts []string
		for _, r := range rs {
			parts = append(parts, r.name+" "+strconv.Itoa(len(r.users))+" ("+strings.Join(r.users, ", ")+")")
		}
		pairs = append(pairs, "reactions", strings.Join(parts, "; "))
	}
	kv(pairs...)
	// Only the end is trimmed: leading indentation (a code block) is content.
	if t := strings.TrimRightFunc(strings.ReplaceAll(str2(cm, "text"), "\r\n", "\n"), unicode.IsSpace); strings.TrimSpace(t) != "" {
		fmt.Println()
		fmt.Println(t)
	}
	return nil
}

// prCommentEdit changes the text of a comment. It reads the comment first: the
// PUT needs its current version (a JSON number, 0 included), and the checks for
// "not yours" and "thread resolved" can then fail before anything is sent.
func prCommentEdit(args []string) error {
	fs, c := newFlags("pr comment edit")
	applyFlag(fs, c)
	text := fs.String("body", "", "the new comment text")
	textFile := fs.String("body-file", "", "read the new text from a file (- for stdin)")
	reopen := fs.Bool("reopen", false, "reopen a resolved thread, edit, then resolve it again")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, prid, cid, err := prWhich2(pos)
	if err != nil {
		return err
	}
	body, err := readBody(*text, *textFile, "--body", "--body-file", "pr comment edit")
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	// get reads the comment and refuses what can't be edited before any PUT.
	get := func() (map[string]any, error) {
		var cm map[string]any
		if err := cl.Get(base+"/comments/"+cid, nil, &cm); err != nil {
			return nil, err
		}
		if ed, _ := prMap(cm, "permittedOperations")["editable"].(bool); !ed {
			return nil, fmt.Errorf("can't edit #%s: only its author can", cid)
		}
		if resolved, _ := cm["threadResolved"].(bool); resolved && !*reopen {
			return nil, errors.New("thread is resolved, so its comments can't be edited; reopen it with bbs pr thread reopen or pass --reopen")
		}
		return cm, nil
	}
	var out map[string]any
	put := func(cm map[string]any) error {
		v, ok := num(cm, "version")
		if !ok {
			return fmt.Errorf("comment #%s has no version in the server's answer; can't edit it safely", cid)
		}
		err := cl.Put(base+"/comments/"+cid, map[string]any{"text": body, "version": v}, &out)
		return prMapWriteErr(err, cid, "can't edit #"+cid+": only its author can")
	}
	// The first read is also the pre-flight of --reopen: a comment that can't be
	// edited is refused before the thread is touched.
	cm, err := get()
	if err != nil {
		return err
	}
	if !c.apply {
		var steps []string
		rid := ""
		if resolved, _ := cm["threadResolved"].(bool); resolved && *reopen {
			root, err := prCommentRoot(cl, base, cid)
			if err != nil {
				return err
			}
			rid = str(root, "id")
			steps = append(steps, "reopen #"+rid)
		}
		steps = append(steps, "edit #"+cid+" on #"+prid+": "+chars(body))
		if rid != "" {
			steps = append(steps, "resolve #"+rid+" again")
		}
		return c.would(joinSteps(steps))
	}
	if resolved, _ := cm["threadResolved"].(bool); resolved && *reopen {
		err = withThreadOpen(cl, c, base, cid, func() error {
			cm, err := get() // the version after the reopen
			if err != nil {
				return err
			}
			return put(cm)
		}, func() string { return "edited #" + cid })
	} else {
		err = put(cm)
	}
	if out != nil { // edited, even when resolving the thread again failed
		nv, _ := num(out, "version")
		if derr := prDone(c, "edited #"+cid+" (version "+strconv.FormatFloat(nv, 'f', -1, 64)+")", out); derr != nil {
			return derr
		}
	}
	return err
}

// prCommentDelete deletes a comment or task. It reads the comment first: the
// DELETE needs its current version (0 included), and a comment with replies or
// one the token may not delete is refused before anything is sent. A resolved
// thread is not refused here: the server answers a bare 400 to a delete in one
// (observed), so a 400 is explained afterwards (prDiagnoseResolved), and
// --reopen reopens the thread first and resolves it again afterwards.
func prCommentDelete(args []string) error {
	fs, c := newFlags("pr comment delete")
	applyFlag(fs, c)
	reopen := fs.Bool("reopen", false, "reopen a resolved thread, delete, then resolve it again")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, prid, cid, err := prWhich2(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var cm map[string]any
	if err := cl.Get(base+"/comments/"+cid, nil, &cm); err != nil {
		return err
	}
	if n := len(prSlice(cm, "comments")); n > 0 {
		replies := "replies"
		if n == 1 {
			replies = "reply"
		}
		return fmt.Errorf("can't delete #%s: it has %d %s", cid, n, replies)
	}
	if del, _ := prMap(cm, "permittedOperations")["deletable"].(bool); !del {
		return fmt.Errorf("can't delete #%s: you may not delete it (only its author or a repo admin can)", cid)
	}
	v, ok := num(cm, "version")
	if !ok {
		return fmt.Errorf("comment #%s has no version in the server's answer; can't delete it safely", cid)
	}
	resolved, _ := cm["threadResolved"].(bool)
	reopening := resolved && *reopen
	rid := ""
	if reopening {
		root, err := prCommentRoot(cl, base, cid)
		if err != nil {
			return err
		}
		rid = str(root, "id")
	}
	// A root without replies takes its thread with it: nothing to resolve again.
	again := rid != "" && rid != cid
	if !c.apply {
		var steps []string
		if reopening {
			steps = append(steps, "reopen #"+rid)
		}
		steps = append(steps, "delete #"+cid+" on #"+prid)
		if again {
			steps = append(steps, "resolve #"+rid+" again")
		}
		return c.would(joinSteps(steps))
	}
	deleted := false
	del := func() error {
		err := cl.Delete(base+"/comments/"+cid, url.Values{"version": {strconv.FormatFloat(v, 'f', -1, 64)}}, nil)
		if !*reopen {
			err = prDiagnoseResolved(cl, base, cid, err, true)
		}
		if err = prMapWriteErr(err, cid, "can't delete #"+cid); err != nil {
			return err
		}
		deleted = true
		return nil
	}
	switch {
	case again:
		err = withThreadOpen(cl, c, base, cid, del, func() string { return "deleted #" + cid })
	case reopening:
		if err = prThreadFlip(cl, base, rid, false, nil); err == nil {
			prStep(c, "reopened #"+rid)
			err = del()
		}
	default:
		err = del()
	}
	if deleted { // gone, even when resolving the thread again failed
		if derr := prDone(c, "deleted #"+cid, nil); derr != nil {
			return derr
		}
	}
	return err
}

// prSetSpec describes one state flip of a comment for prSetState.
type prSetSpec struct {
	group, verb, past, state string // "pr thread", "reopen", "reopened", "open"
	label                    string // before the id in the done line: "#" or "task #"
	noun                     string // "thread" or "task", for the dry-run line
	// refuse reports what makes the comment cm the wrong kind, before any PUT.
	refuse func(cl *client.Client, base, cid string, cm map[string]any) error
	// inState reports whether cm already is in the wanted state (no PUT then).
	inState func(cm map[string]any) bool
	// put sends the change; cm carries the version to send.
	put func(cl *client.Client, base, cid string, cm map[string]any, out *map[string]any) error
}

// prSetState is the read, check, no-op-or-PUT of pr thread and pr task: it
// reads the comment last in the positionals, refuses a draft and what s.refuse
// refuses, reports a comment already in the wanted state without a PUT (--json:
// the unchanged comment), and otherwise PUTs through s.put.
func prSetState(s prSetSpec, args []string) error {
	fs, c := newFlags(s.group + " " + s.verb)
	applyFlag(fs, c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, prid, cid, err := prWhich2(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var cm map[string]any
	if err := cl.Get(base+"/comments/"+cid, nil, &cm); err != nil {
		return err
	}
	if str(cm, "state") == "PENDING" { // not an activity until the review is published
		return usageError("#" + cid + " is a draft comment; publish the review first")
	}
	if err := s.refuse(cl, base, cid, cm); err != nil {
		return err
	}
	if s.inState(cm) {
		return prNoop(c, "#"+cid+" already "+s.state, cm)
	}
	if !c.apply {
		return c.would(s.verb + " " + s.noun + " #" + cid + " on #" + prid)
	}
	var out map[string]any
	if err := s.put(cl, base, cid, cm, &out); err != nil {
		return err
	}
	return prDone(c, s.past+" "+s.label+cid, out)
}

// prThreadSet reopens (want=false) or resolves (want=true) the thread whose root
// comment is the last positional. A task (its own state, bbs pr task) and a
// reply (its thread's state sits on the root) are refused. The PUT carries the
// root's version, which resolving does not bump.
func prThreadSet(args []string, want bool) error {
	s := prSetSpec{group: "pr thread", verb: "reopen", past: "reopened", state: "open", label: "#", noun: "thread"}
	if want {
		s.verb, s.past, s.state = "resolve", "resolved", "resolved"
	}
	s.refuse = func(cl *client.Client, base, cid string, cm map[string]any) error {
		if str(cm, "severity") == "BLOCKER" {
			return usageError("#" + cid + " is a task; use bbs pr task")
		}
		root, err := prCommentRoot(cl, base, cid)
		if err != nil {
			return err
		}
		if rid := str(root, "id"); rid != "" && rid != cid {
			return usageError("#" + cid + " is a reply in thread #" + rid + "; pass the root id")
		}
		return nil
	}
	s.inState = func(cm map[string]any) bool { cur, _ := cm["threadResolved"].(bool); return cur == want }
	s.put = func(cl *client.Client, base, cid string, cm map[string]any, out *map[string]any) error {
		return prThreadPut(cl, base, cid, cm, want, out)
	}
	return prSetState(s, args)
}

// prTaskSet resolves (want RESOLVED) or reopens (want OPEN) the task, a comment
// with severity BLOCKER, named by the last positional. A comment that is not a
// task is refused, and a task already in the wanted state (no state counts as
// OPEN) is reported without a PUT. The PUT is exactly {state, version};
// resolving a task bumps its version. A 400 is diagnosed as a resolved thread
// when it is one; whether that blocks a task is not documented, so it is not
// checked up front.
func prTaskSet(args []string, want string) error {
	s := prSetSpec{group: "pr task", verb: "reopen", past: "reopened", state: "open", label: "task #", noun: "task"}
	if want == "RESOLVED" {
		s.verb, s.past, s.state = "resolve", "resolved", "resolved"
	}
	s.refuse = func(cl *client.Client, base, cid string, cm map[string]any) error {
		if str(cm, "severity") != "BLOCKER" {
			return usageError("#" + cid + " is not a task; use bbs pr thread")
		}
		return nil
	}
	s.inState = func(cm map[string]any) bool {
		cur := str(cm, "state")
		if cur == "" {
			cur = "OPEN"
		}
		return cur == want
	}
	s.put = func(cl *client.Client, base, cid string, cm map[string]any, out *map[string]any) error {
		err := prPutVersioned(cl, base, cid, cm, map[string]any{"state": want}, "change its task", out)
		if err != nil {
			err = prDiagnoseResolved(cl, base, cid, err, false)
			return prMapWriteErr(err, cid, "can't "+s.verb+" task #"+cid)
		}
		return nil
	}
	return prSetState(s, args)
}

// prMapWriteErr rewrites the errors of a comment-family PUT (edit now; thread
// and task PUTs reuse it) into what the caller can act on; anything else, and
// every non-client error, passes through unchanged. cid names the object in the
// stale-version text. forbidden is the lead of the permission text, e.g.
// "can't edit #5: only its author can"; the server's own message is appended.
//   - 409 naming an archived PR/repository (Exceptions or message): server text.
//   - any other 409: the version moved, so "changed since it was read; run again".
//   - 401/403 with JSON messages: forbidden + ": " + the server messages. A
//     JSON-less 401/403 keeps client.Error's own text (forbidden for a working token, rejected otherwise).
func prMapWriteErr(err error, cid, forbidden string) error {
	var ae *client.Error
	if !errors.As(err, &ae) {
		return err
	}
	switch ae.Status {
	case 409:
		for _, s := range append(append([]string{}, ae.Exceptions...), ae.Messages...) {
			if strings.Contains(strings.ToLower(s), "archived") {
				return err
			}
		}
		return prWrapErr("comment #"+cid+" changed since it was read; run again", err)
	case 401, 403:
		if len(ae.Messages) > 0 {
			return prWrapErr(forbidden+": "+strings.Join(ae.Messages, "; "), err)
		}
	}
	return err
}

// prBatch parses `[PROJ/repo] ID...` for the commands that take several PRs: a
// first positional containing "/" is the repo (it must be a PROJ/repo spec), and
// everything after it must be a PR id, so a typo can never be taken for a repo.
// Without a repo the ids are all of the positionals and the repo comes from git.
// It returns the repo's base path and the canonical ids; no request is made.
func prBatch(pos []string) (base string, ids []string, err error) {
	repoSpec, rest := "", pos
	if len(pos) > 0 && strings.Contains(pos[0], "/") {
		if !isRepoSpec(pos[0]) {
			return "", nil, usageError(fmt.Sprintf("%q is not a PROJ/repo spec", pos[0]))
		}
		repoSpec, rest = pos[0], pos[1:]
	}
	if len(rest) == 0 {
		return "", nil, usageError("expected at least one PR ID")
	}
	for _, r := range rest {
		id, err := prID(r, "PR ID")
		if err != nil {
			return "", nil, err
		}
		ids = append(ids, id)
	}
	if repoSpec != "" {
		i := strings.Index(repoSpec, "/")
		return repo{repoSpec[:i], repoSpec[i+1:]}.base(), ids, nil
	}
	proj, slug, _, err := inferRepo(nil)
	if err != nil {
		return "", nil, err
	}
	return repo{proj, slug}.base(), ids, nil
}

// prEach runs fn for every id in turn. A failure does not stop the rest: with
// several ids each one prints `error: #N: ...` on stderr, and the run ends with
// an error (exit 1) counting them. A single id returns its error as it is.
func prEach(ids []string, fn func(id string) error) error {
	var errs []error
	for _, id := range ids {
		if err := fn(id); err != nil {
			if len(ids) == 1 {
				return err
			}
			fmt.Fprintf(os.Stderr, "error: #%s: %v\n", id, err)
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return prWrapErr(fmt.Sprintf("%d of %d failed", len(errs), len(ids)), errors.Join(errs...))
	}
	return nil
}

func prReview(name, status, past string, args []string) error {
	fs, c := newFlags("pr " + name)
	applyFlag(fs, c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	repoBase, ids, err := prBatch(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	u, err := currentUser(cl)
	if err != nil {
		return err
	}
	user, slug := str(u, "name"), str(u, "slug")
	body := map[string]any{"user": map[string]any{"name": user}, "approved": status == "APPROVED", "status": status}
	would := name + " #"
	if name == "needs-work" {
		would = "mark needs-work on #"
	}
	return prEach(ids, func(id string) error {
		// The server refuses a review of your own PR with a message-less 400
		// (observed), so the author is checked on the PR read, dry run included.
		var pr map[string]any
		if err := cl.Get(repoBase+"/pull-requests/"+id, nil, &pr); err != nil {
			return err
		}
		if an, as := str(pr, "author", "user", "name"), str(pr, "author", "user", "slug"); strings.EqualFold(an, user) || (as != "" && strings.EqualFold(as, slug)) {
			return errors.New("you are the author; you can't review your own PR")
		}
		if !c.apply {
			return c.would(would + id)
		}
		var out map[string]any
		if err := cl.Put(repoBase+"/pull-requests/"+id+"/participants/"+url.PathEscape(slug), body, &out); err != nil {
			return err
		}
		return prDone(c, past+" #"+id, out)
	})
}

// ---- reviewers ----

// prCand is one user to add: the name to send, and copied, the user map of a
// source PR's reviewer (nil for a user typed on the command line).
type prCand struct {
	name   string
	copied map[string]any
}

// prReviewerUsers returns the user maps of the PR's reviewers[].
func prReviewerUsers(pr map[string]any) []map[string]any {
	var us []map[string]any
	for _, r := range prSlice(pr, "reviewers") {
		if u, ok := r["user"].(map[string]any); ok {
			us = append(us, u)
		}
	}
	return us
}

// prFindUser returns the user whose name or slug is u, ignoring case, or nil.
func prFindUser(users []map[string]any, u string) map[string]any {
	for _, x := range users {
		if strings.EqualFold(str(x, "name"), u) || strings.EqualFold(str(x, "slug"), u) {
			return x
		}
	}
	return nil
}

// prMergeUsers lists the explicit users, then the copied ones, dropping
// repeats (ignoring case) and copied users without a name.
func prMergeUsers(explicit []string, copied []map[string]any) []prCand {
	var out []prCand
	seen := map[string]bool{}
	add := func(name string, cp map[string]any) {
		if k := strings.ToLower(name); name != "" && !seen[k] {
			seen[k] = true
			out = append(out, prCand{name, cp})
		}
	}
	for _, u := range explicit {
		add(u, nil)
	}
	for _, u := range copied {
		add(str(u, "name"), u)
	}
	return out
}

// prReviewerErr is the per-user text of a failed write. A 404 without a JSON
// message would read "PR N not found" through client.Error, but the PR was just
// read, so it means the user.
func prReviewerErr(u string, err error) string {
	var ae *client.Error
	if errors.As(err, &ae) {
		if len(ae.Messages) > 0 {
			return u + ": " + strings.Join(ae.Messages, "; ")
		}
		if ae.Status == 404 {
			return u + ": not found (no such user?)"
		}
	}
	return u + ": " + err.Error()
}

// prReviewerSet is pr reviewer add (add=true) and remove. It reads the PR once,
// decides every user locally (already a reviewer, the author, not a reviewer),
// then sends the writes one at a time: POST .../participants {user, role} or
// DELETE .../participants/{slug}, with the slug taken from reviewers[]. A failing
// user is reported at the end and does not stop the rest. Under --json/--raw the
// per-user lines go to stderr and stdout is the PR's reviewers, read again after
// a write (a removed user stays a participant, so reviewers[] is the answer).
func prReviewerSet(args []string, add bool) error {
	group := "pr reviewer remove"
	if add {
		group = "pr reviewer add"
	}
	fs, c := newFlags(group)
	applyFlag(fs, c)
	var fromPR *string
	if add {
		fromPR = fs.String("from-pr", "", "copy this PR's reviewers (same repo)")
	}
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	proj, slug, rest, err := repoArg(pos)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("expected a PR ID")
	}
	id, err := prID(rest[0], "PR ID")
	if err != nil {
		return err
	}
	src := ""
	if fromPR != nil && *fromPR != "" {
		if src, err = prID(*fromPR, "PR ID"); err != nil {
			return err
		}
		if src == id {
			return usageError("--from-pr is the PR itself")
		}
	}
	if len(rest) == 1 && src == "" {
		if add {
			return usageError(group + " needs at least one USER or --from-pr")
		}
		return usageError(group + " needs at least one USER")
	}
	base := repo{proj, slug}.base() + "/pull-requests/" + id
	cl, err := c.client()
	if err != nil {
		return err
	}
	var pr map[string]any
	if err := cl.Get(base, nil, &pr); err != nil {
		return err
	}
	var copied []map[string]any
	if src != "" {
		var sp map[string]any
		if err := cl.Get(repo{proj, slug}.base()+"/pull-requests/"+src, nil, &sp); err != nil {
			return err
		}
		copied = prReviewerUsers(sp)
	}
	cands := prMergeUsers(rest[1:], copied)
	if len(cands) == 0 {
		return errors.New("PR #" + src + " has no reviewers to copy")
	}
	revs := prReviewerUsers(pr)
	author := map[string]any{"name": str(pr, "author", "user", "name"), "slug": str(pr, "author", "user", "slug")}
	var errs []error
	var fails []string
	var planned []string // users a dry run would add or remove
	wrote := false
	for _, cd := range cands {
		u := cd.name
		found := prFindUser(revs, u)
		switch {
		case add && found != nil:
			prNoop(c, u+" already a reviewer", nil)
		case add && prFindUser([]map[string]any{author}, u) != nil:
			prNoop(c, u+" is the author", nil)
		case !add && found == nil:
			prNoop(c, u+" not a reviewer", nil)
		case add && cd.copied != nil && cd.copied["active"] == false:
			warn("skipped " + u + " (inactive)")
		case !c.apply:
			planned = append(planned, u)
		case add:
			wrote = true
			var out map[string]any
			body := map[string]any{"user": map[string]any{"name": u}, "role": "REVIEWER"}
			if err := cl.Post(base+"/participants", body, &out); err != nil {
				errs = append(errs, err)
				fails = append(fails, prReviewerErr(u, err))
				continue
			}
			nu, _ := out["user"].(map[string]any)
			if nu == nil {
				nu = map[string]any{"name": u}
			}
			revs = append(revs, nu)
			prStep(c, "added "+u)
		default:
			wrote = true
			key := str(found, "slug")
			if key == "" {
				key = str(found, "name")
			}
			if err := cl.Delete(base+"/participants/"+url.PathEscape(key), nil, nil); err != nil {
				errs = append(errs, err)
				fails = append(fails, prReviewerErr(u, err))
				continue
			}
			for i, x := range revs {
				if x["name"] == found["name"] && x["slug"] == found["slug"] {
					revs = append(revs[:i:i], revs[i+1:]...)
					break
				}
			}
			prStep(c, "removed "+u)
		}
	}
	if len(planned) > 0 {
		verb, prep := "remove", "from"
		if add {
			verb, prep = "add", "to"
		}
		noun := "reviewers"
		if len(planned) == 1 {
			noun = "reviewer"
		}
		return c.would(verb + " " + noun + " " + strings.Join(planned, ", ") + " " + prep + " #" + id)
	}
	var rerr error
	if c.json {
		after := pr
		if wrote {
			after = nil
			rerr = cl.Get(base, nil, &after)
		}
		if rerr == nil {
			list, _ := after["reviewers"].([]any)
			if list == nil {
				list = []any{}
			}
			if err := c.printJSON(list); err != nil {
				return err
			}
		}
	}
	if len(errs) > 0 {
		msg := "reviewer changes failed: " + strings.Join(fails, "; ")
		if rerr != nil {
			msg += "; reading the reviewers again failed: " + rerr.Error()
		}
		return prWrapErr(msg, errors.Join(errs...))
	}
	return rerr
}

// prGet reads a PR (its version and state decide a merge or decline).
func prGet(cl *client.Client, base string) (map[string]any, error) {
	var pr map[string]any
	if err := cl.Get(base, nil, &pr); err != nil {
		return nil, err
	}
	return pr, nil
}

// prFlagSet reports whether the flag --name was given on the command line, even with an empty value.
func prFlagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

func prMerge(args []string) error {
	fs, c := newFlags("pr merge")
	applyFlag(fs, c)
	strategy := fs.String("strategy", "", "merge strategy ID (e.g. squash, no-ff)")
	msg := fs.String("message", "", "merge commit message")
	bypass := fs.Bool("bypass-queue", false, "merge at once, skipping the merge queue (needs repo admin)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		val  *string
	}{{"strategy", strategy}, {"message", msg}} {
		if prFlagSet(fs, f.name) && *f.val == "" {
			return usageError("--" + f.name + " can't be empty")
		}
	}
	repoBase, ids, err := prBatch(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	body := map[string]any{}
	if *strategy != "" {
		body["strategyId"] = *strategy
	}
	if *msg != "" {
		body["message"] = *msg
	}
	if *bypass {
		body["bypassMergeQueue"] = true
	}
	return prEach(ids, func(id string) error {
		base := repoBase + "/pull-requests/" + id
		pr, err := prGet(cl, base)
		if err != nil {
			return err
		}
		switch str(pr, "state") {
		case "MERGED":
			return prNoop(c, "#"+id+" already merged", pr)
		case "DECLINED":
			return fmt.Errorf("#%s is declined; cannot merge", id)
		}
		if !c.apply {
			what := "merge #" + id + " into " + prRef(pr, "toRef")
			if *strategy != "" {
				what += " (" + *strategy + ")"
			}
			if *bypass {
				what += ", bypassing the merge queue"
			}
			return c.would(what)
		}
		var out map[string]any
		if err := cl.Do("POST", base+"/merge", url.Values{"version": {str(pr, "version")}}, body, &out); err != nil {
			return prDiagnoseMerge(cl, base, id, prRef(pr, "toRef"), *bypass, err)
		}
		if q, _ := prMap(out, "properties")["isQueued"].(bool); q && str(out, "state") == "OPEN" {
			return prDone(c, "queued #"+id+" (merge queue)", out) // the queue merges it later
		}
		if st := str(out, "state"); st != "MERGED" {
			if st == "" {
				st = "no state"
			}
			return fmt.Errorf("#%s is not merged: the server answered %s", id, st)
		}
		return prDone(c, "merged #"+id, out)
	})
}

// prDiagnoseReviewers explains the message-less 409 a create gets for a reviewer that does
// not exist (10.2.9): each explicit reviewer is looked up, and the unknown ones are named.
// Copied reviewers are real users, and the author given as a reviewer is dropped by the
// server without an error. If every user exists, or a lookup fails, the error stays.
func prDiagnoseReviewers(cl *client.Client, cands []prCand, err error) error {
	var ae *client.Error
	if !errors.As(err, &ae) || ae.Status != 409 || len(ae.Messages) > 0 {
		return err
	}
	var missing []string
	for _, cd := range cands {
		if cd.copied != nil {
			continue
		}
		vals, _, lerr := cl.GetPaged(client.API+"/users", url.Values{"filter": {cd.name}}, 100, 0)
		if lerr != nil {
			return err
		}
		found := false
		for _, v := range vals {
			u := decode(v)
			if strings.EqualFold(str(u, "name"), cd.name) || strings.EqualFold(str(u, "slug"), cd.name) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, cd.name)
		}
	}
	if len(missing) == 0 {
		return err
	}
	return prWrapErr("no such user: "+strings.Join(missing, ", "), err)
}

// prDiagnoseMerge explains a failed merge POST; the proxy replaces the server's
// message (observed on the playground), so it asks the server why. A message-less
// 401/403 on --bypass-queue with a working token is the missing repo admin right; a
// 409 is read through GET .../merge: a conflict (with the target or with a PR ahead in
// the merge queue) or the vetoes' summaryMessage (a bypass does not skip required
// builds). Any other error comes back unchanged.
func prDiagnoseMerge(cl *client.Client, base, id, target string, bypass bool, err error) error {
	var ae *client.Error
	if !errors.As(err, &ae) {
		return err
	}
	switch {
	case (ae.Status == 401 || ae.Status == 403) && bypass && ae.User != "" && len(ae.Messages) == 0:
		return prWrapErr("forbidden: bypassing the merge queue needs repo admin", err)
	case ae.Status == 409 && len(ae.Messages) == 0:
		var m map[string]any
		if cl.Get(base+"/merge", nil, &m) != nil {
			return err
		}
		var msgs []string
		for _, v := range prSlice(m, "vetoes") {
			if t := str(v, "summaryMessage"); t != "" {
				msgs = append(msgs, t)
			}
		}
		switch {
		case m["conflicted"] == true:
			return prWrapErr("#"+id+" conflicts with "+target+" or with a PR ahead of it in the merge queue", err)
		case len(msgs) > 0:
			return prWrapErr("can't merge #"+id+": "+strings.Join(msgs, "; "), err)
		}
	}
	return err
}

// prQueueDuration renders mergeQueueDurationMs: "150ms", "32s", "2m10s".
func prQueueDuration(ms float64) string {
	d := time.Duration(ms * float64(time.Millisecond))
	if d < time.Second {
		return strconv.Itoa(int(ms)) + "ms"
	}
	return d.Round(time.Second).String()
}

func prDecline(args []string) error {
	fs, c := newFlags("pr decline")
	applyFlag(fs, c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	repoBase, ids, err := prBatch(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	return prEach(ids, func(id string) error {
		base := repoBase + "/pull-requests/" + id
		pr, err := prGet(cl, base)
		if err != nil {
			return err
		}
		switch str(pr, "state") {
		case "DECLINED":
			return prNoop(c, "#"+id+" already declined", pr)
		case "MERGED":
			return fmt.Errorf("#%s is merged; cannot decline", id)
		}
		if !c.apply {
			return c.would("decline #" + id)
		}
		var out map[string]any
		if err := cl.Do("POST", base+"/decline", url.Values{"version": {str(pr, "version")}}, map[string]any{}, &out); err != nil {
			return err
		}
		return prDone(c, "declined #"+id, out)
	})
}

var prEmoticonRe = regexp.MustCompile(`^[a-z0-9_+-]+$`)

// prReactionSet is pr reaction add|remove: it reads the comment (properties.reactions[]),
// then PUTs or DELETEs the reaction on the comment-likes endpoint. The server is idempotent
// either way (observed on the playground), so the read only buys the nothing-to-do message.
func prReactionSet(args []string, add bool) error {
	group := "pr reaction remove"
	if add {
		group = "pr reaction add"
	}
	fs, c := newFlags(group)
	applyFlag(fs, c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	proj, slug, rest, err := repoArgN(pos, 3)
	if err != nil {
		return err
	}
	id, err := prID(rest[0], "PR ID")
	if err != nil {
		return err
	}
	cid, err := prID(rest[1], "comment ID")
	if err != nil {
		return err
	}
	emo := rest[2]
	if !prEmoticonRe.MatchString(emo) {
		return usageError("EMOTICON is a shortcut such as thumbsup, heart or +1 (lower case letters, digits, _ + -)")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	base := repo{proj, slug}.base() + "/pull-requests/" + id
	var cm map[string]any
	if err := cl.Get(base+"/comments/"+cid, nil, &cm); err != nil {
		return err
	}
	me, err := cl.Username()
	if err != nil {
		return err
	}
	has := false
	for _, r := range prReactions(cm) {
		if r.name == emo {
			for _, u := range r.users {
				has = has || strings.EqualFold(u, me)
			}
		}
	}
	switch {
	case add && has:
		return prNoop(c, "you already reacted "+emo+" on #"+cid, cm)
	case !add && !has:
		return prNoop(c, "you have no "+emo+" reaction on #"+cid, cm)
	}
	if !c.apply {
		if add {
			return c.would("react " + emo + " on #" + cid)
		}
		return c.would("remove " + emo + " from #" + cid)
	}
	path := strings.Replace(base, client.API, "/rest/comment-likes/latest", 1) + "/comments/" + cid + "/reactions/" + emo
	if !add {
		if err := cl.Delete(path, nil, nil); err != nil {
			return err
		}
		return prDone(c, "removed "+emo+" from #"+cid, nil)
	}
	var out map[string]any
	if err := cl.Put(path, nil, &out); err != nil {
		return prDiagnoseEmoticon(cl, emo, err)
	}
	return prDone(c, "reacted "+emo+" on #"+cid, out)
}

// prDiagnoseEmoticon turns the 400 of an unknown shortcut (the proxy strips the message)
// into "unknown emoticon x; try a, b, c" from the server's emoticon search.
func prDiagnoseEmoticon(cl *client.Client, emo string, err error) error {
	var ae *client.Error
	if !errors.As(err, &ae) || ae.Status != 400 {
		return err
	}
	msg := "unknown emoticon " + emo
	if data, serr := cl.Raw("GET", "/rest/emoticons/latest/search", url.Values{"query": {emo}}, nil); serr == nil {
		if names := prEmoticonNames(data); len(names) > 0 {
			msg += "; try " + strings.Join(names[:min(3, len(names))], ", ")
		}
	}
	return prWrapErr(msg, err)
}

// prEmoticonNames reads the shortcuts of the emoticon search answer. Its shape was not
// seen live, so a bare array and {"values":[...]} are both accepted, and an item may be
// a string, {"shortcut"} or {"emoticon":{"shortcut"}}.
func prEmoticonNames(data []byte) []string {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	items, _ := v.([]any)
	if m, ok := v.(map[string]any); ok {
		items, _ = m["values"].([]any)
	}
	var out []string
	for _, it := range items {
		switch x := it.(type) {
		case string:
			out = append(out, x)
		case map[string]any:
			if n := str(x, "shortcut"); n != "" {
				out = append(out, n)
			} else if n := str(x, "emoticon", "shortcut"); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}
