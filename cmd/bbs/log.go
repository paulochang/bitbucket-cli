package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/paulochang/bitbucket-cli/internal/client"
	"github.com/paulochang/bitbucket-cli/internal/config"
)

func init() {
	register(cmd{name: "log", order: 95, usage: "log [--kind unknown|usage|api|error|help|ok] [--since YYYY-MM-DD] [--group] [--all] [--limit N] [--start N]   local log of failed runs (help, ok: -h and successes, logged only with BBS_LOG=all), newest first: DATE, KIND, EXIT, ARGS, ERROR; --group = COUNT, KIND, COMMAND, ERROR sorted by count; --all adds the rotated file", run: logMain})
}

// logMaxBytes is the size at which bbs.log is rotated to bbs.log.1 (a var so tests can lower it).
var logMaxBytes int64 = 1 << 20

// logInTests lets logRun write while running under go test (it is a no-op
// there otherwise, so a test can never reach a real usage log). Log tests set it.
var logInTests bool

// logTestHook, when set, runs inside logRun's recover scope (tests make it panic).
var logTestHook func()

// logRecord is one JSONL line of bbs.log.
type logRecord struct {
	TS     string   `json:"ts"`
	V      string   `json:"v"`
	Kind   string   `json:"kind"`
	Exit   int      `json:"exit"`
	Status int      `json:"status,omitempty"`
	Args   []string `json:"args"`
	Err    string   `json:"err,omitempty"`
	Cwd    string   `json:"cwd,omitempty"`
	Agent  bool     `json:"agent"`
	MS     int64    `json:"ms"`
}

// logKind classifies a run's result: ok, help, unknown (unknown command or
// subcommand, bare `bbs`), usage, api (an HTTP error) or error. A bare `bbs` is
// a usageError value, so it is checked before the usageError test.
func logKind(err error) string {
	var ce *client.Error
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, flag.ErrHelp):
		return "help"
	case err == errNoCommand, errors.As(err, new(unknownError)):
		return "unknown"
	case errors.As(err, new(usageError)):
		return "usage"
	case errors.As(err, &ce):
		return "api"
	}
	return "error"
}

// logRun appends a record of this run to the usage log. By default only failed
// runs are logged; BBS_LOG=all adds successes and -h, BBS_LOG=off disables it.
// It never changes output or exit code: every error here is ignored.
func logRun(args []string, err error, code int, kind string, dur time.Duration) {
	if testing.Testing() && !logInTests {
		return
	}
	defer func() { _ = recover() }() // a bug in logging must never break the tool
	if logTestHook != nil {
		logTestHook()
	}
	mode := strings.ToLower(os.Getenv("BBS_LOG"))
	if mode == "off" || (code == 0 && mode != "all") {
		return
	}
	path := config.LogPath()
	if path == "" {
		return
	}
	rec := logRecord{
		TS: time.Now().Format(time.RFC3339), V: buildRev(), Kind: kind, Exit: code,
		Args: redactArgs(args), Agent: os.Getenv("CLAUDECODE") != "", MS: dur.Milliseconds(),
	}
	rec.Cwd, _ = os.Getwd()
	if err != nil {
		rec.Err = err.Error()
		var ce *client.Error
		if errors.As(err, &ce) {
			rec.Status = ce.Status
		}
	}
	line, jerr := fitRecord(rec)
	if jerr != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	// Under the lock the size is checked again by whoever got it, so only one
	// process rotates and bbs.log.1 is never overwritten by a fresh tiny file.
	defer lockLog(path)()
	if fi, serr := os.Stat(path); serr == nil && fi.Size() > logMaxBytes {
		_ = os.Rename(path, path+".1")
	}
	f, oerr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if oerr != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// logLineMax caps one JSONL record (without its newline). It stays below
// PIPE_BUF (4096), so an O_APPEND write of the line is never interleaved with
// another process's.
const logLineMax = 4000

// fitRecord marshals rec, shortening the error text first, then the args (and
// the cwd as a last resort), with a "…" marker until the line fits logLineMax.
func fitRecord(rec logRecord) ([]byte, error) {
	for range 1000 {
		line, err := json.Marshal(rec)
		if err != nil || len(line) <= logLineMax {
			return line, err
		}
		over := len(line) - logLineMax + len("…")
		switch {
		case len(rec.Err) > len("…"):
			rec.Err = cutMark(rec.Err, over)
		case len(rec.Args) > 0 && longestArg(rec.Args) > 16:
			i := longestArg(rec.Args)
			rec.Args = append([]string(nil), rec.Args...)
			rec.Args[i] = cutMark(rec.Args[i], over)
		case len(rec.Args) > 1:
			// drop trailing args (about "over" bytes at once), ending in a marker
			n, cut := len(rec.Args)-1, 0
			for n > 1 && cut < over {
				cut += len(rec.Args[n]) + 4
				n--
			}
			rec.Args = append(rec.Args[:n:n], "…")
		case len(rec.Cwd) > len("…"):
			rec.Cwd = cutMark(rec.Cwd, over)
		default:
			return line, nil
		}
	}
	return json.Marshal(rec)
}

// longestArg returns the index of the longest element of args.
func longestArg(args []string) int {
	best := 0
	for i, a := range args {
		if len(a) > len(args[best]) {
			best = i
		}
	}
	return best
}

// cutMark removes at least n bytes from the end of s (never splitting a rune)
// and appends "…". An s too short to cut becomes just "…".
func cutMark(s string, n int) string {
	keep := len(s) - n
	if keep <= 0 {
		return "…"
	}
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep] + "…"
}

// buildRev is the VCS revision the binary was built from (11 chars, "+dirty"
// when modified), so stale binaries can be told apart in the log.
func buildRev() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "unknown"
	}
	if len(rev) > 11 {
		rev = rev[:11]
	}
	if dirty {
		rev += "+dirty"
	}
	return rev
}

// redactedFlags take free text that must not reach the log; their values become "<N chars>".
var redactedFlags = map[string]bool{"body": true, "description": true, "title": true, "message": true}

// redactArgs returns a copy of args with the values of the free-text flags
// replaced, in the --f v, --f=v, -f v and -f=v forms. Unquoted free text spills
// into the following words, so every token up to the next "-"-prefixed one (or
// "--") is redacted too, which may hide a trailing repo or ID. Nothing after "--"
// is a flag.
func redactArgs(args []string) []string {
	out := make([]string, len(args))
	copy(out, args)
	for i := 0; i < len(out); i++ {
		a := out[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !redactedFlags[name] {
			continue
		}
		if hasEq {
			out[i] = a[:strings.Index(a, "=")+1] + redacted(a[strings.Index(a, "=")+1:])
		} else if i+1 < len(out) {
			out[i+1] = redacted(out[i+1]) // the value itself, even if it starts with "-"
			i++
		}
		for i+1 < len(out) && !strings.HasPrefix(out[i+1], "-") {
			out[i+1] = redacted(out[i+1])
			i++
		}
	}
	return out
}

func redacted(v string) string { return fmt.Sprintf("<%d chars>", utf8.RuneCountInString(v)) }

// logEntry is a record as read back by `bbs log`.
type logEntry = logRecord

// quotedRe matches a double-quoted span in an error message (user input, e.g. a typo).
var quotedRe = regexp.MustCompile(`"[^"]*"`)

var logKinds = []string{"unknown", "usage", "api", "error", "help", "ok"}

func logMain(args []string) error {
	fs, c := newFlags("log")
	kind := fs.String("kind", "", "only this kind: unknown|usage|api|error (help|ok with BBS_LOG=all)")
	since := fs.String("since", "", "only records on or after this date (YYYY-MM-DD)")
	group := fs.Bool("group", false, "collapse to count, kind, command, error; most frequent first")
	all := fs.Bool("all", false, "also read the rotated bbs.log.1")
	p := pageFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageError("log takes no positional arguments")
	}
	if *kind != "" && !inList(logKinds, *kind) {
		return usageError(fmt.Sprintf("--kind must be one of %s", strings.Join(logKinds, "|")))
	}
	if *since != "" {
		if _, err := time.Parse("2006-01-02", *since); err != nil {
			return usageError("--since must be YYYY-MM-DD")
		}
	}
	if err := checkStart(p); err != nil {
		return err
	}
	c.json = c.json || c.raw

	// Oldest first as written (the rotated file is older), filtered, then reversed.
	var recs []logEntry
	if path := config.LogPath(); path != "" {
		files := []string{path}
		if *all {
			files = []string{path + ".1", path}
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(b), "\n") {
				var r logEntry
				if json.Unmarshal([]byte(l), &r) != nil || r.Kind == "" {
					continue
				}
				if (*kind != "" && r.Kind != *kind) || (*since != "" && len(r.TS) >= 10 && r.TS[:10] < *since) {
					continue
				}
				recs = append(recs, r)
			}
		}
	}
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}

	if *group {
		return logGroups(c, recs, p)
	}
	page, next := pageOf(recs, p)
	if c.json {
		out := make([]any, len(page))
		for i, r := range page {
			out[i] = r
		}
		if err := c.printJSON(out); err != nil {
			return err
		}
		moreHint(next)
		return nil
	}
	rows := make([][]string, len(page))
	for i, r := range page {
		rows[i] = []string{datePart(r.TS), r.Kind, fmt.Sprint(r.Exit), strings.Join(r.Args, " "), trim(r.Err, 160)}
	}
	printTSV([]string{"date", "kind", "exit", "args", "error"}, rows)
	moreHint(next)
	return nil
}

func datePart(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

// pageOf applies --limit/--start (limit 0 = all) and returns the next start, nil when exhausted.
func pageOf[T any](xs []T, p *paging) ([]T, *int) {
	if p.start >= len(xs) {
		return nil, nil
	}
	xs = xs[p.start:]
	if p.limit > 0 && len(xs) > p.limit {
		n := p.start + p.limit
		return xs[:p.limit], &n
	}
	return xs, nil
}

type logGroup struct {
	Count   int    `json:"count"`
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Error   string `json:"error,omitempty"`
}

// commandWordRe matches a literal command word or an alternation (`reopen|resolve`) in a usage line.
var commandWordRe = regexp.MustCompile(`^[a-z][a-z-]*(\|[a-z][a-z-]*)*$`)

// commandPaths lists the command-word sequences of the registered usage lines
// ("pr comment view", "pr thread resolve"), read from the words after the
// command name up to the first argument or flag.
func commandPaths(name string) [][]string {
	c, ok := registry[name]
	if !ok {
		return nil
	}
	var out [][]string
	for _, l := range strings.Split(c.usage, "\n") {
		w := strings.Fields(l)
		if len(w) == 0 || w[0] != name {
			continue
		}
		paths := [][]string{{name}}
		for _, word := range w[1:] {
			if !commandWordRe.MatchString(word) {
				break
			}
			var next [][]string
			for _, p := range paths {
				for _, alt := range strings.Split(word, "|") {
					next = append(next, append(append([]string(nil), p...), alt))
				}
			}
			paths = next
		}
		out = append(out, paths...)
	}
	return out
}

// logCommand is the real command words of a run ("pr comment view", "pr thread
// resolve"), the longest registered path that prefixes args. Otherwise (an
// unknown command) it is the first one or two args, the second only when it
// isn't a flag.
func logCommand(args []string) string {
	var best []string
	if len(args) > 0 {
		for _, p := range commandPaths(args[0]) {
			if len(p) > len(best) && len(p) <= len(args) && reflect.DeepEqual(p, args[:len(p)]) {
				best = p
			}
		}
	}
	if best != nil {
		return strings.Join(best, " ")
	}
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		return args[0] + " " + args[1]
	}
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// logGroups prints the --group view: identical failures collapse, most frequent first.
func logGroups(c *common, recs []logEntry, p *paging) error {
	idx := map[[3]string]int{}
	var groups []logGroup
	for _, r := range recs { // newest first, so ties keep the most recent on top
		g := logGroup{Count: 1, Kind: r.Kind, Command: logCommand(r.Args), Error: quotedRe.ReplaceAllString(oneLine(r.Err), `""`)}
		key := [3]string{g.Kind, g.Command, g.Error}
		if i, ok := idx[key]; ok {
			groups[i].Count++
			continue
		}
		idx[key] = len(groups)
		groups = append(groups, g)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Count > groups[j].Count })
	page, next := pageOf(groups, p)
	if c.json {
		out := make([]any, len(page))
		for i, g := range page {
			out[i] = g
		}
		if err := c.printJSON(out); err != nil {
			return err
		}
		moreHint(next)
		return nil
	}
	rows := make([][]string, len(page))
	for i, g := range page {
		rows[i] = []string{fmt.Sprint(g.Count), g.Kind, g.Command, trim(g.Error, 160)}
	}
	printTSV([]string{"count", "kind", "command", "error"}, rows)
	moreHint(next)
	return nil
}
