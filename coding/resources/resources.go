package resources

import (
	"path/filepath"
	"slices"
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

func (r *Resources) Diagnostics() []Diagnostic { return slices.Clone(r.diagnostics) }

func (r *Resources) Expand(text string) (string, error) {
	text, err := expandSkill(text, r.skills)
	if err != nil {
		return text, err
	}
	return expandTemplate(text, r.templates), nil
}
