// Package auth implements GitHub OAuth device flow authentication.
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

// Default GitHub OAuth App client ID.
// Users can register their own at https://github.com/settings/developers
// and set GOAUTOTEST_GITHUB_CLIENT_ID to override.
const DefaultClientID = "Ov23liJHnUMZHELqMdcv"

// DeviceCodeResponse is the initial response from the device flow.
type DeviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// TokenResponse is the successful auth response.
type TokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Scope       string `json:"scope"`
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
func PollForToken(ctx context.Context, clientID string, deviceCode string, interval int) (*TokenResponse, error) {
	if interval < 5 {
		interval = 5
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			token, err := checkToken(clientID, deviceCode)
			if err != nil {
				return nil, err
			}
			if token != nil {
				return token, nil
			}
			// nil token, nil error = still pending, keep polling
		}
	}
}

func checkToken(clientID, deviceCode string) (*TokenResponse, error) {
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

	// Check for errors
	if errCode, ok := raw["error"].(string); ok {
		switch errCode {
		case "authorization_pending":
			return nil, nil // keep polling
		case "slow_down":
			return nil, nil // keep polling (we'll naturally slow down next tick)
		case "expired_token":
			return nil, fmt.Errorf("device code expired — please try again")
		case "access_denied":
			return nil, fmt.Errorf("authorization denied by user")
		default:
			desc, _ := raw["error_description"].(string)
			return nil, fmt.Errorf("auth error: %s — %s", errCode, desc)
		}
	}

	// Success
	accessToken, _ := raw["access_token"].(string)
	if accessToken == "" {
		return nil, fmt.Errorf("unexpected response: %s", body)
	}

	return &TokenResponse{
		AccessToken: accessToken,
		TokenType:   raw["token_type"].(string),
		Scope:       fmt.Sprintf("%v", raw["scope"]),
	}, nil
}
