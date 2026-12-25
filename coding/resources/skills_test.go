package resources

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root, name, body string) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

const header = "---\r\ndescription: Review code\r\ndisable-model-invocation: true\r\n---\r\n"

func TestLoadSkills(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "group/review/SKILL.md", header+"review")
	write(t, dir, "group/review/example/SKILL.md", header+"ignored")
	bad := write(t, dir, "bad/SKILL.md", "no metadata")
	write(t, dir, "extra.md", "---\nname: check\ndescription: >\n  Check tests\n---\nbody")
	write(t, dir, "README.md", "not a skill")
	skills, d := loadSkills(dir)
	if len(skills) != 2 || skills[1].Description != "Review code" || !skills[1].DisableModelInvocation || skills[0].Description != "Check tests\n" || len(d) != 1 || d[0].Path != bad || d[0].Message == "" {
		t.Fatal(skills, d)
	}
}

func TestExpandSkill(t *testing.T) {
	dir := t.TempDir()
	path := write(t, dir, "review/SKILL.md", header+"old")
	skills, _ := loadSkills(dir)
	write(t, dir, "review/SKILL.md", header+"new\n")
	input := "/skill:review first\nsecond"
	want := "<skill name=\"review\" location=\"" + path + "\">\nReferences are relative to " + filepath.Dir(path) + ".\n\nnew\n</skill>\n\nfirst\nsecond"
	for in, out := range map[string]string{input: want, "/skill:none": "/skill:none", "hello": "hello", "/skill:": "/skill:"} {
		if got, err := expandSkill(in, skills); got != out || err != nil {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var fileErr *os.PathError
	if got, err := expandSkill(input, skills); got != input || !errors.As(err, &fileErr) || fileErr.Path != path {
		t.Fatal(got, err)
	}
}
