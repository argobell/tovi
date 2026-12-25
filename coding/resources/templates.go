package resources

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type PromptTemplate struct {
	Name         string
	Path         string
	Description  string
	ArgumentHint string
	Content      string
}

type templateMetadata struct {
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

func LoadTemplates(dir string) (map[string]PromptTemplate, []Diagnostic) {
	templates := make(map[string]PromptTemplate)
	if dir == "" {
		return templates, nil
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return templates, []Diagnostic{{dir, err.Error()}}
	}
	var diagnostics []Diagnostic
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return templates, nil
	}
	if err != nil {
		return templates, []Diagnostic{{dir, err.Error()}}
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
		var meta templateMetadata
		body, err := readMarkdown(path, &meta)
		if err != nil {
			diagnostics = append(diagnostics, Diagnostic{path, err.Error()})
			continue
		}
		if meta.Description == "" {
			meta.Description = templateDescription(body)
		}
		templates[name] = PromptTemplate{Name: name, Path: path, Description: meta.Description, ArgumentHint: meta.ArgumentHint, Content: body}
	}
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

func ExpandTemplate(text string, templates map[string]PromptTemplate) string {
	command, ok := strings.CutPrefix(text, "/")
	if !ok {
		return text
	}
	end := strings.IndexFunc(command, unicode.IsSpace)
	if end < 0 {
		end = len(command)
	}
	template, ok := templates[command[:end]]
	if !ok {
		return text
	}
	args := parseArgs(command[end:])
	all := strings.Join(args, " ")
	return placeholder.ReplaceAllStringFunc(template.Content, func(token string) string {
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
