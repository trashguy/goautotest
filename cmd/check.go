package cmd

import (
	"fmt"
	"goautotest/internal/analysis"

	"github.com/spf13/cobra"
)

var checkCmd = &cobra.Command{
	Use:   "check [packages]",
	Short: "Check for stale or missing tests",
	Long: `Compares current function signatures against the signature hashes
embedded in generated test files. Reports functions that are new,
changed, or removed.`,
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

	stale := 0
	for _, pkg := range pkgs {
		for _, fn := range pkg.Functions {
			// TODO: compare against hash in existing test file
			fmt.Printf("  %s: %s [%s]\n", fn.QualifiedName(), fn.SignatureHash, "unknown")
			stale++
		}
	}

	if stale > 0 {
		fmt.Printf("\n%d functions need test regeneration. Run 'goautotest generate ./...'\n", stale)
		return fmt.Errorf("stale tests detected")
	}

	fmt.Println("All tests up to date.")
	return nil
}
