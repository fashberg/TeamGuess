package ai

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

type anthropicProvider struct {
	client anthropic.Client
	model  string
	effort string
}

func newAnthropic(s Settings, apiKey string) *anthropicProvider {
	opts := []option.RequestOption{option.WithAPIKey(apiKey)}
	if s.Endpoint != "" {
		opts = append(opts, option.WithBaseURL(s.Endpoint))
	}
	model := s.Model
	if model == "" {
		model = "claude-opus-5-5"
	}
	return &anthropicProvider{client: anthropic.NewClient(opts...), model: model, effort: s.Effort}
}

func (p *anthropicProvider) Complete(ctx context.Context, req Request) (Response, error) {
	content := make([]anthropic.ContentBlockParamUnion, 0, len(req.Images)+1)
	for _, img := range req.Images {
		content = append(content, anthropic.NewImageBlockBase64(img.MediaType, base64.StdEncoding.EncodeToString(img.Data)))
	}
	content = append(content, anthropic.NewTextBlock(req.Prompt))

	maxTokens := int64(req.MaxTokens)
	if maxTokens == 0 {
		maxTokens = 4096
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(p.model),
		MaxTokens: maxTokens,
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(content...)},
	}
	if req.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: req.System}}
	}
	cfg := anthropic.OutputConfigParam{}
	if p.effort != "" {
		cfg.Effort = anthropic.OutputConfigEffort(p.effort)
	}
	if req.Schema != nil {
		cfg.Format = anthropic.JSONOutputFormatParam{Schema: req.Schema}
	}
	params.OutputConfig = cfg

	msg, err := p.client.Messages.New(ctx, params)
	if err != nil {
		return Response{}, err
	}
	if msg.StopReason == "refusal" {
		return Response{Refused: true}, nil
	}
	var sb strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			sb.WriteString(t.Text)
		}
	}
	return Response{Text: sb.String()}, nil
}
