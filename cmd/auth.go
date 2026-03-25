package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/trashguy/goautotest/internal/auth"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Manage GitHub authentication",
}

var authLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with GitHub via OAuth device flow",
	Long: `Authenticates with GitHub using the same OAuth flow as Copilot plugins.
You'll get a code to enter at github.com/login/device.

After login, the 'copilot' backend is available with access to Claude
and other models through your Copilot subscription.

Token is stored in ~/.config/goautotest/auth.json (owner-only permissions).`,
	RunE: runAuthLogin,
}

var authStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show current authentication status",
	RunE:  runAuthStatus,
}

var authLogoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Remove stored authentication",
	RunE:  runAuthLogout,
}

func init() {
	rootCmd.AddCommand(authCmd)
	authCmd.AddCommand(authLoginCmd)
	authCmd.AddCommand(authStatusCmd)
	authCmd.AddCommand(authLogoutCmd)
}

func runAuthLogin(cmd *cobra.Command, args []string) error {
	clientID := os.Getenv("GOAUTOTEST_GITHUB_CLIENT_ID")
	if clientID == "" {
		clientID = auth.CopilotClientID
	}

	fmt.Println("Requesting device code...")
	dcr, err := auth.RequestDeviceCode(clientID)
	if err != nil {
		return err
	}

	fmt.Println()
	fmt.Println("  Open this URL in your browser:")
	fmt.Printf("  %s\n", dcr.VerificationURI)
	fmt.Println()
	fmt.Printf("  Enter code: %s\n", dcr.UserCode)
	fmt.Println()
	fmt.Println("Waiting for authorization...")

	ctx, cancel := context.WithTimeout(cmd.Context(), time.Duration(dcr.ExpiresIn)*time.Second)
	defer cancel()

	token, err := auth.PollForToken(ctx, clientID, dcr.DeviceCode, dcr.Interval)
	if err != nil {
		return err
	}

	// Fetch user info
	user, err := fetchGitHubUser(token.AccessToken)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not fetch user info: %v\n", err)
		user = "unknown"
	}

	// Verify Copilot access
	fmt.Println("Verifying Copilot access...")
	_, copilotErr := auth.GetCopilotToken(token.AccessToken)

	if err := auth.SaveToken(token.AccessToken, token.Scope, user); err != nil {
		return fmt.Errorf("saving token: %w", err)
	}

	fmt.Printf("\nAuthenticated as %s\n", user)
	if copilotErr != nil {
		fmt.Printf("Warning: Copilot access not available (%v)\n", copilotErr)
		fmt.Println("The token works for GitHub Models API but not Copilot.")
		fmt.Println("Make sure your account has an active Copilot subscription.")
	} else {
		fmt.Println("Copilot access verified — Claude models available.")
	}
	fmt.Println("Token saved to ~/.config/goautotest/auth.json")
	return nil
}

func runAuthStatus(cmd *cobra.Command, args []string) error {
	stored, err := auth.LoadToken()
	if err != nil {
		return err
	}

	if stored == nil || stored.GitHubToken == "" {
		fmt.Println("Not logged in. Run 'goautotest auth login' to authenticate.")
		return nil
	}

	// Verify token is still valid
	user, err := fetchGitHubUser(stored.GitHubToken)
	if err != nil {
		fmt.Printf("Stored token for %s (may be expired: %v)\n", stored.User, err)
		return nil
	}

	fmt.Printf("Logged in as %s\n", user)

	// Check Copilot access
	_, copilotErr := auth.GetCopilotToken(stored.GitHubToken)
	if copilotErr == nil {
		fmt.Println("Copilot: active (Claude models available)")
	} else {
		fmt.Println("Copilot: not available (GitHub Models API only)")
	}

	// Mask token for display
	token := stored.GitHubToken
	if len(token) > 8 {
		token = token[:4] + "..." + token[len(token)-4:]
	}
	fmt.Printf("Token: %s\n", token)
	return nil
}

func runAuthLogout(cmd *cobra.Command, args []string) error {
	if err := auth.ClearToken(); err != nil {
		return err
	}
	fmt.Println("Logged out. Token removed.")
	return nil
}

func fetchGitHubUser(token string) (string, error) {
	req, err := http.NewRequest("GET", "https://api.github.com/user", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub API returned %d: %s", resp.StatusCode, body)
	}

	var user struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		return "", err
	}

	return user.Login, nil
}
