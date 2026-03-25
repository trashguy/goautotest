package cmd

import (
	"fmt"
	"github.com/trashguy/goautotest/internal/auth"

	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage persistent settings",
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a config value",
	Long: `Set persistent defaults. Available keys:
  model    Default model (e.g., claude-sonnet-4, claude-opus-4, openai/gpt-4o)
  backend  Default backend (copilot, github, anthropic)

Flags like --model and --backend override these. Config is stored in
~/.config/goautotest/config.json`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		key, value := args[0], args[1]

		cfg, err := auth.LoadConfig()
		if err != nil {
			return err
		}

		switch key {
		case "model":
			cfg.Model = value
		case "backend":
			switch value {
			case "copilot", "github", "anthropic":
			default:
				return fmt.Errorf("unknown backend %q (use copilot, github, or anthropic)", value)
			}
			cfg.Backend = value
		default:
			return fmt.Errorf("unknown key %q (available: model, backend)", key)
		}

		if err := auth.SaveConfig(cfg); err != nil {
			return err
		}
		fmt.Printf("%s = %s\n", key, value)
		return nil
	},
}

var configGetCmd = &cobra.Command{
	Use:   "get [key]",
	Short: "Show config values",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := auth.LoadConfig()
		if err != nil {
			return err
		}

		if len(args) == 1 {
			switch args[0] {
			case "model":
				fmt.Println(cfg.Model)
			case "backend":
				fmt.Println(cfg.Backend)
			default:
				return fmt.Errorf("unknown key %q", args[0])
			}
			return nil
		}

		// Show all
		if cfg.Model != "" {
			fmt.Printf("model   = %s\n", cfg.Model)
		}
		if cfg.Backend != "" {
			fmt.Printf("backend = %s\n", cfg.Backend)
		}
		if cfg.Model == "" && cfg.Backend == "" {
			fmt.Println("No config set. Using defaults.")
		}
		return nil
	},
}

func init() {
	rootCmd.AddCommand(configCmd)
	configCmd.AddCommand(configSetCmd)
	configCmd.AddCommand(configGetCmd)
}
