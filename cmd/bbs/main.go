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
Lists: tab-separated with one header line; if more results exist the last line is '(more: --start N)'.
All commands accept --json (pruned), --raw (full response), --insecure, --ca-file; list commands accept --limit N (default 25, 0 = all) and --start N (exceptions: pr changes|commits default to all; pr comments has --limit on threads only, no --start).
Help: 'bbs help <command>' or 'bbs <command> [sub] -h' prints just that usage and flags.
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
	if name == "help" || name == "-h" || name == "--help" {
		if name == "help" && len(rest) > 0 {
			if c, ok := registry[rest[0]]; ok {
				fmt.Print(groupUsage(c))
				return nil
			}
			return unknownError(fmt.Sprintf("unknown command %q (run 'bbs --help')", rest[0]))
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

// flagUsage prints a subcommand's usage line and its own flags (not Go's raw
// format) to stdout; set as fs.Usage so -h exits 0 with a compact message.
func flagUsage(fs *flag.FlagSet) {
	name := fs.Name()
	first, sub, _ := strings.Cut(name, " ")
	if c, ok := registry[first]; ok {
		for _, l := range strings.Split(c.usage, "\n") {
			w := strings.Fields(l)
			if len(w) == 0 || w[0] != first {
				continue
			}
			if sub == "" || (len(w) > 1 && inList(strings.Split(w[1], "|"), sub)) {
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
		fmt.Printf("  --%s  %s%s\n", f.Name, f.Usage, d)
	})
	fmt.Println("  (also --json --raw --insecure --ca-file)")
}

func inList(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
