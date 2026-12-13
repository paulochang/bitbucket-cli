package main

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
)

func init() {
	register(cmd{name: "search", order: 80, usage: "search QUERY... [--project P] [--repo PROJ/repo] [--ext E] [--limit N] [--start N]   code search: 'PROJ/repo:path' then '  LINE: text' hits, footer '(N files)' = total matching files; --limit/--start count files, not hits", run: searchMain})
}

var emTag = regexp.MustCompile(`</?em>`)

// cleanHit strips highlight tags then decodes HTML entities (order matters:
// a literal "<em>" in source arrives escaped as &lt;em&gt;).
func cleanHit(s string) string {
	return html.UnescapeString(emTag.ReplaceAllString(s, ""))
}

const maxHitsPerFile = 5

type hitLine struct {
	n    int
	text string
}

// hitLines returns the highlighted lines (those containing <em>) of a result, deduplicated.
func hitLines(contexts [][]struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}) []hitLine {
	var out []hitLine
	seen := map[int]bool{}
	for _, ctx := range contexts {
		for _, l := range ctx {
			if strings.Contains(l.Text, "<em>") && !seen[l.Line] {
				seen[l.Line] = true
				out = append(out, hitLine{l.Line, cleanHit(l.Text)})
			}
		}
	}
	return out
}

func searchMain(args []string) error {
	fs, c := newFlags("search")
	project := fs.String("project", "", "limit to a project key")
	repoF := fs.String("repo", "", "limit to PROJ/repo")
	ext := fs.String("ext", "", "limit to a file extension (e.g. go)")
	limit := fs.Int("limit", 25, "max files (0 = server default)")
	start := fs.Int("start", 0, "offset to start from")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usageError("search: missing QUERY")
	}
	q := strings.Join(pos, " ")
	if *project != "" {
		q += " project:" + *project
	}
	if *repoF != "" {
		if !isRepoSpec(*repoF) {
			return usageError("search: --repo must be PROJ/repo")
		}
		q += " repo:" + *repoF
	}
	if *ext != "" {
		q += " ext:" + strings.TrimPrefix(*ext, ".")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	code := map[string]any{"start": *start}
	limits := map[string]any{}
	if *limit > 0 {
		limits["primary"] = *limit
	}
	body := map[string]any{"query": q, "entities": map[string]any{"code": code}, "limits": limits}
	var resp struct {
		Code struct {
			Count     int  `json:"count"`
			IsLast    bool `json:"isLastPage"`
			NextStart int  `json:"nextStart"`
			Values    []struct {
				File       string `json:"file"`
				HitCount   int    `json:"hitCount"`
				Repository struct {
					Slug    string `json:"slug"`
					Project struct {
						Key string `json:"key"`
					} `json:"project"`
				} `json:"repository"`
				HitContexts [][]struct {
					Line int    `json:"line"`
					Text string `json:"text"`
				} `json:"hitContexts"`
			} `json:"values"`
		} `json:"code"`
	}
	var rawResp json.RawMessage
	if err := cl.ReadPost("/rest/search/latest/search", body, &rawResp); err != nil {
		return err
	}
	if err := json.Unmarshal(rawResp, &resp); err != nil {
		return err
	}
	var next *int
	if !resp.Code.IsLast {
		n := resp.Code.NextStart
		next = &n
	}
	if c.raw {
		// the server's result values untouched (highlight tags and all)
		var rawVals struct {
			Code struct {
				Values []json.RawMessage `json:"values"`
			} `json:"code"`
		}
		if err := json.Unmarshal(rawResp, &rawVals); err != nil {
			return err
		}
		_, err := c.emitList(rawVals.Code.Values, next)
		return err
	}
	if c.json {
		type lineHit struct {
			Line int    `json:"line"`
			Text string `json:"text"`
		}
		type hit struct {
			Repo  string    `json:"repo"`
			File  string    `json:"file"`
			Hits  int       `json:"hits"`
			Lines []lineHit `json:"lines"`
		}
		out := []hit{}
		for _, v := range resp.Code.Values {
			h := hit{Repo: v.Repository.Project.Key + "/" + v.Repository.Slug, File: v.File, Hits: v.HitCount, Lines: []lineHit{}}
			hl := hitLines(v.HitContexts)
			sort.Slice(hl, func(i, j int) bool { return hl[i].n < hl[j].n })
			for _, l := range hl {
				h.Lines = append(h.Lines, lineHit{l.n, l.text})
			}
			out = append(out, h)
		}
		// Written without prune so "results" stays [] when there are no hits.
		if err := writeJSON(map[string]any{"total": resp.Code.Count, "results": out}); err != nil {
			return err
		}
		moreHintErr(next)
		return nil
	}
	if len(resp.Code.Values) == 0 {
		fmt.Println("(none)")
		return nil
	}
	for _, v := range resp.Code.Values {
		fmt.Printf("%s/%s:%s\n", v.Repository.Project.Key, v.Repository.Slug, v.File)
		lines := hitLines(v.HitContexts)
		for i, l := range lines {
			if i == maxHitsPerFile {
				fmt.Printf("  ... +%d more\n", max(v.HitCount, len(lines))-maxHitsPerFile)
				break
			}
			fmt.Printf("  %d: %s\n", l.n, trim(l.text, 160))
		}
	}
	fmt.Printf("(%d files)\n", resp.Code.Count)
	moreHint(next)
	return nil
}
