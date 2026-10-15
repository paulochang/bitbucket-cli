package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "commit", order: 60, usage: "commit list [PROJ/repo] [--branch REF] [--since REF] [--path P] [--no-merges]   HASH, DATE, AUTHOR, MESSAGE\n" +
		"commit view [PROJ/repo] HASH          header lines, then changed files as 'TYPE PATH'\n" +
		"commit diff [PROJ/repo] HASH [--path P] [--context N]   unified diff vs first parent", run: commitMain})
	register(cmd{name: "compare", order: 61, usage: "compare [PROJ/repo] --from BASE --to TIP [--stat|--diff] [--path P]   commits+files (default), per-file +/- counts (--stat, like pr diff --stat), or unified diff of what TIP adds over BASE", run: compareMain})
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
	if c.json {
		out := map[string]any{"commit": cm}
		changes := []any{}
		for _, v := range vals {
			changes = append(changes, decode(v))
		}
		out["changes"] = changes
		return c.printJSON(out)
	}
	var ms int64
	fmt.Sscan(str(cm, "authorTimestamp"), &ms)
	author := str(cm, "author", "name")
	var ps []string
	for _, p := range parentIDs(cm) {
		ps = append(ps, short(p))
	}
	kv("commit", id, "author", author, "date", dateTime(ms), "parents", strings.Join(ps, " "))
	// message keeps its newlines: str() would flatten them
	if msg, _ := cm["message"].(string); msg != "" {
		fmt.Printf("message:\n%s\n", strings.TrimRight(msg, "\n"))
	}
	fmt.Println()
	printChanges(vals, next)
	return nil
}

func dateTime(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04")
}

// printChanges prints "TYPE PATH" lines ("(none)" if empty).
func printChanges(vals []json.RawMessage, next *int) {
	if len(vals) == 0 {
		fmt.Println("(none)")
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
	moreHint(next)
}

func commitDiff(args []string) error {
	fs, c := newFlags("commit diff")
	path := fs.String("path", "", "restrict to one file")
	ctx := fs.Int("context", 3, "context lines")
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
	q := firstParentQuery(cm)
	q.Set("contextLines", strconv.Itoa(*ctx))
	ep := r.base() + "/commits/" + str(cm, "id") + "/diff"
	if p := cleanPath(*path); p != "" {
		ep += "/" + escPath(p)
	}
	if !c.json {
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
				fmt.Println("(none)")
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
func printDiff(c *common, cl *client.Client, ep string, q url.Values) error {
	var d diffResp
	if err := cl.Get(ep, q, &d); err != nil {
		return err
	}
	if c.json {
		return c.printJSON(d)
	}
	n := renderDiff(os.Stdout, d)
	if n == 0 {
		fmt.Println("(none)")
	}
	if d.Truncated {
		fmt.Println("(diff truncated by server)")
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
	path := fs.String("path", "", "with --diff: restrict to one file")
	ctx := fs.Int("context", 3, "with --diff: context lines")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *from == "" || *to == "" {
		return usageError("compare: --from and --to are required")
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
	if *diff {
		q.Set("contextLines", strconv.Itoa(*ctx))
		ep := cmp + "/diff"
		if p := cleanPath(*path); p != "" {
			ep += "/" + escPath(p)
		}
		return printDiff(c, cl, ep, q)
	}
	if *stat && !c.json {
		// +/- counts per file, same format as `pr diff --stat` (0 context keeps it small)
		q.Set("contextLines", "0")
		var d diffResp
		if err := cl.Get(cmp+"/diff", q, &d); err != nil {
			return err
		}
		fmt.Print(formatStat(diffStats(d)))
		if d.Truncated {
			fmt.Println("(diff truncated by server: counts incomplete)")
		}
		return nil
	}
	var commits []json.RawMessage
	var cnext *int
	if !*stat {
		if commits, cnext, err = cl.GetPaged(cmp+"/commits", q, pg.limit, pg.start); err != nil {
			return err
		}
	}
	changes, next, err := cl.GetPaged(cmp+"/changes", q, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if c.json {
		out := map[string]any{}
		cs, fs := []any{}, []any{}
		for _, v := range commits {
			cs = append(cs, decode(v))
		}
		for _, v := range changes {
			fs = append(fs, decode(v))
		}
		out["commits"], out["changes"] = cs, fs
		return c.printJSON(out)
	}
	if !*stat {
		printTSV([]string{"HASH", "DATE", "AUTHOR", "MESSAGE"}, commitRows(commits))
		moreHint(cnext)
		fmt.Println()
	}
	printChanges(changes, next)
	return nil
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
