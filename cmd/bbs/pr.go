package main

import (
	"flag"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "pr", order: 40, usage: `pr list [PROJ/repo] [--state OPEN|MERGED|DECLINED|ALL] [--author USER] [--at BRANCH]   ID, AUTHOR, FROM>TO, REVIEW, UPDATED, TITLE
pr list --role author|reviewer|participant [--state S]   dashboard across repos (no repo arg; adds REPO column)
pr view [PROJ/repo] ID                   key: value lines (incl. merge status), then description
pr diff [PROJ/repo] ID [--path P] [--context N] [--stat]   unified diff as a/ b/ paths; --stat = per-file +/-
pr changes [PROJ/repo] ID                TYPE PATH (MOVE a -> b)
pr comments [PROJ/repo] ID [--all]       threads: #id author date [path:line] [TASK OPEN|RESOLVED]: text; --all adds approvals etc.
pr commits [PROJ/repo] ID                HASH, DATE, AUTHOR, MESSAGE
pr create [PROJ/repo] --from BRANCH --title T [--to BRANCH] [--description D] [--reviewer USER]... [--draft]   (write)
pr comment [PROJ/repo] ID --body B [--file PATH --line N [--line-type ADDED|REMOVED|CONTEXT]] [--reply ID] [--task]   (write)
pr approve|unapprove|needs-work [PROJ/repo] ID   (write)
pr merge [PROJ/repo] ID [--strategy ID] [--message M]   (write)
pr decline [PROJ/repo] ID                (write)`, run: prMain})
}

func prMain(args []string) error {
	return dispatch("pr", subs{
		"list": prList, "view": prView, "diff": prDiff, "changes": prChanges,
		"comments": prComments, "commits": prCommits,
		"create": prCreate, "comment": prComment,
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

func prBase(proj, slug string) string {
	return client.API + "/projects/" + url.PathEscape(proj) + "/repos/" + url.PathEscape(slug)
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
	id = strings.TrimPrefix(rest[0], "#")
	if n, e := strconv.Atoi(id); e != nil || n <= 0 {
		return "", "", usageError("invalid PR ID " + rest[0])
	}
	return prBase(proj, slug) + "/pull-requests/" + id, id, nil
}

// prAll makes --limit default to "all" unless the user set it.
func prAll(fs *flag.FlagSet, pg *paging) {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "limit" {
			set = true
		}
	})
	if !set {
		pg.limit = 0
	}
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
	return t
}

// ---- list ----

func prList(args []string) error {
	fs, c := newFlags("pr list")
	pg := pageFlags(fs)
	state := fs.String("state", "OPEN", "OPEN|MERGED|DECLINED|ALL")
	author := fs.String("author", "", "filter by author username")
	at := fs.String("at", "", "target branch")
	role := fs.String("role", "", "author|reviewer|participant: your PRs across all repos (dashboard)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	*state = strings.ToUpper(*state)
	if *state != "OPEN" && *state != "MERGED" && *state != "DECLINED" && *state != "ALL" {
		return usageError("--state must be OPEN, MERGED, DECLINED or ALL")
	}
	var path string
	q := url.Values{}
	dash := *role != ""
	if dash {
		r := strings.ToUpper(*role)
		if r != "AUTHOR" && r != "REVIEWER" && r != "PARTICIPANT" {
			return usageError("--role must be author, reviewer or participant")
		}
		if len(pos) > 0 || *author != "" || *at != "" {
			return usageError("--role (dashboard) takes no repo, --author or --at")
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
		path = prBase(proj, slug) + "/pull-requests"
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
	if err := cl.Get(base, nil, &pr); err != nil {
		return err
	}
	var merge map[string]any
	if str(pr, "state") == "OPEN" {
		if err := cl.Get(base+"/merge", nil, &merge); err != nil {
			merge = nil // merge info is best-effort
		}
	}
	if c.json {
		if merge != nil && !c.raw {
			pr["merge"] = merge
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
		"from", prRef(pr, "fromRef"), "to", prRef(pr, "toRef"),
		"created", day(prMillis(pr, "createdDate")), "updated", day(prMillis(pr, "updatedDate")),
		"reviewers", strings.Join(revs, ","))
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
	ctx := fs.Int("context", -1, "context lines (default server: 10)")
	stat := fs.Bool("stat", false, "only per-file +/- counts")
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
	ep := base + ".diff"
	if p := cleanPath(*path); p != "" {
		ep = base + "/diff/" + escPath(p) // server-side single-file text diff
	}
	q := url.Values{}
	if *ctx >= 0 {
		q.Set("contextLines", strconv.Itoa(*ctx))
	}
	text, err := cl.GetPlain(ep, q)
	if err != nil {
		return err
	}
	text = prRewriteDiff(text)
	if *stat {
		fmt.Print(prDiffStat(text))
		return nil
	}
	if text == "" {
		if p := cleanPath(*path); p != "" {
			fmt.Printf("(no diff for %s; paths are repo-relative, see 'bbs pr changes')\n", p)
			return nil
		}
		fmt.Println("(no diff)")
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

func formatStat(files []fstat) string {
	if len(files) == 0 {
		return "(no diff)\n"
	}
	var b strings.Builder
	ta, td := 0, 0
	for _, f := range files {
		fmt.Fprintf(&b, "+%d -%d %s\n", f.add, f.d, f.path)
		ta += f.add
		td += f.d
	}
	fmt.Fprintf(&b, "%d files, +%d -%d\n", len(files), ta, td)
	return b.String()
}

func prDiffStat(text string) string {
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
	return formatStat(files)
}

// ---- changes ----

func prChanges(args []string) error {
	fs, c := newFlags("pr changes")
	pg := pageFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	prAll(fs, pg)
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
	if len(vals) == 0 {
		fmt.Println("(none)")
	}
	for _, v := range vals {
		m := decode(v)
		p := str(m, "path", "toString")
		if src := str(m, "srcPath", "toString"); src != "" {
			p = src + " -> " + p
		}
		fmt.Println(str(m, "type") + " " + p)
	}
	moreHint(next)
	return nil
}

// ---- commits ----

func prCommits(args []string) error {
	fs, c := newFlags("pr commits")
	pg := pageFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	prAll(fs, pg)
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
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		h := str(m, "id")
		if len(h) > 11 {
			h = h[:11]
		}
		rows = append(rows, []string{h, day(prMillis(m, "authorTimestamp")), str(m, "author", "name"), trim(str(m, "message"), 100)})
	}
	printTSV([]string{"HASH", "DATE", "AUTHOR", "MESSAGE"}, rows)
	moreHint(next)
	return nil
}

// ---- comments ----

type prEvent struct {
	ts   int64
	text string
}

func prComments(args []string) error {
	fs, c := newFlags("pr comments")
	pg := pageFlags(fs)
	all := fs.Bool("all", false, "include approvals, rescopes, merges, ...")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	prAll(fs, pg)
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	vals, next, err := cl.GetPaged(base+"/activities", nil, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	acts := make([]map[string]any, len(vals))
	nested := map[string]bool{}
	anchors := map[string]map[string]any{} // from any activity of the comment (edits may omit it)
	for i, v := range vals {
		acts[i] = decode(v)
		var walk func(cm map[string]any)
		walk = func(cm map[string]any) {
			for _, r := range prSlice(cm, "comments") {
				nested[str(r, "id")] = true
				walk(r)
			}
		}
		walk(prMap(acts[i], "comment"))
		if an := prMap(acts[i], "commentAnchor"); an != nil {
			if id := str(prMap(acts[i], "comment"), "id"); id != "" && anchors[id] == nil {
				anchors[id] = an
			}
		}
	}
	// activities arrive newest first: the first sighting of a comment id is its
	// latest state (edits) or its deletion; later sightings are skipped.
	seen := map[string]bool{}
	var events []prEvent
	for _, a := range acts {
		action := str(a, "action")
		if action != "COMMENTED" {
			if *all {
				events = append(events, prEvent{prMillis(a, "createdDate"), prActivityLine(a)})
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
		events = append(events, prEvent{prMillis(cm, "createdDate"), strings.TrimRight(b.String(), "\n")})
	}
	if len(events) == 0 {
		fmt.Println("(none)")
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].ts < events[j].ts })
	for _, e := range events {
		fmt.Println(e.text)
	}
	moreHint(next)
	return nil
}

func prActivityLine(a map[string]any) string {
	s := "- " + day(prMillis(a, "createdDate")) + " " + str(a, "action") + " " + str(a, "user", "name")
	switch str(a, "action") {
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

// prWriteComment renders a comment and its replies. The anchor of an inline
// comment lives on the activity (commentAnchor), not on the comment itself.
func prWriteComment(b *strings.Builder, cm map[string]any, depth int, anchor map[string]any) {
	ind := strings.Repeat("  ", depth)
	head := ind + "#" + str(cm, "id") + " " + str(cm, "author", "name") + " " + day(prMillis(cm, "createdDate"))
	if anchor == nil {
		anchor = prMap(cm, "anchor")
	}
	if anchor != nil {
		loc := str(anchor, "path")
		if l := str(anchor, "line"); l != "" {
			loc += ":" + l
		}
		if loc != "" {
			if str(anchor, "fileType") == "FROM" {
				loc += " (old)" // line refers to the pre-change file
			}
			if o, _ := anchor["orphaned"].(bool); o {
				loc += " (outdated)"
			}
			head += " " + loc
		}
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

func prBranch(b string) string {
	if strings.HasPrefix(b, "refs/") {
		return b
	}
	return "refs/heads/" + b
}

func prCreate(args []string) error {
	fs, c := newFlags("pr create")
	from := fs.String("from", "", "source branch")
	to := fs.String("to", "", "target branch (default: repo default branch)")
	title := fs.String("title", "", "title")
	desc := fs.String("description", "", "description")
	draft := fs.Bool("draft", false, "create as draft")
	var reviewers prMulti
	fs.Var(&reviewers, "reviewer", "reviewer username (repeatable)")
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
	cl, err := c.client()
	if err != nil {
		return err
	}
	base := prBase(proj, slug)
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
	if *desc != "" {
		body["description"] = *desc
	}
	if *draft {
		body["draft"] = true
	}
	if len(reviewers) > 0 {
		var rs []any
		for _, r := range reviewers {
			rs = append(rs, map[string]any{"user": map[string]any{"name": r}})
		}
		body["reviewers"] = rs
	}
	var out map[string]any
	if err := cl.Post(base+"/pull-requests", body, &out); err != nil {
		return err
	}
	href := ""
	if l := prSlice(prMap(out, "links"), "self"); len(l) > 0 {
		href = str(l[0], "href")
	}
	return prDone(c, strings.TrimSpace("created #"+str(out, "id")+" "+href), out)
}

func prComment(args []string) error {
	fs, c := newFlags("pr comment")
	text := fs.String("body", "", "comment text")
	file := fs.String("file", "", "file path for an inline comment")
	line := fs.Int("line", 0, "line number for an inline comment")
	lt := fs.String("line-type", "ADDED", "ADDED|REMOVED|CONTEXT")
	reply := fs.Int("reply", 0, "reply to this comment ID")
	task := fs.Bool("task", false, "make it a task (severity BLOCKER)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, _, err := prWhich(pos)
	if err != nil {
		return err
	}
	if *text == "" {
		return usageError("pr comment needs --body")
	}
	if (*file == "") != (*line == 0) {
		return usageError("--file and --line go together")
	}
	body := map[string]any{"text": *text}
	if *file != "" {
		t := strings.ToUpper(*lt)
		if t != "ADDED" && t != "REMOVED" && t != "CONTEXT" {
			return usageError("--line-type must be ADDED, REMOVED or CONTEXT")
		}
		ft := "TO"
		if t == "REMOVED" {
			ft = "FROM"
		}
		body["anchor"] = map[string]any{"path": *file, "line": *line, "lineType": t, "fileType": ft, "diffType": "EFFECTIVE"}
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
	var out map[string]any
	if err := cl.Post(base+"/comments", body, &out); err != nil {
		return err
	}
	return prDone(c, "commented #"+str(out, "id"), out)
}

func prReview(name, status, past string, args []string) error {
	fs, c := newFlags("pr " + name)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, id, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	user, err := cl.Username()
	if err != nil {
		return err
	}
	slug := user
	var u map[string]any
	if err := cl.Get(client.API+"/users/"+url.PathEscape(user), nil, &u); err == nil && str(u, "slug") != "" {
		slug = str(u, "slug")
	}
	body := map[string]any{"user": map[string]any{"name": user}, "approved": status == "APPROVED", "status": status}
	var out map[string]any
	if err := cl.Put(base+"/participants/"+url.PathEscape(slug), body, &out); err != nil {
		return err
	}
	return prDone(c, past+" #"+id, out)
}

// prVersion fetches the PR's current version for optimistic locking.
func prVersion(cl *client.Client, base string) (string, error) {
	var pr map[string]any
	if err := cl.Get(base, nil, &pr); err != nil {
		return "", err
	}
	return str(pr, "version"), nil
}

func prMerge(args []string) error {
	fs, c := newFlags("pr merge")
	strategy := fs.String("strategy", "", "merge strategy ID (e.g. squash, no-ff)")
	msg := fs.String("message", "", "merge commit message")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, id, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ver, err := prVersion(cl, base)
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
	var out map[string]any
	if err := cl.Do("POST", base+"/merge", url.Values{"version": {ver}}, body, &out); err != nil {
		return err
	}
	return prDone(c, "merged #"+id, out)
}

func prDecline(args []string) error {
	fs, c := newFlags("pr decline")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	base, id, err := prWhich(pos)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ver, err := prVersion(cl, base)
	if err != nil {
		return err
	}
	var out map[string]any
	if err := cl.Do("POST", base+"/decline", url.Values{"version": {ver}}, map[string]any{}, &out); err != nil {
		return err
	}
	return prDone(c, "declined #"+id, out)
}
