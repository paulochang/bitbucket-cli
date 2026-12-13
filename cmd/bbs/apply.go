package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// applyFlag registers --apply on a write command. Without it the command does the
// reads it needs, prints what it would do and sends no POST, PUT or DELETE.
func applyFlag(fs *flag.FlagSet, c *common) {
	fs.BoolVar(&c.apply, "apply", false, "send the write (default: dry run, nothing is sent)")
}

// would reports a dry run: one `would WHAT (add --apply)` line on stdout, or with
// --json the object {"dryRun":true,"would":"WHAT"} plus `dry run: add --apply to write` on stderr. WHAT may name several steps.
func (c *common) would(what string) error {
	if c.json {
		// The JSON has no inline hint, so the convention's stderr line carries it.
		fmt.Fprintln(os.Stderr, "dry run: add --apply to write")
		return c.printJSON(map[string]any{"dryRun": true, "would": what})
	}
	fmt.Println("would " + what + " (add --apply)")
	return nil
}

// prNoop reports a write that has nothing to do: `nothing to do: LINE` on stderr,
// exit 0. Under --json the unchanged object (when there is one) goes to stdout.
func prNoop(c *common, line string, resp any) error {
	fmt.Fprintln(os.Stderr, "nothing to do: "+line)
	if c.json && resp != nil {
		return c.printJSON(resp)
	}
	return nil
}

// warn prints `warning: LINE` on stderr.
func warn(line string) { fmt.Fprintln(os.Stderr, "warning: "+line) }

// chars renders a text length for a dry-run line: "1 char", "42 chars".
func chars(s string) string {
	n := len([]rune(s))
	if n == 1 {
		return "1 char"
	}
	return fmt.Sprintf("%d chars", n)
}

// joinSteps joins the steps of a multi-step write into one dry-run line.
func joinSteps(steps []string) string { return strings.Join(steps, ", ") }
