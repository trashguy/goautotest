package cmd

import (
	"encoding/json"
	"fmt"
	"github.com/trashguy/goautotest/internal/analysis"

	"github.com/spf13/cobra"
)

var debugCmd = &cobra.Command{
	Use:    "debug [packages]",
	Short:  "Debug: dump extracted function info as JSON",
	Hidden: true,
	Args:   cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		pkgs, err := analysis.WalkPackages(args)
		if err != nil {
			return err
		}
		out, _ := json.MarshalIndent(pkgs, "", "  ")
		fmt.Println(string(out))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(debugCmd)
}
