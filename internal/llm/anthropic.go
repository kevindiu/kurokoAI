package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// AnthropicProvider wraps the official anthropic-sdk-go client for Claude models.
type AnthropicProvider struct {
	id     string
	client anthropic.Client
}

func NewAnthropicProvider(id, apiKey, baseURL string) *AnthropicProvider {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
	}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &AnthropicProvider{
		id:     id,
		client: anthropic.NewClient(opts...),
	}
}

func (p *AnthropicProvider) ID() string { return p.id }

func (p *AnthropicProvider) Generate(ctx context.Context, req Request, onStream func(StreamEvent)) (*Response, error) {
	maxTokens := int64(req.MaxTokens)
	if maxTokens <= 0 {
		maxTokens = 8192
	}

	msgs := make([]anthropic.MessageParam, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			if len(m.Attachments) > 0 {
				blocks := make([]anthropic.ContentBlockParamUnion, 0, len(m.Attachments)+1)
				for _, att := range m.Attachments {
					b64 := base64.StdEncoding.EncodeToString(att.Data)
					if strings.HasPrefix(att.MimeType, "image/") {
						blocks = append(blocks, anthropic.NewImageBlockBase64(att.MimeType, b64))
					} else if att.MimeType == "application/pdf" {
						blocks = append(blocks, anthropic.NewDocumentBlock(anthropic.Base64PDFSourceParam{
							Data: b64,
						}))
					}
				}
				if m.Content != "" {
					blocks = append(blocks, anthropic.NewTextBlock(m.Content))
				}
				msgs = append(msgs, anthropic.NewUserMessage(blocks...))
			} else {
				msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Content)))
			}
		case "tool":
			msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewToolResultBlock(m.ToolCallID, m.Content, false)))
		case "assistant":
			var blocks []anthropic.ContentBlockParamUnion
			if m.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			for _, tc := range m.ToolCalls {
				var inputObj any
				if err := json.Unmarshal(tc.Arguments, &inputObj); err != nil || inputObj == nil {
					inputObj = map[string]any{}
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, inputObj, tc.Name))
			}
			if len(blocks) > 0 {
				msgs = append(msgs, anthropic.NewAssistantMessage(blocks...))
			}
		}
	}

	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(req.Model),
		MaxTokens: maxTokens,
		Messages:  msgs,
	}
	if req.System != "" {
		sysBlock := anthropic.TextBlockParam{Text: req.System}
		if req.EnableCache {
			sysBlock.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		params.System = []anthropic.TextBlockParam{sysBlock}
	}
	if req.Temperature != nil {
		params.Temperature = anthropic.Float(*req.Temperature)
	}
	if len(req.Tools) > 0 {
		tools := make([]anthropic.ToolUnionParam, 0, len(req.Tools))
		for _, t := range req.Tools {
			props, _ := t.Parameters["properties"]
			var reqFields []string
			if rf, ok := t.Parameters["required"].([]string); ok {
				reqFields = rf
			} else if rfa, ok := t.Parameters["required"].([]any); ok {
				for _, item := range rfa {
					if s, ok := item.(string); ok {
						reqFields = append(reqFields, s)
					}
				}
			}
			toolParam := anthropic.ToolParam{
				Name:        t.Name,
				Description: anthropic.String(t.Description),
				InputSchema: anthropic.ToolInputSchemaParam{
					Properties: props,
					Required:   reqFields,
				},
			}
			tools = append(tools, anthropic.ToolUnionParam{OfTool: &toolParam})
		}
		if req.EnableCache && len(tools) > 0 && tools[len(tools)-1].OfTool != nil {
			tools[len(tools)-1].OfTool.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		params.Tools = tools
	}

	if onStream != nil {
		stream := p.client.Messages.NewStreaming(ctx, params)
		defer stream.Close()

		var acc anthropic.Message
		for stream.Next() {
			ev := stream.Current()
			if err := acc.Accumulate(ev); err != nil {
				return nil, fmt.Errorf("anthropic accumulate: %w", err)
			}
			if deltaEv, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent); ok {
				switch d := deltaEv.Delta.AsAny().(type) {
				case anthropic.TextDelta:
					if d.Text != "" {
						onStream(StreamEvent{TextDelta: d.Text})
					}
				case anthropic.ThinkingDelta:
					if d.Thinking != "" {
						onStream(StreamEvent{ReasoningDelta: d.Thinking})
					}
				}
			}
		}
		if err := stream.Err(); err != nil {
			return nil, fmt.Errorf("anthropic stream: %w", err)
		}
		onStream(StreamEvent{Done: true})
		return extractAnthropicResponse(&acc), nil
	}

	resp, err := p.client.Messages.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("anthropic generate: %w", err)
	}
	return extractAnthropicResponse(resp), nil
}

func extractAnthropicResponse(msg *anthropic.Message) *Response {
	out := &Response{
		Model:            string(msg.Model),
		PromptTokens:     msg.Usage.InputTokens,
		CompletionTokens: msg.Usage.OutputTokens,
	}
	for _, block := range msg.Content {
		switch b := block.AsAny().(type) {
		case anthropic.TextBlock:
			out.Text += b.Text
		case anthropic.ThinkingBlock:
			out.Reasoning += b.Thinking
		case anthropic.ToolUseBlock:
			args := b.Input
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        b.ID,
				Name:      b.Name,
				Arguments: args,
			})
		}
	}
	return out
}

func (p *AnthropicProvider) Embed(_ context.Context, _ string, _ []string) ([][]float32, error) {
	return nil, fmt.Errorf("anthropic does not provide a native embeddings endpoint; configure OpenAI, Gemini, or Ollama for embeddings")
}

func (p *AnthropicProvider) Test(ctx context.Context, model string) error {
	_, err := p.Generate(ctx, Request{
		Model:     model,
		Messages:  []Message{{Role: "user", Content: "Reply with OK"}},
		MaxTokens: 16,
	}, nil)
	return err
}
