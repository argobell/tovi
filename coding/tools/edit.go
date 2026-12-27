package tools

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

type EditDetails struct {
	Path             string `json:"path"`
	Edits            int    `json:"edits"`
	FirstChangedLine int    `json:"firstChangedLine"`
	Summary          string `json:"summary"`
}

func (d EditDetails) Replacements() string {
	if d.Edits == 1 {
		return "1 replacement"
	}
	return fmt.Sprintf("%d replacements", d.Edits)
}

type editInput struct {
	Path  string `json:"path"`
	Edits []edit `json:"edits"`
}

type edit struct {
	OldText string  `json:"oldText"`
	NewText *string `json:"newText"`
}

func Edit(cwd string) agent.Tool {
	return tool[editInput]{
		promptSnippet: "Replace exact text in a file",
		promptGuidelines: []string{
			"Use edit for targeted changes. Batch changes to one file in a single call.",
			"Keep matches short, unique and non-overlapping.",
		},
		definition: ai.Tool{
			Name:        "edit",
			Description: "Edit a single file using exact text replacements. Each oldText must match a unique, non-overlapping region of the original file. Combine nearby changes into one edit. Keep distant changes separate.",
			Parameters: jsontext.Value(`{
				"type":"object","required":["path","edits"],"additionalProperties":false,
				"properties":{
					"path":{"type":"string","description":"Path to the file to edit (relative or absolute)"},
					"edits":{
						"type":"array","minItems":1,
						"description":"One or more replacements matched against the original file.",
						"items":{
							"type":"object","required":["oldText","newText"],"additionalProperties":false,
							"properties":{
								"oldText":{"type":"string","minLength":1,"description":"Exact text to replace, including whitespace and indentation. Keep it short and unique."},
								"newText":{"type":"string","description":"Replacement text for the matched block. Use an empty string to delete it."}
							}
						}
					}
				}
			}`),
		},
		execute: func(ctx context.Context, input editInput, _ func(agent.ToolResult)) (agent.ToolResult, error) {
			if input.Path == "" || len(input.Edits) == 0 {
				return agent.ToolResult{}, errors.New("edit requires a path and at least one replacement")
			}
			path := resolveToCwd(cwd, input.Path)
			info, err := os.Stat(path)
			if err != nil {
				return agent.ToolResult{}, err
			}
			if !info.Mode().IsRegular() {
				return agent.ToolResult{}, errors.New("expected a regular file")
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return agent.ToolResult{}, err
			}
			if !isText(data) {
				return agent.ToolResult{}, errors.New("edit requires a UTF-8 text file")
			}
			updated, firstChangedLine, err := applyEdits(string(data), input.Edits)
			if err != nil {
				return agent.ToolResult{}, err
			}
			if err := writeFile(ctx, path, updated); err != nil {
				return agent.ToolResult{}, err
			}
			d := EditDetails{Path: input.Path, Edits: len(input.Edits), FirstChangedLine: firstChangedLine}
			d.Summary = fmt.Sprintf("Edited %s at line %d (%s)", d.Path, d.FirstChangedLine, d.Replacements())
			r := textResult(d.Summary)
			r.Details, _ = json.Marshal(d)
			return r, nil
		},
	}
}

func normalizeToLF(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func lineEndingAt(s string, offset int) string {
	if i := strings.IndexByte(s[offset:], '\n'); i >= 0 {
		s = s[:offset+i+1]
	}
	if lf := strings.LastIndexByte(s, '\n'); lf > 0 && s[lf-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

type replacement struct {
	start, end int
	text       string
}

func matchEdits(normalized string, edits []edit) ([]replacement, error) {
	changes := make([]replacement, 0, len(edits))
	for i, e := range edits {
		if e.OldText == "" || e.NewText == nil {
			return nil, fmt.Errorf("edit %d requires non-empty oldText and a newText", i+1)
		}
		old, next := normalizeToLF(e.OldText), normalizeToLF(*e.NewText)
		start := strings.Index(normalized, old)
		switch {
		case start < 0:
			return nil, fmt.Errorf("edit %d: oldText not found. Read the file again and match the exact text, including whitespace.", i+1)
		case start != strings.LastIndex(normalized, old):
			return nil, fmt.Errorf("edit %d: oldText matches more than once. Include more surrounding text to make it unique.", i+1)
		case old == next:
			return nil, fmt.Errorf("edit %d makes no change", i+1)
		}
		changes = append(changes, replacement{start, start + len(old), next})
	}
	slices.SortFunc(changes, func(a, b replacement) int { return cmp.Compare(a.start, b.start) })
	for i := 1; i < len(changes); i++ {
		if changes[i].start < changes[i-1].end {
			return nil, errors.New("edits overlap. Merge overlapping changes into one edit.")
		}
	}
	return changes, nil
}

func applyReplacements(raw string, changes []replacement) string {
	var out strings.Builder
	hasCRLF := strings.Contains(raw, "\r\n")
	var cursor, crlfCount int
	originalOffset := func(offset int) int {
		for hasCRLF && cursor < offset {
			if strings.HasPrefix(raw[cursor+crlfCount:], "\r\n") {
				crlfCount++
			}
			cursor++
		}
		return offset + crlfCount
	}
	pos := 0
	for _, c := range changes {
		start := originalOffset(c.start)
		out.WriteString(raw[pos:start])
		out.WriteString(strings.ReplaceAll(c.text, "\n", lineEndingAt(raw, start)))
		pos = originalOffset(c.end)
	}
	out.WriteString(raw[pos:])
	return out.String()
}

func applyEdits(original string, edits []edit) (string, int, error) {
	raw, bom := strings.CutPrefix(original, "\ufeff")
	changes, err := matchEdits(normalizeToLF(raw), edits)
	if err != nil {
		return "", 0, err
	}
	updated := applyReplacements(raw, changes)
	if bom {
		updated = "\ufeff" + updated
	}
	if updated == original {
		return "", 0, errors.New("edits make no change")
	}
	i := 0
	for i < min(len(original), len(updated)) && original[i] == updated[i] {
		i++
	}
	return updated, strings.Count(original[:i], "\n") + 1, nil
}
