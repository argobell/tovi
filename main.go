package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/tools"
	"github.com/argobell/tovi/rpc"
	"github.com/argobell/tovi/tui"
)

const version = "0.0.4"

func main() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func run(args []string, in io.Reader, out, errOut io.Writer) int {
	var printMode, noTools bool
	var mode string
	var model ai.Model
	var names []string
	exitCode := 2
	cmd := &cobra.Command{
		Use:   "tovi [options] [prompt]",
		Short: "Tovi — A minimal coding agent for your terminal.",
		Example: `  tovi
  tovi "Explain this project"
  tovi -p "Explain this project"
  tovi --mode json "Review the changes"
  tovi --mode rpc --tools read
  tovi -p --tools read,edit "Fix the typo in README.md"
  tovi -p --provider deepseek --model deepseek-flash "Fix the tests"
  git diff | tovi "Write a commit message"`,
		Version:      version,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			selected, err := selectTools(names, noTools)
			if err != nil {
				return err
			}
			terminal := isTerminal(in)
			interactive := terminal && isTerminal(out) && !printMode && !cmd.Flags().Changed("mode")
			var prompt string
			switch mode {
			case "text", "json":
				noArgs := len(args) == 0 && cmd.Flags().NFlag() == 0
				if !terminal {
					input, err := readInput(cmd.Context(), in)
					if err != nil {
						exitCode = 1
						return err
					}
					if input != "" {
						args = append([]string{input}, args...)
					}
				}
				prompt = strings.Join(args, "\n\n")
				if !interactive && strings.TrimSpace(prompt) == "" {
					if noArgs {
						return cmd.Help()
					}
					return errors.New("missing prompt")
				}
			case "rpc":
				if printMode || len(args) != 0 {
					return errors.New("--mode rpc cannot be used with --print or a prompt")
				}
			default:
				return fmt.Errorf("unknown mode %q\nAvailable modes: text, json, rpc.", mode)
			}
			config, err := sessionConfig(model, selected)
			if err != nil {
				return err
			}
			exitCode = 1
			s, err := coding.NewAgentSession(config)
			if err != nil {
				return err
			}
			switch {
			case interactive:
				return tui.Run(cmd.Context(), s, in, out, tui.Options{Version: version, Model: model.ID, Prompt: prompt})
			case mode == "rpc":
				return rpc.Run(cmd.Context(), s, in, out)
			default:
				return runPrint(cmd.Context(), s, prompt, mode, out)
			}
		},
	}
	flags := cmd.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&printMode, "print", "p", false, "Run a prompt and exit")
	flags.StringVar(&mode, "mode", "text", "Output mode (text, json, rpc)")
	flags.StringVar(&model.Provider, "provider", cmp.Or(os.Getenv("TOVI_PROVIDER"), "openai"), "Model provider (openai, deepseek)")
	flags.StringVar(&model.ID, "model", os.Getenv("TOVI_MODEL"), "Model to use")
	flags.StringSliceVarP(&names, "tools", "t", nil, "Select tools to use")
	flags.BoolVar(&noTools, "no-tools", false, "Disable all tools")
	flags.BoolP("help", "h", false, "Show help")
	flags.BoolP("version", "v", false, "Show version")
	cmd.MarkFlagsMutuallyExclusive("tools", "no-tools")
	cmd.SetErrPrefix("tovi:")
	cmd.SetHelpFunc(showHelp)
	cmd.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	cmd.SetArgs(args)
	cmd.SetOut(out)
	cmd.SetErr(errOut)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop)
	if err := cmd.ExecuteContext(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return 130
		}
		return exitCode
	}
	return 0
}

func showHelp(cmd *cobra.Command, _ []string) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s\n\nUsage:\n  %s\n\nRun interactively in a terminal, or use --print for a single reply.\n\nOptions:\n", cmd.Short, cmd.Use)
	values := map[string]string{"mode": " <mode>", "provider": " <name>", "model": " <id>", "tools": " <names>"}
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		short := "    "
		if f.Shorthand != "" {
			short = "-" + f.Shorthand + ", "
		}
		fmt.Fprintf(out, "  %s--%-19s%s\n", short, f.Name+values[f.Name], f.Usage)
	})
	fmt.Fprintf(out, "\nExamples:\n%s\n", cmd.Example)
}

func sessionConfig(model ai.Model, selected []agent.Tool) (coding.Config, error) {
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
