package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "me", order: 10, usage: "me                            show the current user", run: meMain})
	register(cmd{name: "serverinfo", order: 11, usage: "serverinfo                    show server version and detected base URL", run: serverinfoMain})
	register(cmd{name: "project", order: 20, usage: "project list [--filter TEXT]      KEY, NAME", run: projectMain})
	register(cmd{name: "repo", order: 30, usage: "repo list [--project P] [--filter TEXT]   REPO, DESCRIPTION\nrepo view [PROJ/repo]\nrepo default-tasks [PROJ/repo | --project P]   default PR tasks, added to matching new PRs: ID, SOURCE, TARGET, DESCRIPTION", run: repoMain})
}

func meMain(args []string) error {
	fs, c := newFlags("me")
	if err := noArgs(fs, args); err != nil {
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
	if c.json {
		return c.printJSON(u)
	}
	kv("username", str(u, "name"), "name", str(u, "displayName"), "email", str(u, "emailAddress"), "slug", str(u, "slug"))
	return nil
}

// currentUser returns the authenticated user's record. X-AUSERNAME gives the
// username, but /users/{userSlug} wants the slug, which can differ (e.g. an
// email-style username), so look the user up through the filter and keep the
// entry whose name matches exactly (usernames are case-insensitive).
func currentUser(cl *client.Client) (map[string]any, error) {
	name, err := cl.Username()
	if err != nil {
		return nil, err
	}
	vals, _, err := cl.GetPaged(client.API+"/users", url.Values{"filter": {name}}, 0, 0)
	if err != nil {
		return nil, err
	}
	for _, v := range vals {
		if u := decode(v); strings.EqualFold(str(u, "name"), name) && str(u, "slug") != "" {
			return u, nil
		}
	}
	return nil, fmt.Errorf("bitbucket: user %q not found", name)
}

func serverinfoMain(args []string) error {
	fs, c := newFlags("serverinfo")
	if err := noArgs(fs, args); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var p map[string]any
	if err := cl.Get(client.API+"/application-properties", nil, &p); err != nil {
		return err
	}
	base, _ := cl.Base()
	if c.raw {
		return c.printJSON(p)
	}
	if c.json {
		p["baseUrl"] = base
		return c.printJSON(p)
	}
	var built int64
	fmt.Sscan(str(p, "buildDate"), &built)
	kv("version", str(p, "version"), "built", day(built), "url", base)
	return nil
}

func projectMain(args []string) error {
	return dispatch("project", subs{"list": projectList}, args)
}

func projectList(args []string) error {
	fs, c := newFlags("project list")
	pg := pageFlags(fs)
	filter := fs.String("filter", "", "filter by project name")
	if err := noArgs(fs, args); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	q := url.Values{}
	if *filter != "" {
		q.Set("name", *filter)
	}
	vals, next, err := cl.GetPaged(client.API+"/projects", q, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		rows = append(rows, []string{str(m, "key"), str(m, "name")})
	}
	printTSV([]string{"KEY", "NAME"}, rows)
	moreHint(next)
	return nil
}

func repoMain(args []string) error {
	return dispatch("repo", subs{"list": repoList, "view": repoView, "default-tasks": repoDefaultTasks}, args)
}

func repoList(args []string) error {
	fs, c := newFlags("repo list")
	pg := pageFlags(fs)
	project := fs.String("project", "", "limit to a project key")
	filter := fs.String("filter", "", "filter by repo name")
	if err := noArgs(fs, args); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var vals []json.RawMessage
	var next *int
	if *project == "" {
		q := url.Values{}
		if *filter != "" {
			q.Set("name", *filter)
		}
		vals, next, err = cl.GetPaged(client.API+"/repos", q, pg.limit, pg.start)
	} else {
		path := client.API + "/projects/" + url.PathEscape(*project) + "/repos"
		if *filter == "" {
			vals, next, err = cl.GetPaged(path, nil, pg.limit, pg.start)
		} else {
			// the project endpoint has no name filter: filter client-side
			var all []json.RawMessage
			if all, _, err = cl.GetPaged(path, nil, 0, 0); err == nil {
				vals, next, err = filterRepos(all, *filter, pg)
			}
		}
	}
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		rows = append(rows, []string{repoString(m), trim(str(m, "description"), 80)})
	}
	printTSV([]string{"REPO", "DESCRIPTION"}, rows)
	moreHint(next)
	return nil
}

// checkStart rejects a negative --start, which would slice out of range on client-side paging.
func checkStart(pg *paging) error {
	if pg.start < 0 {
		return usageError("--start must not be negative")
	}
	return nil
}

// filterRepos keeps repos whose name or slug contains f (case-insensitive), then applies paging.
func filterRepos(all []json.RawMessage, f string, pg *paging) ([]json.RawMessage, *int, error) {
	if err := checkStart(pg); err != nil {
		return nil, nil, err
	}
	f = strings.ToLower(f)
	var kept []json.RawMessage
	for _, v := range all {
		m := decode(v)
		if strings.Contains(strings.ToLower(str(m, "name")), f) || strings.Contains(strings.ToLower(str(m, "slug")), f) {
			kept = append(kept, v)
		}
	}
	if pg.start >= len(kept) {
		return nil, nil, nil
	}
	kept = kept[pg.start:]
	if pg.limit > 0 && len(kept) > pg.limit {
		n := pg.start + pg.limit
		return kept[:pg.limit], &n, nil
	}
	return kept, nil, nil
}

func repoView(args []string) error {
	fs, c := newFlags("repo view")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	proj, slug, rest, err := repoArg(pos)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return usageError("repo view: unexpected argument " + rest[0])
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	base := repo{proj, slug}.base()
	var r map[string]any
	if err := cl.Get(base, nil, &r); err != nil {
		return err
	}
	// empty repos have no default branch (404; a 204 is an empty body, not an error): not an error for a view
	var br map[string]any
	if err := cl.Get(base+"/default-branch", nil, &br); err != nil {
		var ae *client.Error
		if !errors.As(err, &ae) || ae.Status != 404 {
			return err
		}
		br = nil
	}
	if c.raw {
		return c.printJSON(r)
	}
	if c.json {
		r["defaultBranch"] = str(br, "displayId")
		return c.printJSON(r)
	}
	var ssh, http string
	if links, ok := r["links"].(map[string]any); ok {
		if cl, ok := links["clone"].([]any); ok {
			for _, x := range cl {
				m, _ := x.(map[string]any)
				switch str(m, "name") {
				case "ssh":
					ssh = str(m, "href")
				case "http", "https":
					http = str(m, "href")
				}
			}
		}
	}
	kv("repo", repoString(r), "name", str(r, "name"), "description", str(r, "description"),
		"default", str(br, "displayId"), "ssh", ssh, "http", http,
		"archived", str(r, "archived"), "forkable", str(r, "forkable"))
	return nil
}

// repoDefaultTasks is repo default-tasks: the default PR tasks of a repo, or of a project
// with --project (/rest/default-tasks/latest/...). A matching new PR gets each one as an
// OPEN task by bitbucket.system-user.
func repoDefaultTasks(args []string) error {
	fs, c := newFlags("repo default-tasks")
	pg := pageFlags(fs)
	project := fs.String("project", "", "list the project's default tasks instead of a repo's")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	path, err := defaultTasksPath(*project, pos, 0)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	vals, next, err := cl.GetPaged(path, nil, pg.limit, pg.start)
	if err != nil {
		return err
	}
	if done, err := c.emitList(vals, next); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range vals {
		m := decode(v)
		rows = append(rows, []string{str(m, "id"), refMatcherString(m["sourceMatcher"]), refMatcherString(m["targetMatcher"]), str(m, "description")})
	}
	printTSV([]string{"ID", "SOURCE", "TARGET", "DESCRIPTION"}, rows)
	moreHint(next)
	return nil
}

// defaultTasksPath is the .../tasks path of the project (--project P, no repo argument) or of the
// repo (PROJ/repo, or inferred from git), after n more positionals; rest holds those. A personal
// project (~USER) is a usage error: the server answers 400 for it, even on a read.
func defaultTasksPath(project string, pos []string, n int) (string, error) {
	if project != "" {
		if strings.HasPrefix(project, "~") {
			return "", usageError("--project " + project + ": personal projects have no default tasks (the server answers 400); use a project key, or give the repo as PROJ/repo")
		}
		if len(pos) != n {
			return "", usageError(fmt.Sprintf("with --project, expected %d argument(s) and no PROJ/repo, got %d", n, len(pos)))
		}
		return "/rest/default-tasks/latest/projects/" + url.PathEscape(project) + "/tasks", nil
	}
	r, _, err := repoOf(pos, n)
	if err != nil {
		return "", err
	}
	return r.rest("default-tasks") + "/tasks", nil
}
