package resources

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Skill struct {
	Name                   string
	Description            string
	Path                   string
	DisableModelInvocation bool
}

type skillMetadata struct {
	Name                   string `yaml:"name"`
	Description            string `yaml:"description"`
	DisableModelInvocation bool   `yaml:"disable-model-invocation"`
}

var skillName = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")

func LoadSkills(dir string) (map[string]Skill, []Diagnostic) {
	skills := make(map[string]Skill)
	var diagnostics []Diagnostic
	if dir == "" {
		return skills, nil
	}
	warn := func(path, msg string) { diagnostics = append(diagnostics, Diagnostic{path, msg}) }
	root, err := filepath.Abs(dir)
	if err != nil {
		warn(dir, err.Error())
		return skills, diagnostics
	}
	load := func(path string) {
		var meta skillMetadata
		_, err := readMarkdown(path, &meta)
		if err != nil {
			warn(path, err.Error())
			return
		}
		if strings.TrimSpace(meta.Description) == "" {
			if filepath.Base(path) == "SKILL.md" {
				warn(path, "description is required")
			}
			return
		}
		name := meta.Name
		if name == "" {
			name = filepath.Base(filepath.Dir(path))
		}
		if len(name) > 64 || !skillName.MatchString(name) {
			warn(path, "invalid skill name: "+name)
		}
		if len([]rune(meta.Description)) > 1024 {
			warn(path, "description exceeds 1024 characters")
		}
		if prev, ok := skills[name]; ok {
			warn(path, "duplicate skill already loaded from "+prev.Path)
			return
		}
		skills[name] = Skill{name, meta.Description, path, meta.DisableModelInvocation}
	}
	var visit func(string)
	visit = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if dir != root || !os.IsNotExist(err) {
				warn(dir, err.Error())
			}
			return
		}
		for _, e := range entries {
			if e.Name() == "SKILL.md" && e.Type().IsRegular() {
				load(filepath.Join(dir, e.Name()))
				return
			}
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" {
				continue
			}
			path := filepath.Join(dir, name)
			if e.IsDir() {
				visit(path)
			} else if dir == root && e.Type().IsRegular() && strings.HasSuffix(name, ".md") {
				load(path)
			}
		}
	}
	visit(root)
	return skills, diagnostics
}

func ExpandSkill(text string, skills map[string]Skill) (string, *Diagnostic) {
	command, ok := strings.CutPrefix(text, "/skill:")
	if !ok {
		return text, nil
	}
	name, args, _ := strings.Cut(command, " ")
	skill, ok := skills[name]
	if !ok {
		return text, nil
	}
	body, err := readMarkdown(skill.Path, &skillMetadata{})
	if err != nil {
		return text, &Diagnostic{skill.Path, err.Error()}
	}
	block := fmt.Sprintf("<skill name=\"%s\" location=\"%s\">\nReferences are relative to %s.\n\n%s\n</skill>", skill.Name, skill.Path, filepath.Dir(skill.Path), strings.TrimSpace(body))
	if args = strings.TrimSpace(args); args != "" {
		block += "\n\n" + args
	}
	return block, nil
}
