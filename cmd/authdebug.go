package cmd

import (
	"encoding/json"
	"fmt"
	"github.com/trashguy/goautotest/internal/auth"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

var authDebugCmd = &cobra.Command{
	Use:    "debug",
	Short:  "Debug OAuth flow",
	Hidden: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		clientID := auth.CopilotClientID
		fmt.Println("Client ID:", clientID)

		dcr, err := auth.RequestDeviceCode(clientID)
		if err != nil {
			return fmt.Errorf("device code: %w", err)
		}
		fmt.Printf("Device code: %s\n", dcr.DeviceCode[:8]+"...")
		fmt.Printf("User code: %s\n", dcr.UserCode)
		fmt.Printf("URL: %s\n", dcr.VerificationURI)
		fmt.Printf("Interval: %d\n", dcr.Interval)
		fmt.Printf("Expires: %d\n\n", dcr.ExpiresIn)

		fmt.Println("Go authorize, then press enter...")
		fmt.Scanln()

		// Manual poll to see raw response
		data := url.Values{
			"client_id":   {clientID},
			"device_code": {dcr.DeviceCode},
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		}

		req, _ := http.NewRequest("POST", "https://github.com/login/oauth/access_token",
			strings.NewReader(data.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		body, _ := io.ReadAll(resp.Body)
		fmt.Printf("Status: %d\n", resp.StatusCode)
		fmt.Printf("Raw response: %s\n", body)

		var raw map[string]any
		json.Unmarshal(body, &raw)
		fmt.Printf("Parsed: %+v\n", raw)

		return nil
	},
}

func init() {
	authCmd.AddCommand(authDebugCmd)
}
