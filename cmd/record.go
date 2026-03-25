package cmd

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/spf13/cobra"
)

var recordCmd = &cobra.Command{
	Use:   "record [packages]",
	Short: "Run generated tests and capture golden snapshots",
	Long: `Runs the generated test files with UPDATE_SNAPSHOTS=true, which causes
the snapshot helper to write actual outputs to .snap.json golden files
instead of comparing against them.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runRecord,
}

func init() {
	rootCmd.AddCommand(recordCmd)
}

func runRecord(cmd *cobra.Command, args []string) error {
	fmt.Println("Recording golden snapshots...")

	goTest := exec.CommandContext(cmd.Context(), "go", append([]string{"test", "-v", "-count=1", "-run", "TestAutotest_"}, args...)...)
	goTest.Env = append(os.Environ(), "UPDATE_SNAPSHOTS=true")
	goTest.Stdout = os.Stdout
	goTest.Stderr = os.Stderr

	if err := goTest.Run(); err != nil {
		return fmt.Errorf("recording failed: %w", err)
	}

	fmt.Println("\nSnapshots recorded. Run 'go test ./...' to verify.")
	return nil
}
