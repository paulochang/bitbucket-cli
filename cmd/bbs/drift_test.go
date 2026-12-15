package main

// Contract tests: the top-level help text, the dispatch code, each leaf's
// FlagSet, SKILL.md and the env vars read by the code must not silently drift
// apart. Everything runs in-process and offline, with an empty environment and
// a nonexistent config, so a help path that loads config or touches HTTP fails.

import (
	"errors"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	skillDir  = "../../skill/bitbucket-cli"
	skillPath = skillDir + "/SKILL.md"
)

var (
	wordRe    = regexp.MustCompile(`^[a-z][a-z|-]*$`)
	longFlag  = regexp.MustCompile(`--[a-z][a-z-]*`)
	usageFlag = regexp.MustCompile(`(?:^|[\s\[|(])(--?[a-z][a-z-]*)`)
	helpFlag  = regexp.MustCompile(`(?m)^  (--?[a-z][a-z-]*)  `)
	spanRe    = regexp.MustCompile("`([^`\\n]+)`")
	envRe     = regexp.MustCompile(`\b(?:BITBUCKET|BBS)_[A-Z_]+\b`)
	commonFl  = map[string]bool{"--json": true, "--raw": true, "--insecure": true, "--ca-file": true}
	// --limit/--start are described once for all list commands in the top-level help, not per line.
	pagingFl = map[string]bool{"--limit": true, "--start": true}
)

// inv is the command inventory read from the dispatch code.
type inv struct {
	paths  map[string]bool // every command path that can be run: "pr diff", "pr comment", "me"
	groups map[string]bool // paths that route to subcommands ("pr", "pr thread", "pr comment")
	only   map[string]bool // groups that are not also commands themselves
}

func parseDir(t *testing.T, dir string) []*ast.File {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range ents {
		if n := e.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, n), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
	}
	return files
}

func strLit(e ast.Expr) (string, bool) {
	if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
		s, err := strconv.Unquote(b.Value)
		return s, err == nil
	}
	return "", false
}

// codeInventory reads register(cmd{name: "x"}) and dispatch/dispatchOr("grp", subs{"k": ...}) calls.
func codeInventory(t *testing.T) inv {
	t.Helper()
	v := inv{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	for _, f := range parseDir(t, ".") {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, _ := call.Fun.(*ast.Ident)
			switch {
			case fn != nil && fn.Name == "register" && len(call.Args) == 1:
				if cl, ok := call.Args[0].(*ast.CompositeLit); ok {
					for _, el := range cl.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "name" {
							if s, ok := strLit(kv.Value); ok {
								v.paths[s] = true
							}
						}
					}
				}
			case fn != nil && (fn.Name == "dispatch" || fn.Name == "dispatchOr") && len(call.Args) >= 2:
				if _, fwd := call.Args[0].(*ast.Ident); fwd {
					return true // dispatch forwarding its own parameters to dispatchOr
				}
				grp, ok := strLit(call.Args[0])
				cl, ok2 := call.Args[1].(*ast.CompositeLit)
				if !ok || !ok2 {
					t.Fatalf("dispatch call needs a literal group name and subs{...} literal; the drift tests can't read it")
				}
				v.groups[grp] = true
				if fn.Name == "dispatch" {
					v.only[grp] = true
				}
				for _, el := range cl.Elts {
					if s, ok := strLit(el.(*ast.KeyValueExpr).Key); ok {
						v.paths[grp+" "+s] = true
					}
				}
			}
			return true
		})
	}
	for g := range v.only {
		delete(v.paths, g)
	}
	return v
}

// helpLine is one line of the top-level help's command list.
type helpLine struct {
	text  string
	paths []string // "pr thread reopen|resolve" expands to two paths
}

// expand turns leading command words (alternatives joined by "|") into paths.
func expand(words []string) []string {
	paths := []string{""}
	for _, w := range words {
		var next []string
		for _, p := range paths {
			for _, alt := range strings.Split(w, "|") {
				next = append(next, strings.TrimSpace(p+" "+alt))
			}
		}
		paths = next
	}
	return paths
}

// leadingWords returns the leading command words of s (stops at [R], ID, --flag, ...).
func leadingWords(s string) []string {
	var ws []string
	for _, w := range strings.Fields(s) {
		w = strings.ReplaceAll(w, `\`, "")
		if !wordRe.MatchString(w) {
			break
		}
		ws = append(ws, w)
	}
	return ws
}

func rootHelp(t *testing.T) string {
	t.Helper()
	out, err := helpOut(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// helpLines parses the "Commands:" block; a synopsis ends at the first run of two spaces.
func helpLines(t *testing.T) []helpLine {
	t.Helper()
	var ls []helpLine
	in := false
	for _, l := range strings.Split(rootHelp(t), "\n") {
		if l == "Commands:" {
			in = true
			continue
		}
		if !in || strings.TrimSpace(l) == "" {
			if in {
				break
			}
			continue
		}
		l = strings.TrimPrefix(l, "  ")
		syn, _, _ := strings.Cut(l, "  ")
		ls = append(ls, helpLine{l, expand(leadingWords(syn))})
	}
	return ls
}

// helpOut runs bbs in-process with no credentials and no readable config and returns stdout.
func helpOut(t *testing.T, args ...string) (string, error) {
	t.Helper()
	for _, k := range []string{"BITBUCKET_URL", "BITBUCKET_TOKEN", "BITBUCKET_INSECURE", "BITBUCKET_CA_FILE", "BBS_LOG", "BBS_LOG_FILE"} {
		t.Setenv(k, "")
	}
	noGitRepo(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	var err error
	out := capture(func() { err = run(args) })
	if errors.Is(err, flag.ErrHelp) {
		err = nil
	}
	return out, err
}

func sortedKeys(m map[string]bool) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// skillText is SKILL.md plus every references/*.md, as one text: a phantom flag
// or command must be caught in either, and a command may be covered in either.
func skillText(t *testing.T) string {
	t.Helper()
	text := ""
	for _, f := range skillFiles(t) {
		text += "\n" + readDoc(t, f)
	}
	return text
}

// skillFiles lists SKILL.md first, then the sorted references/*.md. It fails
// on a glob error and when no reference exists, so a moved folder is noticed.
func skillFiles(t *testing.T) []string {
	t.Helper()
	refs, err := filepath.Glob(skillDir + "/references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) == 0 {
		t.Fatalf("no %s/references/*.md found", skillDir)
	}
	sort.Strings(refs)
	return append([]string{skillPath}, refs...)
}

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Prevents: a command added or removed in code but not in `bbs --help` (or the reverse).
func TestDriftUsageMatchesDispatch(t *testing.T) {
	code := codeInventory(t)
	doc := map[string]bool{}
	for _, l := range helpLines(t) {
		for _, p := range l.paths {
			doc[p] = true
		}
	}
	for _, p := range sortedKeys(code.paths) {
		if !doc[p] {
			t.Errorf("command %q is dispatched in code but has no line in the top-level help (usage field of its register call)", p)
		}
	}
	for _, p := range sortedKeys(doc) {
		if !code.paths[p] {
			t.Errorf("top-level help lists %q but no dispatch case or register call implements it", p)
		}
	}
}

// Prevents: `-h`/`--help`/`help` failing, or loading config or calling the server, at any level.
func TestDriftHelpAtEveryLevel(t *testing.T) {
	check := func(args ...string) {
		out, err := helpOut(t, args...)
		if err != nil || strings.TrimSpace(out) == "" || strings.Contains(out, "error:") {
			t.Errorf("`bbs %s` must exit 0 with help text; got err=%v, output %q", strings.Join(args, " "), err, out)
		}
	}
	check("-h")
	check("--help")
	check("help")
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		check(append(strings.Fields(p), "-h")...)
		check(append(strings.Fields(p), "--help")...)
	}
	for _, g := range sortedKeys(code.groups) {
		check(append(strings.Fields(g), "-h")...)
		check(append(strings.Fields(g), "--help")...)
		check(append(strings.Fields(g), "help")...)
	}
	for _, p := range sortedKeys(code.paths) {
		check("help", strings.Fields(p)[0])
	}
}

// helpFor returns the help-line text of the line documenting path.
func helpFor(t *testing.T, path string) (string, bool) {
	for _, l := range helpLines(t) {
		for _, p := range l.paths {
			if p == path {
				return l.text, true
			}
		}
	}
	return "", false
}

// registeredFlags returns the flags a leaf's `-h` lists (shared flags excluded), e.g. "--limit", "-n".
func registeredFlags(t *testing.T, path string) (flags map[string]bool, out string) {
	t.Helper()
	out, err := helpOut(t, append(strings.Fields(path), "-h")...)
	if err != nil {
		t.Fatalf("`bbs %s -h`: %v", path, err)
	}
	flags = map[string]bool{}
	for _, m := range helpFlag.FindAllStringSubmatch(out, -1) {
		flags[m[1]] = true
	}
	return flags, out
}

// Prevents: a flag in a command's help line that its FlagSet lacks, or a registered flag its help line omits.
func TestDriftUsageFlagsMatchLeafFlags(t *testing.T) {
	code := codeInventory(t)
	for _, p := range sortedKeys(code.paths) {
		line, ok := helpFor(t, p)
		if !ok {
			continue // reported by TestDriftUsageMatchesDispatch
		}
		reg, out := registeredFlags(t, p)
		syn, _, _ := strings.Cut(line, "  ")
		if !strings.Contains(out, syn) {
			t.Errorf("`bbs %s -h` does not print its own help line %q (flagUsage found no matching line)", p, syn)
		}
		inLine := map[string]bool{}
		for _, m := range usageFlag.FindAllStringSubmatch(line, -1) {
			if !commonFl[m[1]] {
				inLine[m[1]] = true
			}
		}
		for f := range inLine {
			if f != "-h" && !reg[f] {
				t.Errorf("help line of `%s` mentions %s, but `bbs %s -h` does not register it", p, f, p)
			}
		}
		for f := range reg {
			if !inLine[f] && !pagingFl[f] {
				t.Errorf("`bbs %s -h` registers %s, but the help line of `%s` never mentions it", p, f, p)
			}
		}
	}
}

// Prevents: SKILL.md (or a README) documenting a flag that no command registers.
func TestDriftDocFlagsAreRegistered(t *testing.T) {
	known := map[string]bool{"--help": true}
	for f := range commonFl {
		known[f] = true
	}
	for p := range codeInventory(t).paths {
		reg, _ := registeredFlags(t, p)
		for f := range reg {
			known[f] = true
		}
	}
	// Flags the docs mention on purpose although bbs has none (negative statements).
	allow := map[string]bool{
		"--details": true, // "No `branch list --details`" in Known gaps
		"--suggest": true, // "There is no `--suggest` flag"
		"--dry-run": true, // a scripts/release.sh flag in the README release steps
		"--forget":  true, // `pkgutil --forget` in the README uninstall steps (same as the .dmg README.txt)
		"--version": true, // the root flag (run in main.go), not a leaf flag
	}
	docs := skillFiles(t)
	if m, _ := filepath.Glob("../../README*"); len(m) > 0 {
		docs = append(docs, m...)
	}
	for _, d := range docs {
		seen := map[string]bool{}
		for _, f := range longFlag.FindAllString(readDoc(t, d), -1) {
			if !known[f] && !allow[f] && !seen[f] {
				seen[f] = true
				t.Errorf("%s mentions %s, which no bbs command registers (fix the doc, or add it to the allowlist in drift_test.go if it is another tool's flag)", d, f)
			}
		}
	}
}

// A span without the `bbs ` prefix ("`tag list [R]`") counts as coverage, but only `bbs ` spans must name real paths.
// Prevents: a command missing from SKILL.md, or SKILL.md naming a `bbs <path>` that does not exist.
func TestDriftSkillCoversCommands(t *testing.T) {
	code := codeInventory(t)
	known := map[string]bool{}
	for p := range code.paths {
		known[p] = true
	}
	for g := range code.groups {
		known[g] = true
	}
	covered := map[string]bool{}
	// Every file's `bbs ...` spans must name real commands; only SKILL.md itself
	// counts as coverage, so it stays the index of every command.
	for i, file := range skillFiles(t) {
		for _, m := range spanRe.FindAllStringSubmatch(readDoc(t, file), -1) {
			span := strings.TrimSpace(m[1])
			isBbs := strings.HasPrefix(span, "bbs ")
			ws := leadingWords(strings.TrimPrefix(span, "bbs "))
			if len(ws) > 0 && (ws[0] == "help" || ws[0] == "-h") {
				continue // `bbs help pr`: the help alias, not a command
			}
			for len(ws) > 0 && ws[len(ws)-1] == "help" {
				ws = ws[:len(ws)-1] // `bbs pr comment help`
			}
			if len(ws) == 0 {
				continue // `bbs <command>`, `bbs --help`, `bbs -- -foo`: no command words
			}
			for _, p := range expand(ws) {
				if known[p] {
					if i == 0 {
						covered[p] = true
					}
				} else if isBbs {
					t.Errorf("%s has the code span `%s`, but %q is not a bbs command or group", file, m[1], p)
				}
			}
		}
	}
	for _, p := range sortedKeys(code.paths) {
		if !covered[p] {
			t.Errorf("%s never mentions the command `bbs %s` in a code span (add a row or sentence for it; references alone don't count)", skillPath, p)
		}
	}
}

// Prevents: the help's Environment line naming vars the code does not read, or omitting ones it does.
func TestDriftEnvironmentLine(t *testing.T) {
	// Read by the code but not configuration: set by Claude Code, only tags the log record.
	notConfig := map[string]bool{"CLAUDECODE": true}
	inCode := map[string]bool{}
	for _, dir := range []string{".", "../../internal/config", "../../internal/client"} {
		for _, f := range parseDir(t, dir) {
			ast.Inspect(f, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 1 {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Getenv" || sel.Sel.Name == "LookupEnv") {
						if s, ok := strLit(call.Args[0]); ok && !notConfig[s] {
							inCode[s] = true
						}
					}
				}
				return true
			})
		}
	}
	line := ""
	for _, l := range strings.Split(rootHelp(t), "\n") {
		if strings.HasPrefix(l, "Environment:") {
			line = l
		}
	}
	if line == "" {
		t.Fatal("the top-level help has no `Environment:` line (buildUsage in main.go)")
	}
	inHelp := map[string]bool{}
	for _, v := range envRe.FindAllString(line, -1) {
		inHelp[v] = true
	}
	skill := skillText(t)
	for _, v := range sortedKeys(inCode) {
		if !inHelp[v] {
			t.Errorf("code reads %s but the Environment line of `bbs --help` (buildUsage in main.go) omits it", v)
		}
		if !strings.Contains(skill, v) {
			t.Errorf("code reads %s but %s and its references never mention it", v, skillPath)
		}
	}
	for _, v := range sortedKeys(inHelp) {
		if !inCode[v] {
			t.Errorf("the Environment line of `bbs --help` lists %s, but no os.Getenv/LookupEnv in the code reads it", v)
		}
	}
}
