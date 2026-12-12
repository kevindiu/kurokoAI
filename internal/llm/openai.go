package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"
)

// OpenAIProvider supports OpenAI and any OpenAI-compatible API (OpenRouter, Ollama, DeepSeek, vLLM, etc.).
type OpenAIProvider struct {
	id     string
	client openai.Client
}

func NewOpenAIProvider(id, apiKey, baseURL string) *OpenAIProvider {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
	}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &OpenAIProvider{
		id:     id,
		client: openai.NewClient(opts...),
	}
}

func (p *OpenAIProvider) ID() string { return p.id }

func (p *OpenAIProvider) Generate(ctx context.Context, req Request, onStream func(StreamEvent)) (*Response, error) {
	msgs := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, openai.SystemMessage(req.System))
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			msgs = append(msgs, openai.SystemMessage(m.Content))
		case "user":
			if len(m.Attachments) > 0 {
				parts := make([]openai.ChatCompletionContentPartUnionParam, 0, len(m.Attachments)+1)
				if m.Content != "" {
					parts = append(parts, openai.TextContentPart(m.Content))
				}
				for _, att := range m.Attachments {
					b64 := base64.StdEncoding.EncodeToString(att.Data)
					dataURI := fmt.Sprintf("data:%s;base64,%s", att.MimeType, b64)
					if strings.HasPrefix(att.MimeType, "image/") {
						parts = append(parts, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{
							URL: dataURI,
						}))
					} else if att.MimeType == "application/pdf" {
						parts = append(parts, openai.FileContentPart(openai.ChatCompletionContentPartFileFileParam{
							Filename: param.NewOpt(att.Filename),
							FileData: param.NewOpt(dataURI),
						}))
					}
				}
				msgs = append(msgs, openai.UserMessage(parts))
			} else {
				msgs = append(msgs, openai.UserMessage(m.Content))
			}
		case "tool":
			msgs = append(msgs, openai.ToolMessage(m.Content, m.ToolCallID))
		case "assistant":
			if len(m.ToolCalls) > 0 {
				var asst openai.ChatCompletionAssistantMessageParam
				if m.Content != "" {
					asst.Content.OfString = param.NewOpt(m.Content)
				}
				for _, tc := range m.ToolCalls {
					asst.ToolCalls = append(asst.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
						OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
							ID: tc.ID,
							Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
								Name:      tc.Name,
								Arguments: string(tc.Arguments),
							},
						},
					})
				}
				msgs = append(msgs, openai.ChatCompletionMessageParamUnion{OfAssistant: &asst})
			} else {
				msgs = append(msgs, openai.AssistantMessage(m.Content))
			}
		}
	}

	params := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(req.Model),
		Messages: msgs,
	}
	if req.MaxTokens > 0 {
		params.MaxCompletionTokens = param.NewOpt(int64(req.MaxTokens))
	}
	if req.Temperature != nil {
		params.Temperature = param.NewOpt(*req.Temperature)
	}
	if req.JSONMode {
		jsonObj := shared.NewResponseFormatJSONObjectParam()
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONObject: &jsonObj,
		}
	}
	if len(req.Tools) > 0 {
		tools := make([]openai.ChatCompletionToolUnionParam, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
				Name:        t.Name,
				Description: param.NewOpt(t.Description),
				Parameters:  shared.FunctionParameters(t.Parameters),
			}))
		}
		params.Tools = tools
	}

	if onStream != nil {
		stream := p.client.Chat.Completions.NewStreaming(ctx, params)
		defer stream.Close()

		var acc openai.ChatCompletionAccumulator
		for stream.Next() {
			chunk := stream.Current()
			acc.AddChunk(chunk)
			if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
				onStream(StreamEvent{TextDelta: chunk.Choices[0].Delta.Content})
			}
		}
		if err := stream.Err(); err != nil {
			return nil, fmt.Errorf("openai stream (%s): %w", p.id, err)
		}
		onStream(StreamEvent{Done: true})
		return extractOpenAIResponse(&acc.ChatCompletion), nil
	}

	resp, err := p.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("openai generate (%s): %w", p.id, err)
	}
	return extractOpenAIResponse(resp), nil
}

func extractOpenAIResponse(resp *openai.ChatCompletion) *Response {
	out := &Response{
		Model:            resp.Model,
		PromptTokens:     resp.Usage.PromptTokens,
		CompletionTokens: resp.Usage.CompletionTokens,
	}
	if len(resp.Choices) == 0 {
		return out
	}
	msg := resp.Choices[0].Message
	out.Text = msg.Content
	for _, tc := range msg.ToolCalls {
		args := json.RawMessage(tc.Function.Arguments)
		if !json.Valid(args) {
			args = json.RawMessage(`{}`)
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: args,
		})
	}
	return out
}

func (p *OpenAIProvider) Embed(ctx context.Context, model string, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	resp, err := p.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model: openai.EmbeddingModel(model),
		Input: openai.EmbeddingNewParamsInputUnion{
			OfArrayOfStrings: texts,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("openai embed (%s): %w", p.id, err)
	}
	out := make([][]float32, len(resp.Data))
	for i, d := range resp.Data {
		vec := make([]float32, len(d.Embedding))
		for j, f := range d.Embedding {
			vec[j] = float32(f)
		}
		out[i] = vec
	}
	return out, nil
}

func (p *OpenAIProvider) Test(ctx context.Context, model string) error {
	_, err := p.Generate(ctx, Request{
		Model:     model,
		Messages:  []Message{{Role: "user", Content: "Reply with OK"}},
		MaxTokens: 16,
	}, nil)
	return err
}
