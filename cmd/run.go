package cmd

import (
	"fmt"
	"github.com/trashguy/goautotest/internal/analysis"
	"github.com/trashguy/goautotest/internal/renderer"
	"os"
	"os/exec"

	"github.com/spf13/cobra"
)

var runStage bool

var runCmd = &cobra.Command{
	Use:   "run [packages]",
	Short: "Check, generate, record, and optionally stage in one step",
	Long: `All-in-one command: checks for stale tests, generates missing/changed ones,
records golden snapshots, and optionally stages snapshot changes for commit.

This is what the pre-commit hook calls. Equivalent to:
  goautotest check ./...
  goautotest generate ./...
  goautotest record ./...
  git add .goautotest/snapshots/   (with --stage)`,
	Args: cobra.MinimumNArgs(1),
	RunE: runRun,
}

func init() {
	runCmd.Flags().BoolVar(&runStage, "stage", false, "Stage snapshot changes with git add")
	rootCmd.AddCommand(runCmd)
}

func runRun(cmd *cobra.Command, args []string) error {
	// Step 1: Check staleness
	fmt.Println("Checking for stale tests...")
	pkgs, err := analysis.WalkPackages(args)
	if err != nil {
		return fmt.Errorf("walking packages: %w", err)
	}

	totalStale := 0
	totalMissing := 0
	totalFresh := 0
	var needsGen []analysis.PackageInfo

	for _, pkg := range pkgs {
		result := analysis.CheckStaleness(pkg)
		totalFresh += len(result.Fresh)
		totalStale += len(result.Stale)
		totalMissing += len(result.Missing)

		if len(result.Stale)+len(result.Missing) > 0 {
			// Build a package with only the functions that need generation
			genPkg := pkg
			genPkg.Functions = append(result.Stale, result.Missing...)
			needsGen = append(needsGen, genPkg)
		}
	}

	fmt.Printf("  %d fresh, %d stale, %d missing\n", totalFresh, totalStale, totalMissing)

	if len(needsGen) == 0 {
		fmt.Println("All tests up to date. Nothing to do.")
		return nil
	}

	// Step 2: Generate
	fmt.Printf("\nGenerating tests for %d functions...\n", totalStale+totalMissing)
	gen, err := resolveBackend()
	if err != nil {
		return err
	}

	rend := renderer.New()

	for _, pkg := range needsGen {
		fmt.Printf("\n  Package: %s (%d functions)\n", pkg.Name, len(pkg.Functions))

		batchResult, err := gen.GenerateBatch(cmd.Context(), pkg.Functions)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  Batch failed, falling back to individual: %v\n", err)
			for _, fn := range pkg.Functions {
				cases, err := gen.GenerateInputs(cmd.Context(), fn)
				if err != nil {
					fmt.Fprintf(os.Stderr, "    %s: %v\n", fn.QualifiedName(), err)
					continue
				}
				fmt.Printf("    %s: %d cases\n", fn.QualifiedName(), len(cases))
				if err := rend.RenderTestFile(pkg, fn, cases); err != nil {
					fmt.Fprintf(os.Stderr, "    render %s: %v\n", fn.QualifiedName(), err)
				}
			}
			continue
		}

		for _, fn := range pkg.Functions {
			cases, ok := batchResult[fn.QualifiedName()]
			if !ok || len(cases) == 0 {
				fmt.Fprintf(os.Stderr, "    %s: no cases returned\n", fn.QualifiedName())
				continue
			}
			fmt.Printf("    %s: %d cases\n", fn.QualifiedName(), len(cases))
			if err := rend.RenderTestFile(pkg, fn, cases); err != nil {
				fmt.Fprintf(os.Stderr, "    render %s: %v\n", fn.QualifiedName(), err)
			}
		}
	}

	// Step 3: Record
	fmt.Println("\nRecording snapshots...")
	goTest := exec.CommandContext(cmd.Context(), "go", append([]string{"test", "-count=1", "-run", "TestAutotest_"}, args...)...)
	goTest.Env = append(os.Environ(), "UPDATE_SNAPSHOTS=true")
	goTest.Stdout = os.Stdout
	goTest.Stderr = os.Stderr

	if err := goTest.Run(); err != nil {
		return fmt.Errorf("recording failed: %w", err)
	}

	// Step 4: Stage snapshots
	if runStage {
		fmt.Println("\nStaging snapshot changes...")
		gitAdd := exec.Command("git", "add", ".goautotest/snapshots/")
		gitAdd.Stdout = os.Stdout
		gitAdd.Stderr = os.Stderr
		if err := gitAdd.Run(); err != nil {
			return fmt.Errorf("git add failed: %w", err)
		}
	}

	fmt.Println("\nDone.")
	return nil
}
