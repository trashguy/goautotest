package cmd

import (
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "goautotest",
	Short: "Auto-generate snapshot tests for Go packages using AST analysis and Claude",
	Long: `goautotest analyzes your Go packages, generates adversarial test inputs
using Claude, and verifies outputs against golden JSON snapshots.

Workflow:
  1. goautotest generate ./...   # Claude picks inputs, writes _test.go
  2. goautotest record ./...     # Runs tests, captures golden .snap.json
  3. go test ./...               # CI compares output to snapshots`,
}

func Execute() error {
	return rootCmd.Execute()
}
