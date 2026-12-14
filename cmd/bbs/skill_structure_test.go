package main

// Skill-structure tests: SKILL.md is the only entry point, so it stays small,
// its description stays short, every references/*.md file is linked from it
// and every relative link resolves. drift_test.go reads SKILL.md plus all
// references as one text.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// skillBudget is the SKILL.md byte budget: measured 15302 bytes after the
// split, plus about 15%. Raise it only on purpose; move detail to references/.
const skillBudget = 17600

// skillDescriptionMax caps the frontmatter description (it loads in every session).
const skillDescriptionMax = 600

// A path-like span or markdown link that ends in .md, resolved against the file it is in.
var mdLinkRe = regexp.MustCompile("`([A-Za-z0-9_./-]+\\.md)`|\\]\\(([^)#\\s]+\\.md)")

// skillDescription returns the frontmatter description, also when the YAML
// value continues on indented lines or uses a `>` / `|` block.
func skillDescription(t *testing.T) string {
	t.Helper()
	lines := strings.Split(readDoc(t, skillPath), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		t.Fatal("SKILL.md has no frontmatter")
	}
	for i := 1; i < len(lines) && strings.TrimSpace(lines[i]) != "---"; i++ {
		v, ok := strings.CutPrefix(lines[i], "description:")
		if !ok {
			continue
		}
		parts := []string{strings.TrimSpace(v)}
		for j := i + 1; j < len(lines) && (strings.HasPrefix(lines[j], " ") || strings.HasPrefix(lines[j], "\t")); j++ {
			parts = append(parts, strings.TrimSpace(lines[j]))
		}
		d := strings.TrimSpace(strings.Join(parts, " "))
		d = strings.TrimSpace(strings.TrimLeft(d, ">|-+ "))
		return d
	}
	t.Fatal("SKILL.md has no `description:` frontmatter line")
	return ""
}

// Prevents: SKILL.md growing back into one large file.
func TestSkillSizeBudget(t *testing.T) {
	fi, err := os.Stat(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > skillBudget {
		t.Errorf("%s is %d bytes, over the %d budget: move detail to references/", skillPath, fi.Size(), skillBudget)
	}
}

// Prevents: a long description that loads in every session, and one that lost
// the words the skill must trigger on.
func TestSkillDescription(t *testing.T) {
	d := skillDescription(t)
	if n := len(d); n > skillDescriptionMax {
		t.Errorf("description is %d bytes, over %d: keep it to one or two sentences", n, skillDescriptionMax)
	}
	low := strings.ToLower(d)
	for _, w := range []string{"bitbucket", "pull request", "tags", "compare", "build status", "reviewer", "proj/repo", "not github", "not the homebrew `bb`"} {
		if !strings.Contains(low, w) {
			t.Errorf("description no longer mentions %q", w)
		}
	}
}

// Prevents: a frontmatter that is not valid YAML. An unquoted description with
// ": " or " #" in it fails with "mapping values are not allowed in this
// context", so a one-line description must be double-quoted (with no `"` or
// `\` inside, which would need escaping); a `>` or `|` block is fine.
func TestSkillDescriptionIsValidYAML(t *testing.T) {
	m := regexp.MustCompile(`(?m)^description:[ \t]*(.*)$`).FindStringSubmatch(readDoc(t, skillPath))
	if m == nil {
		t.Fatal("SKILL.md has no `description:` frontmatter line")
	}
	v := strings.TrimSpace(m[1])
	if strings.HasPrefix(v, ">") || strings.HasPrefix(v, "|") {
		return
	}
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		t.Fatalf("description must be a double-quoted string or a > / | block, got %.40q…", v)
	}
	if strings.ContainsAny(v[1:len(v)-1], "\"\\") {
		t.Errorf("description contains \" or \\, which would need YAML escaping")
	}
}

// Prevents: a link (in SKILL.md or a reference, resolved against that file's
// own folder) to a file that does not exist, and a reference file SKILL.md
// never links (the agent only finds a reference through SKILL.md).
func TestSkillReferencesLinked(t *testing.T) {
	files := skillFiles(t)
	linked := map[string]bool{} // links from SKILL.md, relative to the skill folder
	for i, f := range files {
		for _, m := range mdLinkRe.FindAllStringSubmatch(readDoc(t, f), -1) {
			l := m[1] + m[2]
			if strings.Contains(l, "://") {
				continue
			}
			target := filepath.Join(filepath.Dir(f), l)
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s links %s, which does not exist", f, l)
			}
			if i == 0 {
				rel, _ := filepath.Rel(skillDir, target)
				linked[rel] = true
			}
		}
	}
	for _, f := range files[1:] {
		rel, _ := filepath.Rel(skillDir, f)
		if !linked[rel] {
			t.Errorf("%s exists but SKILL.md does not link it", rel)
		}
	}
}

// Prevents: a second SKILL.md inside the skill folder (agents would load it as another skill).
func TestSkillNoNested(t *testing.T) {
	err := filepath.Walk(skillDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Name() == "SKILL.md" && filepath.Clean(p) != filepath.Clean(skillPath) {
			t.Errorf("nested %s: only %s may exist", p, skillPath)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
