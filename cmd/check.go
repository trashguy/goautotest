package cmd

import (
	"fmt"
	"github.com/trashguy/goautotest/internal/analysis"
	"os"

	"github.com/spf13/cobra"
)

var checkCmd = &cobra.Command{
	Use:   "check [packages]",
	Short: "Check for stale or missing tests",
	Long: `Compares current function signatures against the signature hashes
embedded in generated test files. Reports functions that are new,
changed, or removed.

Exit code 0 = all tests up to date.
Exit code 1 = stale or missing tests detected.

Useful in CI to skip regeneration when nothing changed.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runCheck,
}

func init() {
	rootCmd.AddCommand(checkCmd)
}

func runCheck(cmd *cobra.Command, args []string) error {
	pkgs, err := analysis.WalkPackages(args)
	if err != nil {
		return fmt.Errorf("walking packages: %w", err)
	}

	totalStale := 0
	totalMissing := 0
	totalFresh := 0

	for _, pkg := range pkgs {
		result := analysis.CheckStaleness(pkg)

		if len(result.Stale) == 0 && len(result.Missing) == 0 {
			fmt.Printf("  %s: %d functions, all fresh\n", pkg.Name, len(result.Fresh))
			totalFresh += len(result.Fresh)
			continue
		}

		fmt.Printf("  %s:\n", pkg.Name)

		for _, fn := range result.Fresh {
			fmt.Printf("    %s [fresh]\n", fn.QualifiedName())
			totalFresh++
		}
		for _, fn := range result.Stale {
			fmt.Printf("    %s [stale — signature changed]\n", fn.QualifiedName())
			totalStale++
		}
		for _, fn := range result.Missing {
			fmt.Printf("    %s [missing — no test file]\n", fn.QualifiedName())
			totalMissing++
		}
	}

	fmt.Printf("\n%d fresh, %d stale, %d missing\n", totalFresh, totalStale, totalMissing)

	if totalStale+totalMissing > 0 {
		fmt.Fprintf(os.Stderr, "Run 'goautotest generate' to update.\n")
		return fmt.Errorf("tests need regeneration")
	}

	return nil
}
