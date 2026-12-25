package resources

import (
	"maps"
	"path/filepath"
	"slices"
	"sync"
)

type Config struct {
	CWD        string
	SkillsDir  string
	PromptsDir string
}

type Diagnostic struct {
	Path    string
	Message string
}

type Resources struct {
	skills      map[string]Skill
	templates   map[string]PromptTemplate
	mu          sync.Mutex
	diagnostics []Diagnostic
}

func Load(config Config) *Resources {
	resolve := func(dir string) string {
		if dir == "" || filepath.IsAbs(dir) {
			return dir
		}
		return filepath.Join(config.CWD, dir)
	}
	skills, sd := LoadSkills(resolve(config.SkillsDir))
	templates, td := LoadTemplates(resolve(config.PromptsDir))
	return &Resources{skills: skills, templates: templates, diagnostics: append(sd, td...)}
}

func byName[T any](entries map[string]T) []T {
	out := make([]T, 0, len(entries))
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		out = append(out, entries[name])
	}
	return out
}

func (r *Resources) Skills() []Skill { return byName(r.skills) }

func (r *Resources) Templates() []PromptTemplate { return byName(r.templates) }

func (r *Resources) Diagnostics() []Diagnostic {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.diagnostics)
}

func (r *Resources) Expand(text string) string {
	text, d := ExpandSkill(text, r.skills)
	if d != nil {
		r.mu.Lock()
		r.diagnostics = append(r.diagnostics, *d)
		r.mu.Unlock()
	}
	return ExpandTemplate(text, r.templates)
}
