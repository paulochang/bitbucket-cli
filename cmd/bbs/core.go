package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "me", order: 10, usage: "me                            show the current user", run: meMain})
	register(cmd{name: "serverinfo", order: 11, usage: "serverinfo                    show server version and detected base URL", run: serverinfoMain})
	register(cmd{name: "project", order: 20, usage: "project list [--filter TEXT]      KEY, NAME", run: projectMain})
	register(cmd{name: "repo", order: 30, usage: "repo list [--project P] [--filter TEXT]   REPO, DESCRIPTION\nrepo view [PROJ/repo]\nrepo default-tasks [PROJ/repo | --project P]   default PR tasks, added to matching new PRs: ID, SOURCE, TARGET, DESCRIPTION\nrepo merge-queue [PROJ/repo]   merge-queue settings (read only; undocumented endpoint): ID, BRANCH, ENABLED, MAX (concurrent items)\nrepo default-tasks add [PROJ/repo | --project P] --description D [--source MATCHER] [--target MATCHER] [--apply]   MATCHER = branch:NAME|pattern:GLOB|model:BRANCH_TYPE|any (default any); new PRs matching both get the task, added by bitbucket.system-user; needs repo admin   (write)\nrepo default-tasks edit [PROJ/repo | --project P] ID [--description D] [--source MATCHER] [--target MATCHER] [--apply]   changes only what is given (the whole task is read and sent back); nothing changed is a nothing-to-do   (write)\nrepo default-tasks delete [PROJ/repo | --project P] ID... [--apply]   an unknown id is a nothing-to-do; there is no delete-all   (write)", run: repoMain})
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
	return dispatch("repo", subs{"list": repoList, "view": repoView, "merge-queue": repoMergeQueue, "default-tasks": func(a []string) error {
		return dispatchOr("repo default-tasks", subs{"add": repoDefaultTaskAdd, "edit": repoDefaultTaskEdit, "delete": repoDefaultTaskDelete}, repoDefaultTasks, a)
	}}, args)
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
	path, _, err := defaultTasksPath(*project, pos, 0)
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
func defaultTasksPath(project string, pos []string, n int) (string, []string, error) {
	if project != "" {
		if strings.HasPrefix(project, "~") {
			return "", nil, usageError("--project " + project + ": personal projects have no default tasks (the server answers 400); use a project key, or give the repo as PROJ/repo")
		}
		if len(pos) != n {
			return "", nil, usageError(fmt.Sprintf("with --project, expected %d argument(s) and no PROJ/repo, got %d", n, len(pos)))
		}
		return "/rest/default-tasks/latest/projects/" + url.PathEscape(project) + "/tasks", pos, nil
	}
	r, rest, err := repoOf(pos, n)
	if err != nil {
		return "", nil, err
	}
	return r.rest("default-tasks") + "/tasks", rest, nil
}

// defaultTaskRead returns the default task with this id from the list at path, or nil.
func defaultTaskRead(cl *client.Client, path, id string) (map[string]any, error) {
	vals, _, err := cl.GetPaged(path, nil, 0, 0)
	if err != nil {
		return nil, err
	}
	for _, v := range vals {
		if m := decode(v); str(m, "id") == id {
			return m, nil
		}
	}
	return nil, nil
}

// defaultTaskFlags registers the fields of add and edit.
func defaultTaskFlags(fs *flag.FlagSet, desc *string, src, tgt *string) *string {
	project := fs.String("project", "", "act on the project's default tasks instead of a repo's")
	fs.StringVar(desc, "description", "", "the task text")
	fs.StringVar(src, "source", "", "source branch matcher: branch:NAME, pattern:GLOB, model:BRANCH_TYPE or any (add: default any)")
	fs.StringVar(tgt, "target", "", "target branch matcher (same forms; add: default any)")
	return project
}

// repoDefaultTaskAdd is repo default-tasks add. The server needs description, sourceMatcher and
// targetMatcher (a description alone is a 400), so both matchers default to any.
func repoDefaultTaskAdd(args []string) error {
	fs, c := newFlags("repo default-tasks add")
	applyFlag(fs, c)
	var desc, src, tgt string
	project := defaultTaskFlags(fs, &desc, &src, &tgt)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	path, _, err := defaultTasksPath(*project, pos, 0)
	if err != nil {
		return err
	}
	if strings.TrimSpace(desc) == "" {
		return usageError("repo default-tasks add needs --description")
	}
	if src == "" {
		src = "any"
	}
	if tgt == "" {
		tgt = "any"
	}
	sm, err := refMatcherArg("--source", src)
	if err != nil {
		return err
	}
	tm, err := refMatcherArg("--target", tgt)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if !c.apply {
		return c.would("add default task " + trim(desc, 40) + " (" + refMatcherString(sm) + " -> " + refMatcherString(tm) + ")")
	}
	var out map[string]any
	if err := cl.Post(path, map[string]any{"description": desc, "sourceMatcher": sm, "targetMatcher": tm}, &out); err != nil {
		return err
	}
	line := "added default task"
	if id := str(out, "id"); id != "" {
		line += " #" + id
	}
	return prDone(c, line, out)
}

// repoDefaultTaskEdit is repo default-tasks edit: a partial PUT is a 400, so the task is read
// and the whole body sent back.
func repoDefaultTaskEdit(args []string) error {
	fs, c := newFlags("repo default-tasks edit")
	applyFlag(fs, c)
	var desc, src, tgt string
	project := defaultTaskFlags(fs, &desc, &src, &tgt)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	path, rest, err := defaultTasksPath(*project, pos, 1)
	if err != nil {
		return err
	}
	id, err := prID(rest[0], "default task ID")
	if err != nil {
		return err
	}
	if desc == "" && src == "" && tgt == "" {
		return usageError("repo default-tasks edit needs at least one of --description, --source, --target")
	}
	var sm, tm map[string]any
	if src != "" {
		if sm, err = refMatcherArg("--source", src); err != nil {
			return err
		}
	}
	if tgt != "" {
		if tm, err = refMatcherArg("--target", tgt); err != nil {
			return err
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	cur, err := defaultTaskRead(cl, path, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return fmt.Errorf("no default task #%s", id)
	}
	body := map[string]any{"description": str(cur, "description"),
		"sourceMatcher": reqMatcherBody(cur["sourceMatcher"]), "targetMatcher": reqMatcherBody(cur["targetMatcher"])}
	var changed []string
	if desc != "" && desc != str(cur, "description") {
		body["description"] = desc
		changed = append(changed, "description")
	}
	if sm != nil && refMatcherString(sm) != refMatcherString(cur["sourceMatcher"]) {
		body["sourceMatcher"] = sm
		changed = append(changed, "source")
	}
	if tm != nil && refMatcherString(tm) != refMatcherString(cur["targetMatcher"]) {
		body["targetMatcher"] = tm
		changed = append(changed, "target")
	}
	if len(changed) == 0 {
		return prNoop(c, "default task #"+id+" unchanged", cur)
	}
	if !c.apply {
		return c.would("edit default task #" + id + ": " + strings.Join(changed, ", "))
	}
	var out map[string]any
	if err := cl.Put(path+"/"+id, body, &out); err != nil {
		return err
	}
	return prDone(c, "edited default task #"+id, out)
}

// repoDefaultTaskDelete is repo default-tasks delete ID...: the server's DELETE succeeds for a
// missing id, so each id is read first. The server's id-less DELETE (every task of the repo) is
// deliberately not exposed; `bbs api delete` stays the escape hatch.
func repoDefaultTaskDelete(args []string) error {
	fs, c := newFlags("repo default-tasks delete")
	applyFlag(fs, c)
	project := fs.String("project", "", "act on the project's default tasks instead of a repo's")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	n := len(pos)
	if *project == "" && n > 0 && strings.Contains(pos[0], "/") {
		n-- // the first word is the repo
	}
	if n == 0 {
		return usageError("repo default-tasks delete needs at least one ID")
	}
	path, rest, err := defaultTasksPath(*project, pos, n)
	if err != nil {
		return err
	}
	var ids []string
	for _, r := range rest {
		id, err := prID(r, "default task ID")
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	return prEach(ids, func(id string) error {
		cur, err := defaultTaskRead(cl, path, id)
		if err != nil {
			return err
		}
		if cur == nil {
			return prNoop(c, "no default task #"+id, nil)
		}
		if !c.apply {
			return c.would("delete default task #" + id)
		}
		if err := cl.Delete(path+"/"+id, nil, nil); err != nil {
			return err
		}
		return prDone(c, "deleted default task #"+id, nil)
	})
}

// repoMergeQueue is repo merge-queue: the merge-queue settings of a repo, read from the
// undocumented GET /rest/merge-queue/latest/projects/P/repos/R/settings (found on the playground).
// The answer is a list of {id, enabled, maxConcurrentItems, branchMatcher}; whether it comes as a
// page ({values}), a bare array or one bare object was not recorded, so all three are read.
func repoMergeQueue(args []string) error {
	fs, c := newFlags("repo merge-queue")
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
	var items []json.RawMessage
	for start := 0; ; {
		var v any
		if err := cl.Get(r.rest("merge-queue")+"/settings", url.Values{"start": {fmt.Sprint(start)}, "limit": {"100"}}, &v); err != nil {
			return err
		}
		var more bool
		var list []any
		switch x := v.(type) {
		case []any:
			list = x
		case map[string]any:
			if vals, ok := x["values"].([]any); ok {
				list = vals
				if last, _ := x["isLastPage"].(bool); !last && len(vals) > 0 {
					if n, ok := x["nextPageStart"].(float64); ok && int(n) > start {
						start, more = int(n), true
					}
				}
			} else if len(x) > 0 {
				list = []any{x}
			}
		}
		for _, it := range list {
			b, _ := json.Marshal(it)
			items = append(items, b)
		}
		if !more {
			break
		}
	}
	if done, err := c.emitList(items, nil); done || err != nil {
		return err
	}
	rows := [][]string{}
	for _, v := range items {
		m := decode(v)
		rows = append(rows, []string{str(m, "id"), refMatcherString(m["branchMatcher"]), boolStr(m["enabled"]), str(m, "maxConcurrentItems")})
	}
	printTSV([]string{"ID", "BRANCH", "ENABLED", "MAX"}, rows)
	return nil
}
