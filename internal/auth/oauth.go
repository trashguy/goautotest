// Package auth implements GitHub OAuth device flow authentication
// with Copilot token exchange, matching the pattern used by
// GitHub Copilot plugins (VS Code, Vim/Neovim, OpenCode, etc).
package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// CopilotClientID is the GitHub Copilot Vim/Neovim plugin OAuth App client ID.
// This is the same client ID used by open-source Copilot integrations.
// It grants access to the Copilot API (which hosts Claude and other models).
const CopilotClientID = "Iv1.b507a08c87ecfe98"

// DeviceCodeResponse is the initial response from the device flow.
type DeviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// OAuthTokenResponse is the GitHub OAuth token response.
type OAuthTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Scope       string `json:"scope"`
}

// CopilotTokenResponse is the Copilot session token response.
type CopilotTokenResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	Endpoints struct {
		API string `json:"api"`
	} `json:"endpoints"`
}

// RequestDeviceCode initiates the GitHub device flow.
func RequestDeviceCode(clientID string) (*DeviceCodeResponse, error) {
	data := url.Values{
		"client_id": {clientID},
		"scope":     {"read:user"},
	}

	req, err := http.NewRequest("POST", "https://github.com/login/device/code", strings.NewReader(data.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("requesting device code: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("device code request failed (%d): %s", resp.StatusCode, body)
	}

	var dcr DeviceCodeResponse
	if err := json.Unmarshal(body, &dcr); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}

	return &dcr, nil
}

// PollForToken polls GitHub until the user authorizes or the code expires.
func PollForToken(ctx context.Context, clientID string, deviceCode string, interval int) (*OAuthTokenResponse, error) {
	if interval < 5 {
		interval = 5
	}

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		token, err := checkToken(clientID, deviceCode)
		if err != nil {
			return nil, err
		}
		if token != nil {
			return token, nil
		}

		// Wait before next poll
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(interval) * time.Second):
		}
	}
}

// GetCopilotToken exchanges a GitHub OAuth token for a Copilot session token.
// This is the same flow used by Copilot plugins to access Claude and other models.
func GetCopilotToken(githubToken string) (*CopilotTokenResponse, error) {
	req, err := http.NewRequest("GET", "https://api.github.com/copilot_internal/v2/token", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+githubToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "goautotest/1.0")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("requesting copilot token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("copilot token request failed (%d): %s\n"+
			"Make sure your GitHub account has an active Copilot subscription.", resp.StatusCode, body)
	}

	var ctr CopilotTokenResponse
	if err := json.Unmarshal(body, &ctr); err != nil {
		return nil, fmt.Errorf("parsing copilot token: %w", err)
	}

	return &ctr, nil
}

func checkToken(clientID, deviceCode string) (*OAuthTokenResponse, error) {
	data := url.Values{
		"client_id":   {clientID},
		"device_code": {deviceCode},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
	}

	req, err := http.NewRequest("POST", "https://github.com/login/oauth/access_token", strings.NewReader(data.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("polling for token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}

	if errCode, ok := raw["error"].(string); ok {
		switch errCode {
		case "authorization_pending":
			return nil, nil // keep polling
		case "slow_down":
			return nil, nil
		case "expired_token":
			return nil, fmt.Errorf("device code expired — please try again")
		case "access_denied":
			return nil, fmt.Errorf("authorization denied by user")
		default:
			desc, _ := raw["error_description"].(string)
			return nil, fmt.Errorf("auth error: %s — %s", errCode, desc)
		}
	}

	accessToken, _ := raw["access_token"].(string)
	if accessToken == "" {
		return nil, fmt.Errorf("unexpected response: %s", body)
	}

	return &OAuthTokenResponse{
		AccessToken: accessToken,
		TokenType:   fmt.Sprintf("%v", raw["token_type"]),
		Scope:       fmt.Sprintf("%v", raw["scope"]),
	}, nil
}
