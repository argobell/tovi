package resources

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestResources(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "skills/z/SKILL.md", header+"review")
	write(t, dir, "skills/check/SKILL.md", header+"skill")
	write(t, dir, "prompts/z.md", "\n  Fallback description  \nMore")
	path := write(t, dir, "prompts/check.md", "---\ndescription: Check tests\nargument-hint: package\ndisable-model-invocation: ignored\n---\nCheck $1")
	r := Load(Config{CWD: dir, SkillsDir: "skills", PromptsDir: "prompts"})
	skills, templates := r.Skills(), r.Templates()
	if len(skills) != 2 || skills[0].Name != "check" || len(templates) != 2 || len(r.Diagnostics()) != 0 {
		t.Fatal(skills, templates, r.Diagnostics())
	}
	want := PromptTemplate{Name: "check", Path: path, Description: "Check tests", ArgumentHint: "package", Content: "Check $1"}
	if templates[0] != want || templates[1].Description != "Fallback description" {
		t.Fatal(templates)
	}
	skills[0].Name = "changed"
	templates[0].Content = "changed"
	if r.Skills()[0].Name != "check" || r.Templates()[0] != want {
		t.Fatal("resources changed through snapshot")
	}
	if got, err := r.Expand("/check agent"); err != nil || got != "Check agent" {
		t.Fatal(got, err)
	}
	if got, err := r.Expand("/skill:check"); err != nil || !strings.Contains(got, "\nskill\n") {
		t.Fatal(got, err)
	}
	if got, err := Load(Config{}).Expand("/check agent"); err != nil || got != "/check agent" {
		t.Fatal(got, err)
	}
}

func TestConcurrentExpansion(t *testing.T) {
	dir := t.TempDir()
	path := write(t, dir, "review/SKILL.md", header+"body")
	bad := write(t, dir, "bad/SKILL.md", "missing description")
	r := Load(Config{SkillsDir: dir})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if got, err := r.Expand("/skill:review"); got != "/skill:review" || !errors.Is(err, os.ErrNotExist) {
				t.Error(got, err)
			}
			d := r.Diagnostics()
			if len(d) != 1 || d[0].Path != bad {
				t.Error(d)
				return
			}
			d[0].Path = ""
		})
	}
	wg.Wait()
	if d := r.Diagnostics(); len(d) != 1 || d[0].Path != bad {
		t.Fatal(d)
	}
}

func TestFileFields(t *testing.T) {
	dir := t.TempDir()
	const fields = "---\nname: override\npath: wrong\ncontent: wrong\ndescription: Check\n---\nbody"
	skill := write(t, dir, "skills/example/SKILL.md", fields)
	template := write(t, dir, "prompts/check.md", fields)
	r := Load(Config{CWD: dir, SkillsDir: "skills", PromptsDir: "prompts"})
	if got := r.Skills(); len(got) != 1 || got[0].Name != "override" || got[0].Path != skill {
		t.Fatal(got)
	}
	if got := r.Templates(); len(got) != 1 || got[0].Name != "check" || got[0].Path != template || got[0].Content != "body" {
		t.Fatal(got)
	}
}

func TestResourceOrder(t *testing.T) {
	dir := t.TempDir()
	const body = "---\nname: z\ndescription: test\n---\n"
	first := write(t, dir, "skills/a/SKILL.md", body+"first")
	write(t, dir, "skills/b/SKILL.md", header+"second")
	duplicate := write(t, dir, "skills/c/SKILL.md", body+"duplicate")
	write(t, dir, "prompts/x.md", "x")
	write(t, dir, "prompts/x-1.md", "x-1")
	r := Load(Config{CWD: dir, SkillsDir: "skills", PromptsDir: "prompts"})
	if got := r.Skills(); len(got) != 2 || got[0].Name != "b" || got[1].Path != first {
		t.Fatal(got)
	}
	if got := r.Templates(); len(got) != 2 || got[0].Name != "x" || got[1].Name != "x-1" {
		t.Fatal(got)
	}
	if got := r.Diagnostics(); len(got) != 1 || got[0].Path != duplicate || !strings.Contains(got[0].Message, first) {
		t.Fatal(got)
	}
}
