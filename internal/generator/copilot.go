package generator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"goautotest/internal/analysis"
	"goautotest/internal/auth"
)

const defaultCopilotEndpoint = "https://api.individual.githubcopilot.com/chat/completions"

// CopilotGenerator calls the GitHub Copilot API using a Copilot session token.
// This provides access to Claude and other models available through Copilot.
type CopilotGenerator struct {
	githubToken string
	model       string

	// Cached Copilot session token (short-lived, auto-refreshed)
	copilotToken    string
	copilotEndpoint string
	tokenExpiresAt  time.Time
}

// NewCopilot creates a generator using the GitHub Copilot API.
func NewCopilot(githubToken string, model string) *CopilotGenerator {
	return &CopilotGenerator{
		githubToken: githubToken,
		model:       model,
	}
}

func (g *CopilotGenerator) Name() string { return "copilot" }

func (g *CopilotGenerator) GenerateInputs(ctx context.Context, fn analysis.FuncInfo) ([]TestCase, error) {
	if err := g.ensureToken(); err != nil {
		return nil, err
	}

	prompt := buildPrompt(fn)

	reqBody := openAIRequest{
		Model: g.model,
		Messages: []openAIMessage{
			{Role: "user", Content: prompt},
		},
		Temperature: 0,
		MaxTokens:   4096,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	endpoint := g.copilotEndpoint
	if endpoint == "" {
		endpoint = defaultCopilotEndpoint
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.copilotToken)
	req.Header.Set("Editor-Version", "goautotest/1.0")
	req.Header.Set("Copilot-Integration-Id", "vscode-chat")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("copilot API call: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("copilot API returned %d: %s", resp.StatusCode, string(respBody))
	}

	var oaiResp openAIResponse
	if err := json.Unmarshal(respBody, &oaiResp); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}

	if oaiResp.Error != nil {
		return nil, fmt.Errorf("copilot API error: %s", oaiResp.Error.Message)
	}

	if len(oaiResp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}

	return parseTestCases(oaiResp.Choices[0].Message.Content)
}

// ensureToken refreshes the Copilot session token if expired.
func (g *CopilotGenerator) ensureToken() error {
	if g.copilotToken != "" && time.Now().Before(g.tokenExpiresAt.Add(-30*time.Second)) {
		return nil // still valid
	}

	ctr, err := auth.GetCopilotToken(g.githubToken)
	if err != nil {
		return fmt.Errorf("getting copilot token: %w", err)
	}

	g.copilotToken = ctr.Token
	g.tokenExpiresAt = time.Unix(ctr.ExpiresAt, 0)
	if ctr.Endpoints.API != "" {
		g.copilotEndpoint = ctr.Endpoints.API + "/chat/completions"
	}

	return nil
}
