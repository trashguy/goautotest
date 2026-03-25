package cmd

import (
	"fmt"
	"goautotest/internal/analysis"
	"goautotest/internal/generator"
	"goautotest/internal/renderer"
	"os"

	"github.com/spf13/cobra"
)

var (
	generateModel string
	generateForce bool
)

var generateCmd = &cobra.Command{
	Use:   "generate [packages]",
	Short: "Generate test files with Claude-picked adversarial inputs",
	Long: `Analyzes exported functions via AST, sends signatures to Claude to generate
adversarial test inputs, and writes _test.go files. Does NOT predict outputs.

Run 'goautotest record' after generating to capture golden snapshots.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runGenerate,
}

func init() {
	generateCmd.Flags().StringVar(&generateModel, "model", "claude-sonnet-4-20250514", "Claude model to use")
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

	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("ANTHROPIC_API_KEY environment variable is required")
	}

	gen := generator.New(apiKey, generateModel)
	rend := renderer.New()

	for _, pkg := range pkgs {
		fmt.Printf("\nPackage: %s\n", pkg.Name)

		// Filter to functions that need generation (unless --force)
		funcs := pkg.Functions
		if !generateForce {
			funcs = filterStale(pkg)
		}

		if len(funcs) == 0 {
			fmt.Println("  All tests up to date.")
			continue
		}

		for _, fn := range funcs {
			qualName := fn.QualifiedName()
			fmt.Printf("  Generating tests for %s...\n", qualName)

			cases, err := gen.GenerateInputs(cmd.Context(), fn)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  Warning: failed to generate for %s: %v\n", qualName, err)
				continue
			}

			fmt.Printf("  Got %d test cases\n", len(cases))

			if err := rend.RenderTestFile(pkg, fn, cases); err != nil {
				fmt.Fprintf(os.Stderr, "  Warning: failed to render %s: %v\n", qualName, err)
				continue
			}
		}
	}

	fmt.Println("\nDone. Run 'goautotest record ./...' to capture golden snapshots.")
	return nil
}

func filterStale(pkg analysis.PackageInfo) []analysis.FuncInfo {
	// For now, return all functions. Staleness checking will compare
	// signature hashes embedded in existing test files.
	// TODO: implement staleness detection via signature hash comparison
	return pkg.Functions
}
