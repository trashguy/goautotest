package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"
)

var hookCmd = &cobra.Command{
	Use:   "hook",
	Short: "Manage git hooks",
}

var hookInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install the pre-commit hook",
	Long: `Installs a git pre-commit hook that runs 'goautotest run --stage'
on staged Go files. Only runs if .go files are in the changeset.

The hook:
  1. Checks if any .go files are staged
  2. Runs goautotest run --stage ./... (check → generate → record → stage snapshots)
  3. Allows the commit to proceed if tests pass`,
	RunE: runHookInstall,
}

var hookUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove the pre-commit hook",
	RunE:  runHookUninstall,
}

func init() {
	rootCmd.AddCommand(hookCmd)
	hookCmd.AddCommand(hookInstallCmd)
	hookCmd.AddCommand(hookUninstallCmd)
}

const hookScript = `#!/bin/sh
# goautotest pre-commit hook
# Regenerates tests and snapshots for changed Go packages

# Check if any .go files (non-test) are staged
STAGED_GO=$(git diff --cached --name-only --diff-filter=ACM | grep '\.go$' | grep -v '_test\.go$' || true)

if [ -z "$STAGED_GO" ]; then
    exit 0
fi

# Find affected packages
PACKAGES=$(echo "$STAGED_GO" | xargs -I{} dirname {} | sort -u | sed 's|^|./|')

echo "goautotest: checking $PACKAGES"

# Run goautotest (check → generate → record → stage snapshots)
goautotest run --stage $PACKAGES

if [ $? -ne 0 ]; then
    echo "goautotest: generation or tests failed"
    exit 1
fi
`

func runHookInstall(cmd *cobra.Command, args []string) error {
	// Find git hooks dir
	out, err := exec.Command("git", "rev-parse", "--git-dir").Output()
	if err != nil {
		return fmt.Errorf("not a git repository")
	}
	gitDir := filepath.Clean(string(out[:len(out)-1])) // trim newline
	hooksDir := filepath.Join(gitDir, "hooks")

	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return fmt.Errorf("creating hooks dir: %w", err)
	}

	hookPath := filepath.Join(hooksDir, "pre-commit")

	// Check for existing hook
	if _, err := os.Stat(hookPath); err == nil {
		existing, _ := os.ReadFile(hookPath)
		if len(existing) > 0 && string(existing) != hookScript {
			fmt.Println("Existing pre-commit hook found. Backing up to pre-commit.bak")
			if err := os.WriteFile(hookPath+".bak", existing, 0o755); err != nil {
				return fmt.Errorf("backing up hook: %w", err)
			}
		}
	}

	if err := os.WriteFile(hookPath, []byte(hookScript), 0o755); err != nil {
		return fmt.Errorf("writing hook: %w", err)
	}

	fmt.Printf("Installed pre-commit hook at %s\n", hookPath)
	fmt.Println("The hook will run 'goautotest run --stage' when .go files are committed.")
	return nil
}

func runHookUninstall(cmd *cobra.Command, args []string) error {
	out, err := exec.Command("git", "rev-parse", "--git-dir").Output()
	if err != nil {
		return fmt.Errorf("not a git repository")
	}
	gitDir := filepath.Clean(string(out[:len(out)-1]))
	hookPath := filepath.Join(gitDir, "hooks", "pre-commit")

	existing, err := os.ReadFile(hookPath)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Println("No pre-commit hook found.")
			return nil
		}
		return err
	}

	// Only remove if it's our hook
	if string(existing) != hookScript {
		return fmt.Errorf("pre-commit hook exists but wasn't installed by goautotest. Remove manually.")
	}

	if err := os.Remove(hookPath); err != nil {
		return err
	}

	// Restore backup if exists
	if backup, err := os.ReadFile(hookPath + ".bak"); err == nil {
		os.WriteFile(hookPath, backup, 0o755)
		os.Remove(hookPath + ".bak")
		fmt.Println("Restored previous pre-commit hook from backup.")
	}

	fmt.Println("Pre-commit hook removed.")
	return nil
}
