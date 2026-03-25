package cmd

import (
	"fmt"
	"github.com/trashguy/goautotest/internal/analysis"
	"github.com/trashguy/goautotest/internal/auth"
	"github.com/trashguy/goautotest/internal/generator"
	"github.com/trashguy/goautotest/internal/renderer"
	"os"

	"github.com/spf13/cobra"
)

var (
	generateModel   string
	generateBackend string
	generateForce   bool
)

var generateCmd = &cobra.Command{
	Use:   "generate [packages]",
	Short: "Generate test files with Claude-picked adversarial inputs",
	Long: `Analyzes exported functions via AST, sends signatures to an LLM to generate
adversarial test inputs, and writes _test.go files. Does NOT predict outputs.

Backends (auto-detected, or set with --backend):
  copilot    GitHub Copilot API — uses 'goautotest auth login' token
  github     GitHub Models API  — uses GITHUB_TOKEN env var
  anthropic  Anthropic API      — uses ANTHROPIC_API_KEY env var

Run 'goautotest record' after generating to capture golden snapshots.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runGenerate,
}

func init() {
	generateCmd.Flags().StringVar(&generateModel, "model", "", "Model to use (default depends on backend)")
	generateCmd.Flags().StringVar(&generateBackend, "backend", "", "Backend: 'copilot', 'github', or 'anthropic' (auto-detected if empty)")
	generateCmd.Flags().BoolVar(&generateForce, "force", false, "Regenerate even if signature hasn't changed")
	rootCmd.AddCommand(generateCmd)
}

func runGenerate(cmd *cobra.Command, args []string) error {
	fmt.Println("Analyzing packages...")

	pkgs, err := analysis.WalkPackages(args)
	if err != nil {
		return fmt.Errorf("walking packages: %w", err)
	}

	totalFuncs := 0
	for _, pkg := range pkgs {
		totalFuncs += len(pkg.Functions)
	}
	fmt.Printf("Found %d exported functions in %d packages\n", totalFuncs, len(pkgs))

	if totalFuncs == 0 {
		fmt.Println("Nothing to generate.")
		return nil
	}

	gen, err := resolveBackend()
	if err != nil {
		return err
	}
	fmt.Printf("Using backend: %s\n", gen.Name())

	rend := renderer.New()

	generated := 0
	failed := 0

	for _, pkg := range pkgs {
		fmt.Printf("\nPackage: %s\n", pkg.Name)

		funcs := pkg.Functions
		if !generateForce {
			funcs = filterStale(pkg)
		}

		if len(funcs) == 0 {
			fmt.Println("  All tests up to date.")
			continue
		}

		fmt.Printf("  Generating tests for %d functions in one batch...\n", len(funcs))

		batchResult, err := gen.GenerateBatch(cmd.Context(), funcs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  Batch failed, falling back to individual: %v\n", err)
			for _, fn := range funcs {
				qualName := fn.QualifiedName()
				fmt.Printf("  Generating tests for %s...\n", qualName)

				cases, err := gen.GenerateInputs(cmd.Context(), fn)
				if err != nil {
					fmt.Fprintf(os.Stderr, "  FAILED: %s: %v\n", qualName, err)
					failed++
					continue
				}

				fmt.Printf("  Got %d test cases\n", len(cases))

				if err := rend.RenderTestFile(pkg, fn, cases); err != nil {
					fmt.Fprintf(os.Stderr, "  FAILED render: %s: %v\n", qualName, err)
					failed++
					continue
				}
				generated++
			}
			continue
		}

		for _, fn := range funcs {
			qualName := fn.QualifiedName()
			cases, ok := batchResult[qualName]
			if !ok || len(cases) == 0 {
				fmt.Fprintf(os.Stderr, "  FAILED: no test cases returned for %s\n", qualName)
				failed++
				continue
			}
			fmt.Printf("  %s: %d test cases\n", qualName, len(cases))

			if err := rend.RenderTestFile(pkg, fn, cases); err != nil {
				fmt.Fprintf(os.Stderr, "  FAILED render: %s: %v\n", qualName, err)
				failed++
				continue
			}
			generated++
		}
	}

	fmt.Printf("\nGenerated: %d, Failed: %d\n", generated, failed)

	if generated == 0 && totalFuncs > 0 {
		return fmt.Errorf("generation failed — no tests were produced. Check your AI backend configuration.")
	}
	if failed > 0 {
		return fmt.Errorf("%d functions failed to generate", failed)
	}

	fmt.Println("Run 'goautotest record ./...' to capture golden snapshots.")
	return nil
}

// resolveModel returns the model to use.
// Priority: --model flag > GOAUTOTEST_MODEL env > per-backend default.
func resolveModel(backendDefault string) string {
	if generateModel != "" {
		return generateModel
	}
	if env := os.Getenv("GOAUTOTEST_MODEL"); env != "" {
		return env
	}
	return backendDefault
}

func resolveBackend() (generator.InputGenerator, error) {
	// Priority: --backend flag > GOAUTOTEST_BACKEND env > auto-detect
	backend := generateBackend
	if backend == "" {
		backend = os.Getenv("GOAUTOTEST_BACKEND")
	}

	// Auto-detect if still not specified
	if backend == "" {
		if stored, _ := auth.LoadToken(); stored != nil && stored.GitHubToken != "" {
			backend = "copilot"
		} else if os.Getenv("GITHUB_TOKEN") != "" {
			backend = "github"
		} else if os.Getenv("ANTHROPIC_API_KEY") != "" {
			backend = "anthropic"
		} else {
			return nil, fmt.Errorf("no backend configured. Either:\n" +
				"  goautotest auth login  (OAuth → Copilot — recommended)\n" +
				"  GITHUB_TOKEN env var   (for GitHub Actions)\n" +
				"  ANTHROPIC_API_KEY      (for Anthropic API)")
		}
	}

	switch backend {
	case "copilot":
		token := os.Getenv("GITHUB_TOKEN")
		if token == "" {
			if stored, _ := auth.LoadToken(); stored != nil && stored.GitHubToken != "" {
				token = stored.GitHubToken
				fmt.Printf("Using stored OAuth token (logged in as %s)\n", stored.User)
			}
		}
		if token == "" {
			return nil, fmt.Errorf("no GitHub token available. Run 'goautotest auth login' first")
		}
		model := resolveModel("claude-sonnet-4")
		fmt.Printf("Model: %s\n", model)
		return generator.NewCopilot(token, model), nil

	case "github":
		token := os.Getenv("GITHUB_TOKEN")
		if token == "" {
			return nil, fmt.Errorf("GITHUB_TOKEN environment variable is required for github backend")
		}
		model := resolveModel("openai/gpt-4o")
		fmt.Printf("Model: %s\n", model)
		return generator.NewGitHubModels(token, model), nil

	case "anthropic":
		apiKey := os.Getenv("ANTHROPIC_API_KEY")
		if apiKey == "" {
			return nil, fmt.Errorf("ANTHROPIC_API_KEY environment variable is required for anthropic backend")
		}
		model := resolveModel("claude-sonnet-4-20250514")
		return generator.NewAnthropic(apiKey, model), nil

	default:
		return nil, fmt.Errorf("unknown backend %q (use 'copilot', 'github', or 'anthropic')", backend)
	}
}

func filterStale(pkg analysis.PackageInfo) []analysis.FuncInfo {
	result := analysis.CheckStaleness(pkg)
	// Regenerate stale + missing, skip fresh
	var needsGen []analysis.FuncInfo
	needsGen = append(needsGen, result.Stale...)
	needsGen = append(needsGen, result.Missing...)
	if len(result.Fresh) > 0 {
		fmt.Printf("  %d functions up to date, skipping\n", len(result.Fresh))
	}
	return needsGen
}
