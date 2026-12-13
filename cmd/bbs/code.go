package main

import (
	"flag"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "branch", order: 50, usage: "branch list [PROJ/repo] [--filter TEXT]   NAME, COMMIT (default branch marked with *), newest first", run: branchMain})
	register(cmd{name: "tag", order: 51, usage: "tag list [PROJ/repo] [--filter TEXT]      NAME, COMMIT", run: tagMain})
	register(cmd{name: "build", order: 90, usage: "build status [PROJ/repo] COMMIT_OR_REF   STATE, KEY, NAME, DATE, URL\nbuild required [PROJ/repo]   required-build conditions: ID, KEYS (build parent keys), REF, EXEMPT, PR, QUEUE\nbuild required add [PROJ/repo] --key PARENT_KEY... --ref MATCHER [--exempt MATCHER] [--pr=true|false] [--queue=true|false] [--apply]   MATCHER = branch:NAME|pattern:GLOB|model:BRANCH_TYPE|any; a build counts by its parent key, not its key; an omitted --pr or --queue is not sent (the server defaults both to true); needs repo admin   (write)\nbuild required edit [PROJ/repo] ID [--key PARENT_KEY...] [--ref MATCHER] [--exempt MATCHER | --no-exempt] [--pr=true|false] [--queue=true|false] [--apply]   changes only what is given (the whole condition is read and sent back; an omitted --pr or --queue keeps its value); nothing changed is a nothing-to-do   (write)\nbuild required delete [PROJ/repo] ID [--apply]   an unknown id is a nothing-to-do   (write)", run: buildMain})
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
		"status": buildStatus,
		"required": func(a []string) error {
			return dispatchOr("build required", subs{
				"add": buildRequiredAdd, "edit": buildRequiredEdit, "delete": buildRequiredDelete,
			}, buildRequired, a)
		},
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
			refMatcherString(m["exemptRefMatcher"]), boolStr(m["requiredForPullRequest"]), boolStr(m["requiredForMergeQueue"])})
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

// triBool is a --pr/--queue value: unset, true or false. It is a bool flag (--pr, --pr=false),
// so a value is never taken from the next word. set tells whether it was given.
type triBool struct {
	set bool
	val bool
}

func (f *triBool) String() string {
	if !f.set {
		return ""
	}
	return strconv.FormatBool(f.val)
}
func (f *triBool) IsBoolFlag() bool { return true }
func (f *triBool) Set(v string) error {
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fmt.Errorf("want true or false, not %q", v)
	}
	f.set, f.val = true, b
	return nil
}

// reqBuildFlags are the condition fields shared by build required add and edit.
type reqBuildFlags struct {
	keys     prMulti
	ref      string
	exempt   string
	noExempt bool
	pr, que  triBool
}

func (b *reqBuildFlags) register(fs *flag.FlagSet, edit bool) {
	fs.Var(&b.keys, "key", "build parent key that must be successful (repeatable)")
	fs.StringVar(&b.ref, "ref", "", "branch:NAME, pattern:GLOB, model:BRANCH_TYPE or any")
	fs.StringVar(&b.exempt, "exempt", "", "refs the rule does not apply to (same forms as --ref)")
	if edit {
		fs.BoolVar(&b.noExempt, "no-exempt", false, "remove the exempt matcher")
	}
	fs.Var(&b.pr, "pr", "required for a pull request merge: --pr=true|false (omitted: server default on add, unchanged on edit)")
	fs.Var(&b.que, "queue", "required for the merge queue: --queue=true|false (omitted: server default on add, unchanged on edit)")
}

// checkKeys rejects an empty --key value.
func (b *reqBuildFlags) checkKeys() error {
	for _, k := range b.keys {
		if strings.TrimSpace(k) == "" {
			return usageError("--key must not be empty")
		}
	}
	return nil
}

// reqMatcherBody keeps the id and type of a matcher read from the server: all a write needs.
func reqMatcherBody(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return nil
	}
	return map[string]any{"id": m["id"], "type": map[string]any{"id": str(m, "type", "id")}}
}

// reqBuildRead returns the condition with this id from the repo's conditions, or nil.
func reqBuildRead(cl *client.Client, r repo, id string) (map[string]any, error) {
	vals, _, err := cl.GetPaged(r.rest("required-builds")+"/conditions", nil, 0, 0)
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

// errNeitherRequired: the server answers 400 for a condition required for neither pull
// requests nor the merge queue (observed on 10.2.9), so it is refused before any write.
var errNeitherRequired = usageError("a required build must be required for pull requests or the merge queue (not --pr=false with --queue=false)")

// buildRequiredAdd is build required add. The server needs a non-empty buildParentKeys (400
// otherwise) and defaults both requiredFor* flags to true; a flag that is not given is not sent.
func buildRequiredAdd(args []string) error {
	fs, c := newFlags("build required add")
	applyFlag(fs, c)
	var f reqBuildFlags
	f.register(fs, false)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, _, err := repoOf(pos, 0)
	if err != nil {
		return err
	}
	if len(f.keys) == 0 {
		return usageError("build required add needs --key (a build parent key)")
	}
	if err := f.checkKeys(); err != nil {
		return err
	}
	if f.ref == "" {
		return usageError("build required add needs --ref (branch:NAME, pattern:GLOB, model:BRANCH_TYPE or any)")
	}
	ref, err := refMatcherArg("--ref", f.ref)
	if err != nil {
		return err
	}
	if f.pr.set && f.que.set && !f.pr.val && !f.que.val {
		return errNeitherRequired
	}
	body := map[string]any{"buildParentKeys": []string(f.keys), "refMatcher": ref}
	sent := ""
	if f.pr.set {
		body["requiredForPullRequest"] = f.pr.val
		sent += ", pr=" + strconv.FormatBool(f.pr.val)
	}
	if f.que.set {
		body["requiredForMergeQueue"] = f.que.val
		sent += ", queue=" + strconv.FormatBool(f.que.val)
	}
	if f.exempt != "" {
		if body["exemptRefMatcher"], err = refMatcherArg("--exempt", f.exempt); err != nil {
			return err
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if !c.apply {
		return c.would("add required build " + strings.Join(f.keys, ",") + " on " + refMatcherString(ref) + sent)
	}
	var out map[string]any
	if err := cl.Post(r.rest("required-builds")+"/condition", body, &out); err != nil {
		return err
	}
	line := "added required build"
	if id := str(out, "id"); id != "" {
		line += " #" + id
	}
	return prDone(c, line, out)
}

// buildRequiredEdit is build required edit: it reads the condition and PUTs the whole body,
// since a partial PUT is a 400 and a full PUT drops an omitted exemptRefMatcher.
func buildRequiredEdit(args []string) error {
	fs, c := newFlags("build required edit")
	applyFlag(fs, c)
	var f reqBuildFlags
	f.register(fs, true)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, rest, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	id, err := prID(rest[0], "required build ID")
	if err != nil {
		return err
	}
	if len(f.keys) == 0 && f.ref == "" && f.exempt == "" && !f.noExempt && !f.pr.set && !f.que.set {
		return usageError("build required edit needs at least one of --key, --ref, --exempt, --no-exempt, --pr, --queue")
	}
	if f.exempt != "" && f.noExempt {
		return usageError("--exempt and --no-exempt are mutually exclusive")
	}
	if err := f.checkKeys(); err != nil {
		return err
	}
	if f.pr.set && f.que.set && !f.pr.val && !f.que.val {
		return errNeitherRequired
	}
	var ref, exempt map[string]any
	if f.ref != "" {
		if ref, err = refMatcherArg("--ref", f.ref); err != nil {
			return err
		}
	}
	if f.exempt != "" {
		if exempt, err = refMatcherArg("--exempt", f.exempt); err != nil {
			return err
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	cur, err := reqBuildRead(cl, r, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return fmt.Errorf("no required build #%s", id)
	}
	var curKeys []string
	for _, k := range anyList(cur["buildParentKeys"]) {
		curKeys = append(curKeys, fmt.Sprint(k))
	}
	body := map[string]any{"buildParentKeys": curKeys, "refMatcher": reqMatcherBody(cur["refMatcher"]),
		"requiredForPullRequest": cur["requiredForPullRequest"] == true, "requiredForMergeQueue": cur["requiredForMergeQueue"] == true}
	if e := reqMatcherBody(cur["exemptRefMatcher"]); e != nil {
		body["exemptRefMatcher"] = e
	}
	var changed []string
	if len(f.keys) > 0 && strings.Join(f.keys, "\x00") != strings.Join(curKeys, "\x00") {
		body["buildParentKeys"] = []string(f.keys)
		changed = append(changed, "keys")
	}
	if ref != nil && refMatcherString(ref) != refMatcherString(cur["refMatcher"]) {
		body["refMatcher"] = ref
		changed = append(changed, "ref")
	}
	switch {
	case exempt != nil && refMatcherString(exempt) != refMatcherString(cur["exemptRefMatcher"]):
		body["exemptRefMatcher"] = exempt
		changed = append(changed, "exempt")
	case f.noExempt && cur["exemptRefMatcher"] != nil:
		delete(body, "exemptRefMatcher")
		changed = append(changed, "exempt")
	}
	if f.pr.set && f.pr.val != (cur["requiredForPullRequest"] == true) {
		body["requiredForPullRequest"] = f.pr.val
		changed = append(changed, "pr")
	}
	if f.que.set && f.que.val != (cur["requiredForMergeQueue"] == true) {
		body["requiredForMergeQueue"] = f.que.val
		changed = append(changed, "queue")
	}
	if body["requiredForPullRequest"] == false && body["requiredForMergeQueue"] == false {
		return errNeitherRequired
	}
	if len(changed) == 0 {
		return prNoop(c, "required build #"+id+" unchanged", cur)
	}
	if !c.apply {
		return c.would("edit required build #" + id + ": " + strings.Join(changed, ", "))
	}
	var out map[string]any
	if err := cl.Put(r.rest("required-builds")+"/condition/"+id, body, &out); err != nil {
		return err
	}
	return prDone(c, "edited required build #"+id, out)
}

// buildRequiredDelete is build required delete. The server's DELETE succeeds for an id that is
// gone, so the condition is read first and an unknown id is a nothing-to-do.
func buildRequiredDelete(args []string) error {
	fs, c := newFlags("build required delete")
	applyFlag(fs, c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	r, rest, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	id, err := prID(rest[0], "required build ID")
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	cur, err := reqBuildRead(cl, r, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return prNoop(c, "no required build #"+id, nil)
	}
	if !c.apply {
		return c.would("delete required build #" + id)
	}
	if err := cl.Delete(r.rest("required-builds")+"/condition/"+id, nil, nil); err != nil {
		return err
	}
	return prDone(c, "deleted required build #"+id, nil)
}
