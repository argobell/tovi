package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
	"github.com/argobell/tovi/coding/tools"
	"github.com/argobell/tovi/internal/jsonl"
)

func readInput(ctx context.Context, in io.Reader) (string, error) {
	var data []byte
	var err error
	done := make(chan struct{})
	go func() {
		data, err = io.ReadAll(in)
		close(done)
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-done:
		return strings.TrimRight(string(data), "\r\n"), err
	}
}

func printConfig(model ai.Model, selected []agent.Tool) (coding.Config, error) {
	providers := map[string]func() (ai.OpenAIConfig, error){
		"openai":   ai.OpenAIConfigFromEnv,
		"deepseek": ai.DeepSeekConfigFromEnv,
	}
	fromEnv := providers[model.Provider]
	if fromEnv == nil {
		return coding.Config{}, fmt.Errorf("unknown provider %q\nAvailable providers: openai, deepseek.", model.Provider)
	}
	if strings.TrimSpace(model.ID) == "" {
		return coding.Config{}, errors.New("no model specified\nSet TOVI_MODEL or use --model <id>.")
	}
	config, err := fromEnv()
	if err != nil {
		return coding.Config{}, err
	}
	return coding.Config{
		Provider: ai.NewOpenAI(config, nil),
		Model:    model,
		Tools:    selected,
	}, nil
}

func selectTools(names []string, disabled bool) ([]agent.Tool, error) {
	switch {
	case disabled:
		return []agent.Tool{}, nil
	case names == nil:
		return nil, nil
	case len(names) == 0:
		return nil, errors.New("--tools requires at least one tool")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	available := tools.Default(cwd)
	if runtime.GOOS == "windows" {
		available = append(available, tools.PowerShell(cwd))
	}
	choices := make([]string, len(available))
	for i, tool := range available {
		choices[i] = tool.Definition().Name
	}
	selected := make([]agent.Tool, len(names))
	for i, name := range names {
		name = strings.TrimSpace(name)
		j := slices.Index(choices, name)
		if j < 0 {
			return nil, fmt.Errorf("unknown tool %q\nAvailable tools: %s.", name, strings.Join(choices, ", "))
		}
		if available[j] == nil {
			return nil, fmt.Errorf("duplicate tool %q", name)
		}
		selected[i] = available[j]
		available[j] = nil
	}
	return selected, nil
}

func runPrint(ctx context.Context, config coding.Config, prompt, mode string, out io.Writer) error {
	s, err := coding.NewAgentSession(config)
	if err != nil {
		return err
	}
	var writeErr error
	if mode == "json" {
		write := func(data []byte, err error) error {
			if err != nil {
				return err
			}
			_, err = out.Write(append(data, '\n'))
			return err
		}
		header := struct {
			Type string `json:"type"`
			session.Header
		}{"session", s.Header()}
		if err := write(json.Marshal(header)); err != nil {
			return err
		}
		unsubscribe := s.Subscribe(func(event coding.Event) {
			if writeErr != nil {
				return
			}
			if writeErr = write(jsonl.MarshalEvent(event)); writeErr != nil {
				s.Abort()
			}
		})
		defer unsubscribe()
	}
	reply, err := s.Prompt(ctx, ai.Text(prompt))
	if writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	if mode == "text" {
		text := reply.Text()
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if _, err := io.WriteString(out, text); err != nil {
			return err
		}
	}
	if reply.StopReason == ai.StopLength {
		return errors.New("response truncated at the model's output limit")
	}
	return nil
}
