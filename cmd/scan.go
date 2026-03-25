package cmd

import (
	"bufio"
	"fmt"
	"github.com/trashguy/goautotest/internal/analysis"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var scanWrite bool

var scanCmd = &cobra.Command{
	Use:   "scan [packages]",
	Short: "Detect functions that access external resources",
	Long: `Scans exported functions for calls to network, filesystem, database,
or external process packages. Outputs suggested .goautotestignore entries.

With --write, appends detected patterns to .goautotestignore automatically.

Detects:
  - net/http, net, net/smtp, net/rpc
  - os.WriteFile, os.Create, os.Remove, etc. (write operations)
  - os/exec
  - database/sql
  - Common third-party: AWS SDK, GCP, MongoDB, Redis, Postgres, etc.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runScan,
}

func init() {
	scanCmd.Flags().BoolVar(&scanWrite, "write", false, "Append detected patterns to .goautotestignore")
	rootCmd.AddCommand(scanCmd)
}

func runScan(cmd *cobra.Command, args []string) error {
	fmt.Println("Scanning for external resource access...")

	results, err := analysis.DetectExternalResources(args)
	if err != nil {
		return fmt.Errorf("scanning: %w", err)
	}

	if len(results) == 0 {
		fmt.Println("No external resource access detected.")
		return nil
	}

	// Group by function
	type entry struct {
		name    string
		reasons []string
	}
	seen := make(map[string]*entry)
	var order []string

	for _, r := range results {
		name := r.Func.QualifiedName()
		if e, ok := seen[name]; ok {
			e.reasons = append(e.reasons, r.Reason)
		} else {
			seen[name] = &entry{name: name, reasons: []string{r.Reason}}
			order = append(order, name)
		}
	}

	// Load existing ignore patterns to avoid duplicates
	existing := loadExistingIgnore()

	var newEntries []string
	for _, name := range order {
		e := seen[name]
		already := existing[name]
		status := ""
		if already {
			status = " (already ignored)"
		}
		fmt.Printf("  %s%s\n", name, status)
		for _, r := range e.reasons {
			fmt.Printf("    %s\n", r)
		}
		if !already {
			newEntries = append(newEntries, name)
		}
	}

	fmt.Printf("\n%d functions detected, %d new\n", len(order), len(newEntries))

	if len(newEntries) == 0 {
		return nil
	}

	if !scanWrite {
		fmt.Println("\nSuggested additions to .goautotestignore:")
		fmt.Println()
		fmt.Println("# External resource access (detected by goautotest scan)")
		for _, name := range newEntries {
			fmt.Println(name)
		}
		fmt.Println("\nRun with --write to append automatically.")
		return nil
	}

	// Append to .goautotestignore
	f, err := os.OpenFile(".goautotestignore", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening .goautotestignore: %w", err)
	}
	defer f.Close()

	f.WriteString("\n# External resource access (detected by goautotest scan)\n")
	for _, name := range newEntries {
		f.WriteString(name + "\n")
	}

	fmt.Printf("Appended %d entries to .goautotestignore\n", len(newEntries))
	return nil
}

func loadExistingIgnore() map[string]bool {
	patterns := make(map[string]bool)

	f, err := os.Open(".goautotestignore")
	if err != nil {
		return patterns
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns[line] = true
	}
	return patterns
}
