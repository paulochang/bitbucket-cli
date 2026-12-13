package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "commit", order: 60, usage: "commit list [PROJ/repo] [--branch REF] [--since REF] [--path P] [--no-merges]   HASH, DATE, AUTHOR, MESSAGE\n" +
		"commit view [PROJ/repo] HASH          header lines, then changed files as 'TYPE PATH'\n" +
		"commit diff [PROJ/repo] HASH [--path P] [--context N | --shortstat]   unified diff vs first parent; --shortstat = totals only", run: commitMain})
	register(cmd{name: "compare", order: 61, usage: "compare [PROJ/repo] --from BASE --to TIP [--commits|--files|--stat|--shortstat [--path P]|--diff [--path P] [--context N]]   commits+files (default, each capped at --limit; page one with --commits/--files --start N), per-file +/- counts (--stat, like pr diff --stat), totals only (--shortstat), or unified diff of what TIP adds over BASE", run: compareMain})
}

func commitMain(args []string) error {
	return dispatch("commit", subs{"list": commitList, "view": commitView, "diff": commitDiff}, args)
}

func authorName(m map[string]any) string {
	n := str(m, "author", "name")
	if n == "" {
		n = str(m, "author", "displayName")
	}
	return trim(n, 24)
}

func commitRows(vals []json.RawMessage) [][]string {
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		var ms int64
		fmt.Sscan(str(m, "authorTimestamp"), &ms)
		msg, _ := m["message"].(string)
		msg, _, _ = strings.Cut(msg, "\n")
		rows = append(rows, []string{short(str(m, "id")), day(ms), authorName(m), trim(msg, 100)})
	}
	return rows
}

func commitList(args []string) error {
	fs, c := newFlags("commit list")
	pg := pageFlags(fs)
	branch := fs.String("branch", "", "list commits reachable from this ref (default: default branch)")
	since := fs.String("since", "", "exclude commits reachable from this ref")
	path := fs.String("path", "", "only commits touching this path")
	noMerges := fs.Bool("no-merges", false, "exclude merge commits")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, _, err := repoOf(pos, 0)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	q := url.Values{}
	if *branch != "" {
		q.Set("until", *branch)
	}
	if *since != "" {
		q.Set("since", *since)
	}
	if *path != "" {
		q.Set("path", cleanPath(*path))
	}
	if *noMerges {
		q.Set("merges", "exclude")
	}
	vals, next, err := cl.GetPaged(r.base()+"/commits", q, pg.limit, pg.start)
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

func parentIDs(m map[string]any) []string {
	var ids []string
	ps, _ := m["parents"].([]any)
	for _, p := range ps {
		if pm, ok := p.(map[string]any); ok {
			ids = append(ids, str(pm, "id"))
		}
	}
	return ids
}

// firstParentQuery is needed because the commit changes/diff endpoints on this
// server return nothing unless `since` names the parent to diff against.
func firstParentQuery(m map[string]any) url.Values {
	q := url.Values{}
	if ps := parentIDs(m); len(ps) > 0 {
		q.Set("since", ps[0])
	}
	return q
}

func commitView(args []string) error {
	fs, c := newFlags("commit view")
	pg := pageFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, rest, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	cm, err := getCommit(cl, r, rest[0])
	if err != nil {
		return err
	}
	id := str(cm, "id")
	vals, next, err := cl.GetPaged(r.base()+"/commits/"+id+"/changes", firstParentQuery(cm), pg.limit, pg.start)
	if err != nil {
		return err
	}
	if c.json || c.raw {
		out := map[string]any{"commit": cm}
		changes := []any{}
		for _, v := range vals {
			changes = append(changes, decode(v))
		}
		out["changes"] = changes
		if err := c.printJSON(out); err != nil {
			return err
		}
		moreHint(next)
		return nil
	}
	var ms int64
	fmt.Sscan(str(cm, "authorTimestamp"), &ms)
	author := str(cm, "author", "name")
	var ps []string
	for _, p := range parentIDs(cm) {
		ps = append(ps, short(p))
	}
	kv("commit", short(id), "author", author, "date", day(ms), "parents", strings.Join(ps, " "))
	// message keeps its newlines: str() would flatten them
	if msg, _ := cm["message"].(string); msg != "" {
		fmt.Printf("message:\n%s\n", strings.TrimRight(msg, "\n"))
	}
	if len(vals) > 0 {
		fmt.Println()
	}
	printChanges(vals, "files")
	moreHint(next)
	return nil
}

// printChanges prints "TYPE PATH" lines (noResults if empty); the caller prints any more-hint.
func printChanges(vals []json.RawMessage, part ...string) {
	if len(vals) == 0 {
		noResults(part...)
		return
	}
	for _, v := range vals {
		m := decode(v)
		line := str(m, "type") + " " + str(m, "path", "toString")
		if src := str(m, "srcPath", "toString"); src != "" {
			line += " (from " + src + ")"
		}
		fmt.Println(line)
	}
}

func commitDiff(args []string) error {
	fs, c := newFlags("commit diff")
	path := fs.String("path", "", "restrict to one file")
	ctx := fs.Int("context", 3, "context lines")
	short := fs.Bool("shortstat", false, "totals only")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *short {
		ctxSet := false
		fs.Visit(func(f *flag.Flag) { ctxSet = ctxSet || f.Name == "context" })
		if ctxSet {
			return usageError("commit diff: --shortstat can't be combined with --context")
		}
	}
	r, rest, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	cm, err := getCommit(cl, r, rest[0])
	if err != nil {
		return err
	}
	q := firstParentQuery(cm)
	if *short {
		ep := r.base() + "/commits/" + str(cm, "id") + "/diff-stats-summary"
		if p := cleanPath(*path); p != "" {
			ep += "/" + escPath(p)
		}
		return printShortstat(c, cl, ep, q)
	}
	q.Set("contextLines", strconv.Itoa(*ctx))
	ep := r.base() + "/commits/" + str(cm, "id") + "/diff"
	if p := cleanPath(*path); p != "" {
		ep += "/" + escPath(p)
	}
	if !c.json && !c.raw {
		// plain-text variant: smaller than JSON and needs no rendering
		text, err := cl.GetPlain(ep, q)
		var ae *client.Error
		if err == nil {
			text = prRewriteDiff(text)
			if strings.TrimSpace(text) == "" {
				if p := cleanPath(*path); p != "" {
					fmt.Printf("(no diff for %s; paths are repo-relative, see 'bbs commit view')\n", p)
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
		} else if !errors.As(err, &ae) || ae.Status != 406 {
			return err
		}
	}
	return printDiff(c, cl, ep, q)
}

// printDiff fetches a JSON diff (no text variant exists on this server) and prints it as a unified diff.
// --raw prints the server's body unchanged; --json prints the narrow diffResp
// (paths, hunks, line text), which is far leaner than the pruned full response.
func printDiff(c *common, cl *client.Client, ep string, q url.Values) error {
	var body json.RawMessage
	if err := cl.Get(ep, q, &body); err != nil {
		return err
	}
	if c.raw {
		fmt.Println(string(body))
		return nil
	}
	var d diffResp
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	if c.json {
		// already lean; prune would drop blank lines ("") and an empty diffs list
		return writeJSON(leanDiff(d))
	}
	n := renderDiff(os.Stdout, d)
	if n == 0 {
		noResults()
	}
	if d.Truncated {
		fmt.Fprintln(os.Stderr, "(diff truncated by server)")
	}
	return nil
}

func compareMain(args []string) error {
	fs, c := newFlags("compare")
	pg := pageFlags(fs)
	from := fs.String("from", "", "base ref/hash (required)")
	to := fs.String("to", "", "tip ref/hash (required)")
	stat := fs.Bool("stat", false, "changed files only")
	diff := fs.Bool("diff", false, "unified diff")
	short := fs.Bool("shortstat", false, "totals only")
	commitsOnly := fs.Bool("commits", false, "commits list only, paged with --limit/--start")
	filesOnly := fs.Bool("files", false, "changed-files list only, paged with --limit/--start")
	path := fs.String("path", "", "with --diff: restrict to one file")
	ctx := fs.Int("context", 3, "with --diff: context lines")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	ctxSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "context" {
			ctxSet = true
		}
	})
	if *short && ctxSet {
		return usageError("compare: --shortstat can't be combined with --context")
	}
	if !*diff && !*short && (*path != "" || ctxSet) {
		return usageError("compare: --path and --context need --diff (--path also works with --shortstat)")
	}
	if *from == "" || *to == "" {
		return usageError("compare: --from and --to are required")
	}
	modes := 0
	for _, m := range []bool{*stat, *diff, *short, *commitsOnly, *filesOnly} {
		if m {
			modes++
		}
	}
	if modes > 1 {
		return usageError("compare: --commits, --files, --stat, --shortstat and --diff are mutually exclusive")
	}
	// default mode shows two lists, which one --start cannot page
	if modes == 0 && pg.start != 0 {
		return usageError("compare: --start needs --commits or --files")
	}
	r, _, err := repoOf(pos, 0)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	// the API names are inverted vs. git: `from` is the tip, `to` the base.
	q := url.Values{"from": {*to}, "to": {*from}}
	cmp := r.base() + "/compare"
	if *short {
		ep := cmp + "/diff-stats-summary"
		if p := cleanPath(*path); p != "" {
			ep += "/" + escPath(p)
		}
		return printShortstat(c, cl, ep, q)
	}
	if *diff {
		q.Set("contextLines", strconv.Itoa(*ctx))
		ep := cmp + "/diff"
		if p := cleanPath(*path); p != "" {
			ep += "/" + escPath(p)
		}
		return printDiff(c, cl, ep, q)
	}
	if *stat {
		// +/- counts per file, same format as `pr diff --stat` (0 context keeps it small)
		q.Set("contextLines", "0")
		var d diffResp
		if err := cl.Get(cmp+"/diff", q, &d); err != nil {
			return err
		}
		stats := diffStats(d)
		if c.json || c.raw { // no server JSON form: --raw equals --json, like pr diff --stat
			rows := []map[string]any{}
			for _, f := range stats {
				rows = append(rows, map[string]any{"path": f.path, "added": f.add, "deleted": f.d})
			}
			if d.Truncated {
				fmt.Fprintln(os.Stderr, "(diff truncated by server: counts incomplete)")
			}
			return writeJSON(rows)
		}
		note := "(diff truncated by server: counts incomplete)"
		s := formatStat(stats)
		if d.Truncated && s != "" {
			// the summed totals are incomplete; the server's summary is not
			var sum diffSummary
			sq := url.Values{"from": q["from"], "to": q["to"]}
			if err := cl.Get(cmp+"/diff-stats-summary", sq, &sum); err == nil {
				s = formatStatLines(stats) + formatTotals(sum.Files, sum.Added, sum.Deleted)
				note = "(diff truncated by server: per-file counts incomplete, totals from the server)"
			}
		}
		if s != "" {
			fmt.Print(s)
		} else {
			noResults()
		}
		if d.Truncated {
			fmt.Fprintln(os.Stderr, note)
		}
		return nil
	}
	var commits, changes []json.RawMessage
	var cnext, next *int
	if !*filesOnly {
		if commits, cnext, err = cl.GetPaged(cmp+"/commits", q, pg.limit, pg.start); err != nil {
			return err
		}
	}
	if !*commitsOnly {
		if changes, next, err = cl.GetPaged(cmp+"/changes", q, pg.limit, pg.start); err != nil {
			return err
		}
	}
	switch {
	case *commitsOnly:
		if done, err := c.emitList(commits, cnext); done || err != nil {
			return err
		}
		printTSV([]string{"HASH", "DATE", "AUTHOR", "MESSAGE"}, commitRows(commits))
		moreHint(cnext)
		return nil
	case *filesOnly:
		if done, err := c.emitList(changes, next); done || err != nil {
			return err
		}
		printChanges(changes)
		moreHint(next)
		return nil
	}
	if c.json || c.raw {
		cs, fs := []any{}, []any{}
		for _, v := range commits {
			cs = append(cs, decode(v))
		}
		for _, v := range changes {
			fs = append(fs, decode(v))
		}
		out := map[string]any{"commits": cs, "changes": fs}
		if !c.raw { // prune each list on its own so an empty one stays []
			for k, l := range out {
				if p, ok := prune(l).([]any); ok {
					out[k] = p
				} else {
					out[k] = []any{}
				}
			}
		}
		if err := writeJSON(out); err != nil {
			return err
		}
		modeHint("--commits", cnext)
		modeHint("--files", next)
		return nil
	}
	// Both lists empty: a bare "no results" (stdout is empty). One empty: the
	// other prints and stderr names the missing part. A blank line separates
	// the lists only when both print.
	if len(commits) == 0 && len(changes) == 0 {
		noResults()
	} else {
		if len(commits) > 0 {
			printTSV([]string{"HASH", "DATE", "AUTHOR", "MESSAGE"}, commitRows(commits))
			modeHint("--commits", cnext)
		} else {
			noResults("commits")
		}
		if len(changes) > 0 {
			if len(commits) > 0 {
				fmt.Println()
			}
			printChanges(changes)
			modeHint("--files", next)
		} else {
			noResults("files")
		}
	}
	return nil
}

// modeHint prints "(more: --commits --start N)": the default compare output has
// two lists, so the hint names the single-list mode that pages the truncated one.
func modeHint(mode string, next *int) {
	if next != nil {
		fmt.Fprintf(os.Stderr, "(more: %s --start %d)\n", mode, *next)
	}
}

// --- unified diff rendering ---

type diffPath struct {
	ToString string `json:"toString"`
}

type diffResp struct {
	Diffs []struct {
		Source      *diffPath `json:"source"`
		Destination *diffPath `json:"destination"`
		Binary      bool      `json:"binary"`
		Hunks       []struct {
			Context         string `json:"context"`
			SourceLine      int    `json:"sourceLine"`
			SourceSpan      int    `json:"sourceSpan"`
			DestinationLine int    `json:"destinationLine"`
			DestinationSpan int    `json:"destinationSpan"`
			Segments        []struct {
				Type  string `json:"type"`
				Lines []struct {
					Line string `json:"line"`
				} `json:"lines"`
			} `json:"segments"`
		} `json:"hunks"`
	} `json:"diffs"`
	Truncated bool `json:"truncated"`
}

// leanDiff is the --json shape: lines as plain strings, false flags omitted.
type leanDiffFile struct {
	Source      string         `json:"source,omitempty"`
	Destination string         `json:"destination,omitempty"`
	Binary      bool           `json:"binary,omitempty"`
	Hunks       []leanDiffHunk `json:"hunks,omitempty"`
}

type leanDiffHunk struct {
	Context         string        `json:"context,omitempty"`
	SourceLine      int           `json:"sourceLine"`
	SourceSpan      int           `json:"sourceSpan"`
	DestinationLine int           `json:"destinationLine"`
	DestinationSpan int           `json:"destinationSpan"`
	Segments        []leanSegment `json:"segments,omitempty"`
}

type leanSegment struct {
	Type  string   `json:"type"`
	Lines []string `json:"lines"`
}

type leanDiffOut struct {
	Diffs     []leanDiffFile `json:"diffs"`
	Truncated bool           `json:"truncated,omitempty"`
}

func leanDiff(d diffResp) leanDiffOut {
	out := leanDiffOut{Diffs: []leanDiffFile{}, Truncated: d.Truncated}
	for _, f := range d.Diffs {
		lf := leanDiffFile{Binary: f.Binary}
		if f.Source != nil {
			lf.Source = f.Source.ToString
		}
		if f.Destination != nil {
			lf.Destination = f.Destination.ToString
		}
		for _, h := range f.Hunks {
			lh := leanDiffHunk{h.Context, h.SourceLine, h.SourceSpan, h.DestinationLine, h.DestinationSpan, nil}
			for _, sg := range h.Segments {
				ls := leanSegment{Type: sg.Type, Lines: []string{}}
				for _, l := range sg.Lines {
					ls.Lines = append(ls.Lines, l.Line)
				}
				lh.Segments = append(lh.Segments, ls)
			}
			lf.Hunks = append(lf.Hunks, lh)
		}
		out.Diffs = append(out.Diffs, lf)
	}
	return out
}

// diffName maps a server path to a/ or b/ form, normalizing src:// and dst:// prefixes.
func diffName(p *diffPath, side string) string {
	if p == nil || p.ToString == "" {
		return "/dev/null"
	}
	s := p.ToString
	for _, pre := range []string{"src://", "dst://"} {
		s = strings.TrimPrefix(s, pre)
	}
	return side + "/" + s
}

// diffStats counts added/removed lines per file of a JSON diff.
func diffStats(d diffResp) []fstat {
	var out []fstat
	for _, f := range d.Diffs {
		p := f.Destination
		if p == nil || p.ToString == "" {
			p = f.Source
		}
		st := fstat{path: strings.TrimPrefix(strings.TrimPrefix(diffName(p, "x"), "x/"), "/dev/null")}
		for _, h := range f.Hunks {
			for _, sg := range h.Segments {
				switch sg.Type {
				case "ADDED":
					st.add += len(sg.Lines)
				case "REMOVED":
					st.d += len(sg.Lines)
				}
			}
		}
		out = append(out, st)
	}
	return out
}

// renderDiff writes a compact unified diff and returns the number of file diffs.
func renderDiff(w io.Writer, d diffResp) int {
	for _, f := range d.Diffs {
		a, b := diffName(f.Source, "a"), diffName(f.Destination, "b")
		fmt.Fprintf(w, "--- %s\n+++ %s\n", a, b)
		if f.Binary {
			fmt.Fprintln(w, "(binary file differs)")
		}
		for _, h := range f.Hunks {
			head := fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.SourceLine, h.SourceSpan, h.DestinationLine, h.DestinationSpan)
			if h.Context != "" {
				head += " " + h.Context
			}
			fmt.Fprintln(w, head)
			for _, s := range h.Segments {
				pre := " "
				switch s.Type {
				case "ADDED":
					pre = "+"
				case "REMOVED":
					pre = "-"
				}
				for _, l := range s.Lines {
					fmt.Fprintln(w, pre+l.Line)
				}
			}
		}
	}
	return len(d.Diffs)
}
