package resources

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type PromptTemplate struct {
	Name         string `yaml:"-"`
	Path         string `yaml:"-"`
	Content      string `yaml:"-"`
	Description  string `yaml:"description"`
	ArgumentHint string `yaml:"argument-hint"`
}

func templateDescription(body string) string {
	for line := range strings.Lines(body) {
		if line = strings.TrimSpace(line); line != "" {
			chars := []rune(line)
			if len(chars) > 60 {
				return string(chars[:60]) + "..."
			}
			return line
		}
	}
	return ""
}

func loadTemplates(dir string) ([]PromptTemplate, []Diagnostic) {
	var templates []PromptTemplate
	if dir == "" {
		return templates, nil
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return templates, []Diagnostic{{Path: dir, Message: err.Error()}}
	}
	var diagnostics []Diagnostic
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return templates, nil
	}
	if err != nil {
		return templates, []Diagnostic{{Path: dir, Message: err.Error()}}
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if !ok || name == "" {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if !entry.Type().IsRegular() {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
		}
		var template PromptTemplate
		body, err := readMarkdown(path, &template)
		if err != nil {
			diagnostics = append(diagnostics, Diagnostic{Path: path, Message: err.Error()})
			continue
		}
		if template.Description == "" {
			template.Description = templateDescription(body)
		}
		template.Name = name
		template.Path = path
		template.Content = body
		templates = append(templates, template)
	}
	slices.SortFunc(templates, func(a, b PromptTemplate) int { return strings.Compare(a.Name, b.Name) })
	return templates, diagnostics
}

func parseArgs(text string) []string {
	var args []string
	for {
		text = strings.TrimLeftFunc(text, unicode.IsSpace)
		if text == "" {
			return args
		}
		var prefix string
		if text[0] == '\'' || text[0] == '"' {
			if value, rest, ok := quoted(text); ok {
				prefix, text = value, rest
			}
		}
		end := strings.IndexFunc(text, unicode.IsSpace)
		if end < 0 {
			return append(args, prefix+text)
		}
		args = append(args, prefix+text[:end])
		text = text[end:]
	}
}

func quoted(text string) (string, string, bool) {
	var value strings.Builder
	for i := 1; i < len(text); i++ {
		if text[i] == text[0] {
			return value.String(), text[i+1:], true
		}
		if text[i] == '\\' && i+1 < len(text) && text[i+1] == text[0] {
			i++
		}
		value.WriteByte(text[i])
	}
	return "", "", false
}

const argument = `(?:\d+|ARGUMENTS|@)`

var placeholder = regexp.MustCompile(
	`\$` + argument +
		`|\$\{` + argument + `:-[^}]*\}` +
		`|\$\{@:\d+(?::\d+)?\}`,
)

func expandTemplate(text string, templates []PromptTemplate) string {
	command, ok := strings.CutPrefix(text, "/")
	if !ok {
		return text
	}
	end := strings.IndexFunc(command, unicode.IsSpace)
	if end < 0 {
		end = len(command)
	}
	i := slices.IndexFunc(templates, func(t PromptTemplate) bool { return t.Name == command[:end] })
	if i < 0 {
		return text
	}
	args := parseArgs(command[end:])
	all := strings.Join(args, " ")
	return placeholder.ReplaceAllStringFunc(templates[i].Content, func(token string) string {
		key := token[1:]
		fallback := ""
		if key[0] == '{' {
			key = key[1 : len(key)-1]
			key, fallback, _ = strings.Cut(key, ":-")
			if spec, ok := strings.CutPrefix(key, "@:"); ok {
				return sliceArgs(args, spec)
			}
		}
		value := all
		if key != "@" && key != "ARGUMENTS" {
			n, _ := strconv.Atoi(key)
			if n < 1 || n > len(args) {
				return fallback
			}
			value = args[n-1]
		}
		if value == "" {
			return fallback
		}
		return value
	})
}

func sliceArgs(args []string, spec string) string {
	first, length, limited := strings.Cut(spec, ":")
	start, _ := strconv.Atoi(first)
	start = min(max(start-1, 0), len(args))
	tail := args[start:]
	if limited {
		count, _ := strconv.Atoi(length)
		tail = tail[:min(count, len(tail))]
	}
	return strings.Join(tail, " ")
}
