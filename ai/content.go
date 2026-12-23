package ai

import (
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"strings"
)

type Blocks[T Content] []T

type Content interface {
	content()
}

type UserContent interface {
	Content
	userContent()
}

type AssistantContent interface {
	Content
	assistantContent()
}

type ToolResultContent interface {
	Content
	toolResultContent()
}

type TextContent struct {
	Text          string `json:"text"`
	TextSignature string `json:"textSignature,omitempty"`
}

type ImageContent struct {
	Data     string `json:"data"`
	MIMEType string `json:"mimeType"`
}

func Text(text string) TextContent {
	return TextContent{Text: text}
}

func Image(data []byte, mimeType string) ImageContent {
	return ImageContent{Data: base64.StdEncoding.EncodeToString(data), MIMEType: mimeType}
}

type ThinkingContent struct {
	Thinking          string `json:"thinking"`
	ThinkingSignature string `json:"thinkingSignature,omitempty"`
	Redacted          bool   `json:"redacted"`
}

func (TextContent) content()              {}
func (ImageContent) content()             {}
func (ThinkingContent) content()          {}
func (ToolCall) content()                 {}
func (TextContent) userContent()          {}
func (ImageContent) userContent()         {}
func (TextContent) assistantContent()     {}
func (ThinkingContent) assistantContent() {}
func (ToolCall) assistantContent()        {}
func (TextContent) toolResultContent()    {}
func (ImageContent) toolResultContent()   {}

func (i ImageContent) Validate() error {
	media, _, err := mime.ParseMediaType(i.MIMEType)
	if err != nil || !strings.HasPrefix(media, "image/") {
		return fmt.Errorf("invalid image MIME type %q", i.MIMEType)
	}
	if decoded, err := base64.StdEncoding.DecodeString(i.Data); err != nil || len(decoded) == 0 {
		return errors.New("expected non-empty base64 image data")
	}
	return nil
}
