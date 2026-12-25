package coding

import (
	"cmp"
	"fmt"
	"html"
	"path/filepath"
	"strings"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/coding/resources"
)

const defaultPreamble = "You are Tovi, a coding agent. Use the available tools when needed to complete the user's task."

type ProjectInstruction struct {
	Path    string
	Content string
}

type PromptInput struct {
	Preamble            string
	Tools               []ToolPrompt
	ProjectInstructions []ProjectInstruction
	Skills              []resources.Skill
	CWD                 string
}

type ToolPrompt struct {
	Name       string
	Summary    string
	Guidelines []string
}

type toolPromptProvider interface {
	PromptInfo() (string, []string)
}

func BuildSystemPrompt(input PromptInput) string {
	var out strings.Builder
	out.WriteString(cmp.Or(input.Preamble, defaultPreamble))
	section := func(name, content string) {
		if content != "" {
			fmt.Fprintf(&out, "\n\n<%s>\n%s\n</%s>", name, content, name)
		}
	}

	enabled := make(map[string]bool, len(input.Tools))
	for _, tool := range input.Tools {
		enabled[tool.Name] = true
	}
	if input.Preamble == "" {
		section("tools", toolSection(input.Tools))
		section("rules", ruleSection(input.Tools, enabled))
	}
	section("project_context", projectSection(input.ProjectInstructions))
	if enabled["read"] {
		section("skills", skillSection("read", input.Skills))
	} else if enabled["bash"] {
		section("skills", skillSection("bash", input.Skills))
	}
	section("cwd", html.EscapeString(filepath.ToSlash(input.CWD)))
	return out.String()
}

func toolSection(tools []ToolPrompt) string {
	if len(tools) == 0 {
		return "(none)"
	}
	var lines []string
	for _, tool := range tools {
		if summary := strings.Join(strings.Fields(tool.Summary), " "); summary != "" {
			lines = append(lines, "- "+tool.Name+": "+summary)
		}
	}
	return strings.Join(lines, "\n")
}

func ruleSection(tools []ToolPrompt, enabled map[string]bool) string {
	var rules []string
	seen := make(map[string]bool)
	addRule := func(rule string) {
		rule = strings.TrimSpace(rule)
		if rule != "" && !seen[rule] {
			seen[rule] = true
			rules = append(rules, "- "+rule)
		}
	}
	for _, tool := range tools {
		for _, rule := range tool.Guidelines {
			addRule(rule)
		}
	}
	if !enabled["grep"] && !enabled["find"] && !enabled["ls"] {
		switch {
		case enabled["bash"] && enabled["powershell"]:
			addRule("Use bash or PowerShell to search for files and text.")
		case enabled["bash"]:
			addRule("Use bash for file operations like ls, rg, and find.")
		case enabled["powershell"]:
			addRule("Use PowerShell to search for files and text.")
		}
	}
	addRule("Be concise in your responses.")
	addRule("Show file paths clearly when working with files.")

	return strings.Join(rules, "\n")
}

func projectSection(instructions []ProjectInstruction) string {
	if len(instructions) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("Project-specific instructions and guidelines:")
	for _, instruction := range instructions {
		fmt.Fprintf(&out, "\n\n<project_instructions path=\"%s\">\n%s\n</project_instructions>",
			html.EscapeString(instruction.Path), instruction.Content)
	}
	return out.String()
}

func skillSection(reader string, skills []resources.Skill) string {
	var entries strings.Builder
	for _, skill := range skills {
		if skill.DisableModelInvocation {
			continue
		}
		fmt.Fprintf(&entries, `
  <skill>
    <name>%s</name>
    <description>%s</description>
    <location>%s</location>
  </skill>`, html.EscapeString(skill.Name), html.EscapeString(skill.Description), html.EscapeString(skill.Path))
	}
	if entries.Len() == 0 {
		return ""
	}
	return fmt.Sprintf(`The following skills provide specialized instructions for specific tasks.
Use the %s tool to load a skill's file when the task matches its description.
Resolve relative paths against the skill's directory. Use absolute paths in tool calls.

<available_skills>%s
</available_skills>`, reader, entries.String())
}

func toolPrompts(tools []agent.Tool) []ToolPrompt {
	prompts := make([]ToolPrompt, 0, len(tools))
	for _, tool := range tools {
		prompt := ToolPrompt{Name: tool.Definition().Name}
		if provider, ok := tool.(toolPromptProvider); ok {
			prompt.Summary, prompt.Guidelines = provider.PromptInfo()
		}
		prompts = append(prompts, prompt)
	}
	return prompts
}
