package tools

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

const maxImageBytes = 5 << 20

type readInput struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func Read(cwd string) agent.Tool {
	return tool[readInput]{
		promptSnippet:    "Read files and list directories",
		promptGuidelines: []string{"Use read to inspect files and directories."},
		defaults:         readInput{Offset: 1, Limit: maxLines},
		definition: ai.Tool{
			Name:        "read",
			Description: "Read a UTF-8 file or list one level of a directory. Each page holds up to 2000 lines or entries and at most 50 KiB. Use offset and limit for large files. Continue with the suggested offset to read more. Images (PNG, JPEG, GIF, WebP up to 5 MiB) are returned as attachments.",
			Parameters: jsontext.Value(`{
				"type":"object","required":["path"],"additionalProperties":false,
				"properties":{
					"path":{"type":"string","description":"Path to the file or directory to read (relative or absolute)"},
					"offset":{"type":"integer","minimum":1,"description":"Line number or directory entry to start reading from (1-indexed)"},
					"limit":{"type":"integer","minimum":1,"description":"Maximum number of lines or directory entries to read"}
				}
			}`),
		},
		execute: func(ctx context.Context, input readInput, _ func(agent.ToolResult)) (agent.ToolResult, error) {
			if input.Path == "" || input.Offset < 1 || input.Limit < 1 {
				return agent.ToolResult{}, errors.New("provide a path and positive offset and limit")
			}
			return readPath(ctx, resolveToCwd(cwd, input.Path), input.Offset, min(input.Limit, maxLines))
		},
	}
}

func readPath(ctx context.Context, path string, offset, limit int) (agent.ToolResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return agent.ToolResult{}, err
		}
		return readPage(ctx, func() ([]byte, bool, error) {
			if len(entries) == 0 {
				return nil, false, io.EOF
			}
			entry := entries[0]
			entries = entries[1:]
			name := entry.Name()
			if entry.IsDir() {
				name += "/"
			}
			return []byte(name), false, nil
		}, offset, limit)
	}
	if !info.Mode().IsRegular() {
		return agent.ToolResult{}, errors.New("expected a regular file or directory")
	}
	file, err := os.Open(path)
	if err != nil {
		return agent.ToolResult{}, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, maxBytes+2)
	prefix, _ := reader.Peek(512)
	switch mime := http.DetectContentType(prefix); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		data, err := io.ReadAll(io.LimitReader(reader, maxImageBytes+1))
		if err != nil {
			return agent.ToolResult{}, err
		}
		if len(data) > maxImageBytes {
			return agent.ToolResult{}, errors.New("image exceeds 5 MiB")
		}
		return agent.ToolResult{Content: []ai.ToolResultContent{ai.Image(data, mime)}}, nil
	case "application/octet-stream", "application/pdf", "application/zip", "application/gzip":
		return agent.ToolResult{}, errors.New("unsupported binary file")
	}
	if bytes.HasPrefix(prefix, []byte("\ufeff")) {
		reader.Discard(len("\ufeff"))
	}
	return readPage(ctx, reader.ReadLine, offset, limit)
}

func readPage(ctx context.Context, next func() ([]byte, bool, error), offset, limit int) (agent.ToolResult, error) {
	var out strings.Builder
	for n := 1; ; {
		if err := ctx.Err(); err != nil {
			return agent.ToolResult{}, err
		}
		line, more, err := next()
		if err == io.EOF {
			if n <= offset && offset > 1 {
				return agent.ToolResult{}, fmt.Errorf("offset %d is past the end (%d lines)", offset, n-1)
			}
			break
		}
		if err != nil {
			return agent.ToolResult{}, err
		}
		if n < offset {
			if !more {
				n++
			}
			continue
		}
		if more || n-offset >= limit || out.Len()+len(line)+min(n-offset, 1) > maxBytes {
			if n == offset {
				return agent.ToolResult{}, fmt.Errorf("line %d exceeds 50 KiB", n)
			}
			fmt.Fprintf(&out, "\n\n[Continue with offset=%d]", n)
			break
		}
		if !isText(line) {
			return agent.ToolResult{}, errors.New("cannot read binary data as UTF-8 text")
		}
		if n > offset {
			out.WriteByte('\n')
		}
		out.Write(line)
		n++
	}
	return textResult(out.String()), nil
}

func isText(data []byte) bool {
	return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

type WriteDetails struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

type writeInput struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

func Write(cwd string) agent.Tool {
	return tool[writeInput]{
		promptSnippet:    "Create or overwrite files",
		promptGuidelines: []string{"Use write for new files and complete rewrites."},
		definition: ai.Tool{
			Name:        "write",
			Description: "Write UTF-8 content to a file. Creates the file if it does not exist and overwrites it otherwise. Creates missing parent directories automatically.",
			Parameters: jsontext.Value(`{
				"type":"object","required":["path","content"],"additionalProperties":false,
				"properties":{
					"path":{"type":"string","description":"Path to the file to write (relative or absolute)"},
					"content":{"type":"string","description":"Complete content to write to the file"}
				}
			}`),
		},
		execute: func(ctx context.Context, input writeInput, _ func(agent.ToolResult)) (agent.ToolResult, error) {
			if input.Path == "" || input.Content == nil {
				return agent.ToolResult{}, errors.New("write requires path and content")
			}
			path := resolveToCwd(cwd, input.Path)
			if err := writeFile(ctx, path, *input.Content); err != nil {
				return agent.ToolResult{}, err
			}
			d := WriteDetails{Path: input.Path, Bytes: len(*input.Content)}
			r := textResult(fmt.Sprintf("Wrote %d bytes to %s", d.Bytes, d.Path))
			r.Details, _ = json.Marshal(d)
			return r, nil
		},
	}
}

func resolveWritePath(path string) (string, os.FileInfo, error) {
	if _, base := filepath.Split(path); base == "" {
		return "", nil, errors.New("expected a file name")
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return path, nil, nil
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return "", nil, err
		}
		info, err = os.Stat(path)
	}
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("expected a regular file")
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return "", nil, err
	}
	return path, info, f.Close()
}

func writeFile(ctx context.Context, path, content string) error {
	path, info, err := resolveWritePath(path)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, _ := filepath.Split(path)
	mode := os.FileMode(0644)
	if info != nil {
		mode = info.Mode().Perm()
	} else if err := os.MkdirAll(cmp.Or(dir, "."), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(dir+".tovi-"+rand.Text(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(content)
	if err == nil && info != nil {
		err = f.Chmod(mode)
	}
	if err := errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
