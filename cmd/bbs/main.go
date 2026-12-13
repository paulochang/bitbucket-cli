// Command bbs is a token-efficient CLI for Bitbucket Server/Data Center.
//
// Commands self-register from their own files via register() in an init func,
// so adding a command never requires editing this file.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

// cmd is a top-level command. usage holds one or more lines (each indented by
// the dispatcher); order sorts the usage listing (ties broken by name).
type cmd struct {
	name  string
	usage string
	order int
	run   func(args []string) error
}

var registry = map[string]cmd{}

// register adds a command to the dispatcher; call it from an init func.
func register(c cmd) {
	if _, dup := registry[c.name]; dup {
		panic("duplicate command " + c.name)
	}
	registry[c.name] = c
}

type usageError string

func (e usageError) Error() string { return string(e) }

// errNoCommand is returned for a bare `bbs`; main prints the full help for it.
var errNoCommand = usageError("missing command")

// unknownError is a one-line usage error (no full usage dump, to save tokens).
type unknownError string

func (e unknownError) Error() string { return string(e) }

func buildUsage() string {
	cmds := make([]cmd, 0, len(registry))
	for _, c := range registry {
		cmds = append(cmds, c)
	}
	sort.Slice(cmds, func(i, j int) bool {
		if cmds[i].order != cmds[j].order {
			return cmds[i].order < cmds[j].order
		}
		return cmds[i].name < cmds[j].name
	})
	var b strings.Builder
	b.WriteString("bbs - Bitbucket Server CLI (token-efficient)\n\nUsage: bbs <command> [flags]\n\nCommands:\n")
	for _, c := range cmds {
		for _, l := range strings.Split(strings.TrimRight(c.usage, "\n"), "\n") {
			b.WriteString("  " + l + "\n")
		}
	}
	b.WriteString(`
Repo args: PROJ/repo as first positional; omitted = inferred from 'git remote get-url origin'.
Lists: tab-separated with one header line; if more results exist stderr gets '(more: --start N)' (stdout carries records only). No results: empty stdout, 'no results' on stderr, exit 0 (when only part of the output is empty: 'no results: PART'; --json/--raw: [], silent).
All commands accept --json (pruned), --raw (full response), --insecure, --ca-file; a flag value that looks like a flag (-x, --x) must be written --flag=-x; list commands accept --limit N (default 25, 0 = all) and --start N (exceptions: pr changes|commits and file ls default to all, file ls --recursive to 1000, file find to 200; search --limit counts files and 0 = the server's default; pr comments has --limit on threads only, no --start).
--json keeps Bitbucket's REST field names, minus links, avatars, nulls and empty values; repository and project objects collapse to 'PROJ/repo' and 'KEY'.
Writes: a command marked (write) is a dry run until --apply (reads run, nothing is sent; one "would ..." line on stdout); no-ops print "nothing to do: ..." and skipped items "warning: ..." on stderr, exit 0.
Help: 'bbs help <command>' or 'bbs <command> [sub] -h' prints just that usage and flags; -h after a bad flag gives the usage error, not help. 'bbs --version' prints 'bbs X.Y.Z (rev)'.
Usage log: failed runs are logged locally to <config dir>/bbs.log (0600): args (--body, --description, --title, --message values redacted), error text, cwd; BBS_LOG=off disables it, BBS_LOG=all also logs successes.
Environment: BITBUCKET_URL BITBUCKET_TOKEN BITBUCKET_INSECURE BITBUCKET_CA_FILE BITBUCKET_CONFIG BBS_LOG BBS_LOG_FILE
`)
	return b.String()
}

func main() {
	start := time.Now()
	args := os.Args[1:]
	err := run(args)
	code, kind := 0, logKind(err)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	case err == errNoCommand:
		// Bare `bbs`: the one usage error that shows the full help.
		fmt.Fprintf(os.Stderr, "error: %v\n\n%s", err, buildUsage())
		code = 2
	case errors.As(err, new(unknownError)), errors.As(err, new(usageError)):
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		code = 2
	default:
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		code = 1
	}
	logRun(args, err, code, kind, time.Since(start))
	os.Exit(code)
}

func run(args []string) error {
	if len(args) == 0 {
		return errNoCommand
	}
	name, rest := args[0], args[1:]
	if name == "--version" && len(rest) == 0 {
		fmt.Print(versionLine())
		return nil
	}
	if name == "help" || name == "-h" || name == "--help" {
		if name == "help" && len(rest) > 0 {
			// `help A B` is `A B -h`: the same routing, so the same text and the same errors.
			c, ok := registry[rest[0]]
			if !ok {
				return unknownError(fmt.Sprintf("unknown command %q (run 'bbs --help')", rest[0]))
			}
			return c.run(append(append([]string{}, rest[1:]...), "-h"))
		}
		fmt.Print(buildUsage())
		return nil
	}
	c, ok := registry[name]
	if !ok {
		return unknownError(fmt.Sprintf("unknown command %q (run 'bbs --help')", name))
	}
	return c.run(rest)
}

func isHelpArg(a string) bool { return a == "-h" || a == "--help" || a == "help" }

// groupUsage returns just one command group's usage lines.
func groupUsage(c cmd) string {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimRight(c.usage, "\n"), "\n") {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// nestedSub matches a lowercase word like "view" or "resolve|reopen" in a usage
// line's third position: a nested subcommand, as opposed to "[PROJ/repo]" or "ID".
var nestedSub = regexp.MustCompile(`^[a-z][a-z|-]*$`)

// flagUsage prints a subcommand's usage line and its own flags (not Go's raw
// format) to stdout; set as fs.Usage so -h exits 0 with a compact message. The
// flag set name is matched word by word against the registry's usage lines:
// "pr diff", "pr comment view" (a "|" in a line's word lists alternatives).
// A two-word name skips lines whose third word is a nested subcommand, so
// "pr comment" finds the plain `pr comment ...` line, not `pr comment view ...`.
func flagUsage(fs *flag.FlagSet) {
	name := strings.Fields(fs.Name())
	if c, ok := registry[name[0]]; ok {
		for _, l := range strings.Split(c.usage, "\n") {
			w := strings.Fields(l)
			if len(w) == 0 || w[0] != name[0] {
				continue
			}
			if len(name) == 2 && len(w) > 2 && nestedSub.MatchString(w[2]) {
				continue
			}
			if usageWordsMatch(w, name) {
				fmt.Println(l)
				break
			}
		}
	}
	common := map[string]bool{"json": true, "raw": true, "insecure": true, "ca-file": true}
	fs.VisitAll(func(f *flag.Flag) {
		if common[f.Name] {
			return
		}
		d := ""
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" && f.DefValue != "-1" {
			d = " (default " + f.DefValue + ")"
		}
		dash := "--"
		if len(f.Name) == 1 { // -n, -r, -l: shown as the usage lines write them
			dash = "-"
		}
		fmt.Printf("  %s%s  %s%s\n", dash, f.Name, f.Usage, d)
	})
	fmt.Println("  (also --json --raw --insecure --ca-file)")
}

// usageWordsMatch reports whether the line's words start with name's words,
// where each line word may list alternatives ("view|edit").
func usageWordsMatch(w, name []string) bool {
	if len(w) < len(name) {
		return false
	}
	for i, n := range name {
		if i > 0 && !inList(strings.Split(w[i], "|"), n) {
			return false
		}
	}
	return true
}

func inList(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
