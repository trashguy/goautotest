package generator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/trashguy/goautotest/internal/analysis"
	"github.com/trashguy/goautotest/internal/auth"
)

const defaultCopilotEndpoint = "https://api.individual.githubcopilot.com/chat/completions"

// CopilotGenerator calls the GitHub Copilot API using a Copilot session token.
type CopilotGenerator struct {
	githubToken string
	model       string

	copilotToken    string
	copilotEndpoint string
	tokenExpiresAt  time.Time
}

func NewCopilot(githubToken string, model string) *CopilotGenerator {
	return &CopilotGenerator{
		githubToken: githubToken,
		model:       model,
	}
}

func (g *CopilotGenerator) Name() string { return "copilot" }

func (g *CopilotGenerator) GenerateInputs(ctx context.Context, fn analysis.FuncInfo) ([]TestCase, error) {
	responseText, err := g.call(ctx, buildPrompt(fn), 4096)
	if err != nil {
		return nil, err
	}
	return parseTestCases(responseText)
}

func (g *CopilotGenerator) GenerateBatch(ctx context.Context, fns []analysis.FuncInfo) (BatchResult, error) {
	if len(fns) == 0 {
		return BatchResult{}, nil
	}
	if len(fns) == 1 {
		cases, err := g.GenerateInputs(ctx, fns[0])
		if err != nil {
			return nil, err
		}
		return BatchResult{fns[0].QualifiedName(): cases}, nil
	}

	// Scale max tokens with number of functions (~800 tokens per function)
	maxTokens := min(len(fns)*800, 16384)

	responseText, err := g.call(ctx, buildBatchPrompt(fns), maxTokens)
	if err != nil {
		return nil, err
	}
	return parseBatchResult(responseText)
}

func (g *CopilotGenerator) call(ctx context.Context, prompt string, maxTokens int) (string, error) {
	if err := g.ensureToken(); err != nil {
		return "", err
	}

	reqBody := openAIRequest{
		Model: g.model,
		Messages: []openAIMessage{
			{Role: "user", Content: prompt},
		},
		Temperature: 0,
		MaxTokens:   maxTokens,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshaling request: %w", err)
	}

	endpoint := g.copilotEndpoint
	if endpoint == "" {
		endpoint = defaultCopilotEndpoint
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.copilotToken)
	req.Header.Set("Editor-Version", "goautotest/1.0")
	req.Header.Set("Copilot-Integration-Id", "vscode-chat")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("copilot API call: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("copilot API returned %d: %s", resp.StatusCode, string(respBody))
	}

	var oaiResp openAIResponse
	if err := json.Unmarshal(respBody, &oaiResp); err != nil {
		return "", fmt.Errorf("parsing response: %w", err)
	}

	if oaiResp.Error != nil {
		return "", fmt.Errorf("copilot API error: %s", oaiResp.Error.Message)
	}

	if len(oaiResp.Choices) == 0 {
		return "", fmt.Errorf("no choices in response")
	}

	return oaiResp.Choices[0].Message.Content, nil
}

func (g *CopilotGenerator) ensureToken() error {
	if g.copilotToken != "" && time.Now().Before(g.tokenExpiresAt.Add(-30*time.Second)) {
		return nil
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
