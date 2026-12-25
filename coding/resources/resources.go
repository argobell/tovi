package resources

import (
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
	skills      []Skill
	templates   []PromptTemplate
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
	skills, sd := loadSkills(resolve(config.SkillsDir))
	templates, td := loadTemplates(resolve(config.PromptsDir))
	return &Resources{skills: skills, templates: templates, diagnostics: append(sd, td...)}
}

func (r *Resources) Skills() []Skill { return slices.Clone(r.skills) }

func (r *Resources) Templates() []PromptTemplate { return slices.Clone(r.templates) }

func (r *Resources) Diagnostics() []Diagnostic {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.diagnostics)
}

func (r *Resources) Expand(text string) string {
	text, d := expandSkill(text, r.skills)
	if d != nil {
		r.mu.Lock()
		r.diagnostics = append(r.diagnostics, *d)
		r.mu.Unlock()
	}
	return expandTemplate(text, r.templates)
}
