package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/genai"
)

// GeminiProvider wraps Google's official unified google.golang.org/genai SDK.
type GeminiProvider struct {
	id     string
	apiKey string
}

func NewGeminiProvider(id, apiKey string) *GeminiProvider {
	return &GeminiProvider{
		id:     id,
		apiKey: apiKey,
	}
}

func (p *GeminiProvider) ID() string { return p.id }

func (p *GeminiProvider) newClient(ctx context.Context) (*genai.Client, error) {
	return genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  p.apiKey,
		Backend: genai.BackendGeminiAPI,
	})
}

func (p *GeminiProvider) Generate(ctx context.Context, req Request, onStream func(StreamEvent)) (*Response, error) {
	client, err := p.newClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("gemini client: %w", err)
	}

	contents := make([]*genai.Content, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			if len(m.Attachments) > 0 {
				parts := make([]*genai.Part, 0, len(m.Attachments)+1)
				for _, att := range m.Attachments {
					if strings.HasPrefix(att.MimeType, "image/") || att.MimeType == "application/pdf" {
						parts = append(parts, genai.NewPartFromBytes(att.Data, att.MimeType))
					}
				}
				if m.Content != "" {
					parts = append(parts, genai.NewPartFromText(m.Content))
				}
				contents = append(contents, &genai.Content{Role: genai.RoleUser, Parts: parts})
			} else {
				contents = append(contents, genai.NewContentFromText(m.Content, genai.RoleUser))
			}
		case "assistant":
			var parts []*genai.Part
			if m.Content != "" {
				parts = append(parts, genai.NewPartFromText(m.Content))
			}
			for _, tc := range m.ToolCalls {
				var args map[string]any
				_ = json.Unmarshal(tc.Arguments, &args)
				if args == nil {
					args = map[string]any{}
				}
				parts = append(parts, genai.NewPartFromFunctionCall(tc.Name, args))
			}
			if len(parts) > 0 {
				contents = append(contents, &genai.Content{Role: genai.RoleModel, Parts: parts})
			}
		case "tool":
			name := m.ToolName
			if name == "" {
				name = "tool"
			}
			respPayload := map[string]any{"result": m.Content}
			var parsed map[string]any
			if json.Unmarshal([]byte(m.Content), &parsed) == nil && parsed != nil {
				respPayload = parsed
			}
			contents = append(contents, &genai.Content{
				Role: genai.RoleUser,
				Parts: []*genai.Part{
					genai.NewPartFromFunctionResponse(name, respPayload),
				},
			})
		}
	}

	cfg := &genai.GenerateContentConfig{}
	if req.System != "" {
		cfg.SystemInstruction = genai.NewContentFromText(req.System, genai.RoleUser)
	}
	if req.MaxTokens > 0 {
		cfg.MaxOutputTokens = int32(req.MaxTokens)
	}
	if req.Temperature != nil {
		t := float32(*req.Temperature)
		cfg.Temperature = &t
	}
	if req.JSONMode {
		cfg.ResponseMIMEType = "application/json"
	}
	if len(req.Tools) > 0 {
		decls := make([]*genai.FunctionDeclaration, 0, len(req.Tools))
		for _, t := range req.Tools {
			decls = append(decls, &genai.FunctionDeclaration{
				Name:                 t.Name,
				Description:          t.Description,
				ParametersJsonSchema: t.Parameters,
			})
		}
		cfg.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
	}

	out := &Response{Model: req.Model}
	var textBuf strings.Builder

	if onStream != nil {
		for resp, err := range client.Models.GenerateContentStream(ctx, req.Model, contents, cfg) {
			if err != nil {
				return nil, fmt.Errorf("gemini stream: %w", err)
			}
			appendGeminiChunk(resp, &textBuf, out, onStream)
		}
		onStream(StreamEvent{Done: true})
		out.Text = textBuf.String()
		return out, nil
	}

	resp, err := client.Models.GenerateContent(ctx, req.Model, contents, cfg)
	if err != nil {
		return nil, fmt.Errorf("gemini generate: %w", err)
	}
	appendGeminiChunk(resp, &textBuf, out, nil)
	out.Text = textBuf.String()
	return out, nil
}

func appendGeminiChunk(resp *genai.GenerateContentResponse, textBuf *strings.Builder, out *Response, onStream func(StreamEvent)) {
	if resp == nil {
		return
	}
	if resp.UsageMetadata != nil {
		out.PromptTokens = int64(resp.UsageMetadata.PromptTokenCount)
		out.CompletionTokens = int64(resp.UsageMetadata.CandidatesTokenCount)
	}
	for _, cand := range resp.Candidates {
		if cand == nil || cand.Content == nil {
			continue
		}
		for _, part := range cand.Content.Parts {
			if part == nil {
				continue
			}
			if part.Text != "" {
				textBuf.WriteString(part.Text)
				if onStream != nil {
					onStream(StreamEvent{TextDelta: part.Text})
				}
			}
			if part.FunctionCall != nil {
				argsBytes, _ := json.Marshal(part.FunctionCall.Args)
				if len(argsBytes) == 0 {
					argsBytes = []byte(`{}`)
				}
				id := part.FunctionCall.ID
				if id == "" {
					id = "call_" + uuid.New().String()[:8]
				}
				out.ToolCalls = append(out.ToolCalls, ToolCall{
					ID:        id,
					Name:      part.FunctionCall.Name,
					Arguments: argsBytes,
				})
			}
		}
	}
}

func (p *GeminiProvider) Embed(ctx context.Context, model string, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	client, err := p.newClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("gemini client: %w", err)
	}
	contents := make([]*genai.Content, len(texts))
	for i, t := range texts {
		contents[i] = genai.NewContentFromText(t, genai.RoleUser)
	}
	resp, err := client.Models.EmbedContent(ctx, model, contents, nil)
	if err != nil {
		return nil, fmt.Errorf("gemini embed: %w", err)
	}
	out := make([][]float32, len(resp.Embeddings))
	for i, e := range resp.Embeddings {
		if e != nil {
			out[i] = e.Values
		}
	}
	return out, nil
}

func (p *GeminiProvider) Test(ctx context.Context, model string) error {
	_, err := p.Generate(ctx, Request{
		Model:     model,
		Messages:  []Message{{Role: "user", Content: "Reply with OK"}},
		MaxTokens: 16,
	}, nil)
	return err
}
