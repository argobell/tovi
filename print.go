package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/tools"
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

func printConfig(model ai.Model, selected []agent.Tool) (agent.Config, error) {
	providers := map[string]func() (ai.OpenAIConfig, error){
		"openai":   ai.OpenAIConfigFromEnv,
		"deepseek": ai.DeepSeekConfigFromEnv,
	}
	fromEnv := providers[model.Provider]
	if fromEnv == nil {
		return agent.Config{}, fmt.Errorf("unknown provider %q\nAvailable providers: openai, deepseek.", model.Provider)
	}
	if strings.TrimSpace(model.ID) == "" {
		return agent.Config{}, errors.New("no model specified\nSet TOVI_MODEL or use --model <id>.")
	}
	config, err := fromEnv()
	if err != nil {
		return agent.Config{}, err
	}
	return agent.Config{
		Provider: ai.NewOpenAI(config, nil),
		Model:    model,
		Tools:    selected,
		System:   "You are Tovi, a concise coding agent. Use available tools when needed. Summarize the result in your final reply.",
	}, nil
}

func selectTools(names []string, disabled bool) ([]agent.Tool, error) {
	switch {
	case disabled:
		return nil, nil
	case names == nil:
		return tools.Default(""), nil
	case len(names) == 0:
		return nil, errors.New("--tools requires at least one tool")
	}
	available := tools.Default("")
	if runtime.GOOS == "windows" {
		available = append(available, tools.PowerShell(""))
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

func runPrint(ctx context.Context, config agent.Config, prompt string, out io.Writer) error {
	reply, err := agent.New(config).Prompt(ctx, ai.Text(prompt))
	if err != nil {
		return err
	}
	text := reply.Text()
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if _, err := io.WriteString(out, text); err != nil {
		return err
	}
	if reply.StopReason == ai.StopLength {
		return errors.New("response truncated at the model's output limit")
	}
	return nil
}
