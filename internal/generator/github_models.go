package generator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/trashguy/goautotest/internal/analysis"
)

const defaultGitHubModelsEndpoint = "https://models.github.ai/inference/chat/completions"

// GitHubModelsGenerator calls the GitHub Models API (OpenAI-compatible).
// Works with GITHUB_TOKEN in Actions or a PAT with models:read scope.
type GitHubModelsGenerator struct {
	token    string
	model    string
	endpoint string
}

// NewGitHubModels creates a generator using the GitHub Models API.
func NewGitHubModels(token string, model string) *GitHubModelsGenerator {
	return &GitHubModelsGenerator{
		token:    token,
		model:    model,
		endpoint: defaultGitHubModelsEndpoint,
	}
}

func (g *GitHubModelsGenerator) Name() string { return "github-models" }

// openAIRequest is the request body for the OpenAI-compatible chat completions API.
type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Temperature float64         `json:"temperature"`
	MaxTokens   int             `json:"max_tokens"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// openAIResponse is the response from the OpenAI-compatible API.
type openAIResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (g *GitHubModelsGenerator) GenerateInputs(ctx context.Context, fn analysis.FuncInfo) ([]TestCase, error) {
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

	req, err := http.NewRequestWithContext(ctx, "POST", g.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github models API call: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github models API returned %d: %s", resp.StatusCode, string(respBody))
	}

	var oaiResp openAIResponse
	if err := json.Unmarshal(respBody, &oaiResp); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}

	if oaiResp.Error != nil {
		return nil, fmt.Errorf("github models API error: %s", oaiResp.Error.Message)
	}

	if len(oaiResp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}

	return parseTestCases(oaiResp.Choices[0].Message.Content)
}

func (g *GitHubModelsGenerator) GenerateBatch(ctx context.Context, fns []analysis.FuncInfo) (BatchResult, error) {
	result := make(BatchResult)
	for _, fn := range fns {
		cases, err := g.GenerateInputs(ctx, fn)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fn.QualifiedName(), err)
		}
		result[fn.QualifiedName()] = cases
	}
	return result, nil
}
