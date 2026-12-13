package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "branch", order: 50, usage: "branch list [PROJ/repo] [--filter TEXT]   NAME, COMMIT (default branch marked with *), newest first", run: branchMain})
	register(cmd{name: "tag", order: 51, usage: "tag list [PROJ/repo] [--filter TEXT]      NAME, COMMIT", run: tagMain})
	register(cmd{name: "build", order: 90, usage: "build status [PROJ/repo] COMMIT_OR_REF   STATE, KEY, NAME, DATE, URL\nbuild required [PROJ/repo]   required-build conditions: ID, KEYS (build parent keys), REF, EXEMPT, PR, QUEUE", run: buildMain})
}

// repo identifies a repository; base() is its REST root.
type repo struct{ proj, slug string }

func (r repo) base() string {
	return client.API + "/projects/" + url.PathEscape(r.proj) + "/repos/" + url.PathEscape(r.slug)
}

// rest is the root of a plugin REST area for this repo: /rest/AREA/latest/projects/P/repos/R.
func (r repo) rest(area string) string {
	return "/rest/" + area + "/latest/projects/" + url.PathEscape(r.proj) + "/repos/" + url.PathEscape(r.slug)
}

// repoOf resolves the repo for a command with n required non-repo positionals.
func repoOf(pos []string, n int) (repo, []string, error) {
	p, s, rest, err := repoArgN(pos, n)
	return repo{p, s}, rest, err
}

// escPath escapes each segment of a repo-relative path for use in a URL.
func escPath(p string) string {
	segs := strings.Split(p, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	return strings.Join(segs, "/")
}

// cleanPath normalizes a user-supplied directory/file path ("", ".", "/" = root).
func cleanPath(p string) string {
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "." {
		return ""
	}
	return p
}

var hexRe = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// getCommit fetches a commit by hash, or resolves a ref (branch/tag) to its tip commit.
func getCommit(cl *client.Client, r repo, ref string) (map[string]any, error) {
	if hexRe.MatchString(ref) {
		var m map[string]any
		err := cl.Get(r.base()+"/commits/"+ref, nil, &m)
		return m, err
	}
	vals, _, err := cl.GetPaged(r.base()+"/commits", url.Values{"until": {ref}}, 1, 0)
	if err != nil {
		return nil, err
	}
	if len(vals) == 0 {
		return nil, fmt.Errorf("ref %q not found", ref)
	}
	return decode(vals[0]), nil
}

func short(id string) string {
	if len(id) > 11 {
		return id[:11]
	}
	return id
}

func branchMain(args []string) error {
	return dispatch("branch", subs{"list": func(a []string) error { return refList("branch", "branches", a) }}, args)
}

func tagMain(args []string) error {
	return dispatch("tag", subs{"list": func(a []string) error { return refList("tag", "tags", a) }}, args)
}

func refList(kind, endpoint string, args []string) error {
	fs, c := newFlags(kind + " list")
	pg := pageFlags(fs)
	filter := fs.String("filter", "", "filter by name (substring)")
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
	q := url.Values{"orderBy": {"MODIFICATION"}}
	if *filter != "" {
		q.Set("filterText", *filter)
	}
	vals, next, err := cl.GetPaged(r.base()+"/"+endpoint, q, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		name := str(m, "displayId")
		if b, _ := m["isDefault"].(bool); b {
			name += "*"
		}
		rows = append(rows, []string{name, short(str(m, "latestCommit"))})
	}
	printTSV([]string{"NAME", "COMMIT"}, rows)
	moreHint(next)
	return nil
}

func buildMain(args []string) error {
	return dispatch("build", subs{
		"status":   buildStatus,
		"required": buildRequired,
	}, args)
}

// buildRequired is build required: the repo's required-build conditions, from the
// required-builds plugin (/rest/required-builds/latest/...).
func buildRequired(args []string) error {
	fs, c := newFlags("build required")
	pg := pageFlags(fs)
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
	vals, next, err := cl.GetPaged(r.rest("required-builds")+"/conditions", nil, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		var keys []string
		for _, k := range anyList(m["buildParentKeys"]) {
			keys = append(keys, fmt.Sprint(k))
		}
		rows = append(rows, []string{str(m, "id"), strings.Join(keys, ","), refMatcherString(m["refMatcher"]),
			refMatcherString(m["exemptRefMatcher"]), yesNo(m["requiredForPullRequest"]), yesNo(m["requiredForMergeQueue"])})
	}
	printTSV([]string{"ID", "KEYS", "REF", "EXEMPT", "PR", "QUEUE"}, rows)
	moreHint(next)
	return nil
}

func buildStatus(args []string) error {
	fs, c := newFlags("build status")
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
	vals, next, err := cl.GetPaged("/rest/build-status/1.0/commits/"+str(cm, "id"), nil, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		var ms int64
		fmt.Sscan(str(m, "dateAdded"), &ms)
		rows = append(rows, []string{str(m, "state"), str(m, "key"), str(m, "name"), day(ms), str(m, "url")})
	}
	printTSV([]string{"STATE", "KEY", "NAME", "DATE", "URL"}, rows)
	moreHint(next)
	return nil
}
