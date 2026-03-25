package generator

import (
	"context"
	"fmt"

	"github.com/trashguy/goautotest/internal/analysis"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// AnthropicGenerator calls the Anthropic API directly.
type AnthropicGenerator struct {
	client anthropic.Client
	model  string
}

// NewAnthropic creates a generator using the Anthropic API.
func NewAnthropic(apiKey string, model string) *AnthropicGenerator {
	client := anthropic.NewClient(option.WithAPIKey(apiKey))
	return &AnthropicGenerator{
		client: client,
		model:  model,
	}
}

func (g *AnthropicGenerator) Name() string { return "anthropic" }

func (g *AnthropicGenerator) GenerateInputs(ctx context.Context, fn analysis.FuncInfo) ([]TestCase, error) {
	prompt := buildPrompt(fn)

	message, err := g.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     g.model,
		MaxTokens: 4096,
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(prompt)),
		},
		Temperature: anthropic.Float(0),
	})
	if err != nil {
		return nil, fmt.Errorf("anthropic API call: %w", err)
	}

	var responseText string
	for _, block := range message.Content {
		if block.Type == "text" {
			responseText = block.Text
			break
		}
	}

	return parseTestCases(responseText)
}

func (g *AnthropicGenerator) GenerateBatch(ctx context.Context, fns []analysis.FuncInfo) (BatchResult, error) {
	// Fallback: call individually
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
