package coding

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/resources"
)

func TestBuildSystemPrompt(t *testing.T) {
	input := PromptInput{
		Tools: []ToolPrompt{
			{Name: "bash", Summary: "  Run\n\tcommands ", Guidelines: []string{"Inspect first", " "}},
			{Name: "read", Summary: "Read files", Guidelines: []string{" Inspect first ", "Use read"}},
		},
		ProjectInstructions: []ProjectInstruction{{Path: `C:\repo\AGENTS.md`, Content: "Keep changes small."}},
		Skills: []resources.Skill{
			{Name: "review", Description: "Review code", Path: `/repo/skills/review/SKILL.md`},
			{Name: "release", Description: "Release code", Path: `/repo/skills/release/SKILL.md`, DisableModelInvocation: true},
		},
		CWD: "/repo",
	}
	got := BuildSystemPrompt(input)
	want := defaultPreamble + `

<tools>
- bash: Run commands
- read: Read files
</tools>

<rules>
- Inspect first
- Use read
- Use bash for file operations like ls, rg, and find.
- Be concise in your responses.
- Show file paths clearly when working with files.
</rules>

<project_context>
Project-specific instructions and guidelines:

<project_instructions path="C:\repo\AGENTS.md">
Keep changes small.
</project_instructions>
</project_context>

<skills>
The following skills provide specialized instructions for specific tasks.
Use the read tool to load a skill's file when the task matches its description.
Resolve relative paths against the skill's directory. Use absolute paths in tool calls.

<available_skills>
  <skill>
    <name>review</name>
    <description>Review code</description>
    <location>/repo/skills/review/SKILL.md</location>
  </skill>
</available_skills>
</skills>

<cwd>
/repo
</cwd>`
	if got != want {
		t.Fatalf("prompt = %q", got)
	}
	input.Preamble = "Review Go code."
	_, context, _ := strings.Cut(want, "</rules>")
	if got := BuildSystemPrompt(input); got != input.Preamble+context {
		t.Fatalf("custom prompt = %q", got)
	}
}

func TestBuildSystemPromptDefaultsAndStability(t *testing.T) {
	input := PromptInput{Tools: []ToolPrompt{{Name: "read", Summary: "Read files"}}}
	first := BuildSystemPrompt(input)
	second := BuildSystemPrompt(input)
	if first != second || !strings.HasPrefix(first, defaultPreamble) || strings.Contains(first, "<skills>") {
		t.Fatalf("unstable or unexpected prompt: %q", first)
	}
	if got := BuildSystemPrompt(PromptInput{}); !strings.Contains(got, "<tools>\n(none)") {
		t.Fatal(got)
	}
}

func TestSystemPromptCWD(t *testing.T) {
	cwd, want := `/repo/a\b`, `/repo/a\b`
	if filepath.Separator == '\\' {
		cwd, want = `C:\repo\a`, "C:/repo/a"
	}
	got := BuildSystemPrompt(PromptInput{Preamble: "Custom", CWD: cwd})
	if got != "Custom\n\n<cwd>\n"+want+"\n</cwd>" {
		t.Fatal(got)
	}
}

func TestSystemPromptSkills(t *testing.T) {
	skill := resources.Skill{Name: "review", Description: "Check <code> & tests", Path: "/a&b/SKILL.md"}
	input := PromptInput{Skills: []resources.Skill{skill}}
	for _, name := range []string{"edit", "powershell"} {
		input.Tools = []ToolPrompt{{Name: name}}
		if got := BuildSystemPrompt(input); strings.Contains(got, "<skills>") {
			t.Fatal(got)
		}
	}
	input.Tools = []ToolPrompt{{Name: "bash"}}
	got := BuildSystemPrompt(input)
	if !strings.Contains(got, "Use the bash tool") || !strings.Contains(got, "Check &lt;code&gt; &amp; tests") ||
		!strings.Contains(got, "/a&amp;b/SKILL.md") {
		t.Fatal(got)
	}
	input.Skills[0].DisableModelInvocation = true
	if got := BuildSystemPrompt(input); strings.Contains(got, "<skills>") {
		t.Fatal(got)
	}
}

func TestSystemPromptProjectOrder(t *testing.T) {
	input := PromptInput{ProjectInstructions: []ProjectInstruction{
		{Path: "root/AGENTS.md", Content: "Run tests."},
		{Path: "a&b/AGENTS.md", Content: "Use make."},
	}}
	got := BuildSystemPrompt(input)
	if !strings.Contains(got, `path="a&amp;b/AGENTS.md"`) || !strings.Contains(got, "Run tests.") ||
		strings.Index(got, "Run tests.") >= strings.Index(got, "Use make.") {
		t.Fatal(got)
	}
}

func TestToolPrompts(t *testing.T) {
	tools := toolPrompts([]agent.Tool{plainTool{}, promptTool{}})
	if got := BuildSystemPrompt(PromptInput{Tools: tools[:1]}); strings.Contains(got, "<tools>") {
		t.Fatal(got)
	}
	got := BuildSystemPrompt(PromptInput{Tools: tools})
	if !strings.Contains(got, "<tools>\n- custom: Custom summary\n</tools>") ||
		!strings.Contains(got, "- Custom rule") || strings.Contains(got, "Definition summary") {
		t.Fatal(got)
	}
}

type plainTool struct{ agent.Tool }

func (plainTool) Definition() ai.Tool {
	return ai.Tool{Name: "lookup", Description: "Definition summary"}
}

type promptTool struct{ plainTool }

func (promptTool) Definition() ai.Tool {
	return ai.Tool{Name: "custom", Description: "Definition summary"}
}

func (promptTool) PromptInfo() (string, []string) {
	return "Custom summary", []string{"Custom rule"}
}
