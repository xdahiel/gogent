package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// Config defines OpenAI-compatible chat model config.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

// ChatModel is a simple OpenAI-compatible implementation of Eino ToolCallingChatModel.
type ChatModel struct {
	client *http.Client
	cfg    Config
	tools  []*schema.ToolInfo
}

var _ model.ToolCallingChatModel = (*ChatModel)(nil)

// NewChatModel creates a chat model.
func NewChatModel(cfg Config) *ChatModel {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return &ChatModel{
		client: &http.Client{Timeout: timeout},
		cfg:    cfg,
		tools:  nil,
	}
}

// WithTools returns a copied model with bound tools.
func (m *ChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	cp := *m
	cp.tools = cloneTools(tools)
	return &cp, nil
}

// Generate executes one non-streaming completion request.
func (m *ChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	common := model.GetCommonOptions(nil, opts...)
	reqBody, err := m.buildRequest(input, common, false)
	if err != nil {
		return nil, err
	}

	resp, err := m.doChatCompletion(ctx, reqBody)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("chat completion failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed chatCompletionResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode completion response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("empty completion choices")
	}

	choice := parsed.Choices[0]
	msg := toSchemaMessage(choice.Message)
	msg.ResponseMeta = &schema.ResponseMeta{FinishReason: choice.FinishReason}
	if parsed.Usage != nil {
		msg.ResponseMeta.Usage = &schema.TokenUsage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
			TotalTokens:      parsed.Usage.TotalTokens,
		}
	}
	return msg, nil
}

// Stream executes one streaming completion request.
func (m *ChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	common := model.GetCommonOptions(nil, opts...)
	reqBody, err := m.buildRequest(input, common, true)
	if err != nil {
		return nil, err
	}

	resp, err := m.doChatCompletion(ctx, reqBody)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("chat stream failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	sr, sw := schema.Pipe[*schema.Message](32)
	go func() {
		defer resp.Body.Close()
		defer sw.Close()

		if err := parseSSEStream(resp.Body, func(chunk chatCompletionStreamChunk) bool {
			for _, choice := range chunk.Choices {
				if len(choice.Delta.Content) > 0 {
					sw.Send(&schema.Message{Role: schema.Assistant, Content: choice.Delta.Content}, nil)
				}
			}
			return false
		}); err != nil {
			sw.Send(nil, err)
		}
	}()

	return sr, nil
}

func (m *ChatModel) buildRequest(input []*schema.Message, common *model.Options, stream bool) (*chatCompletionRequest, error) {
	if strings.TrimSpace(m.cfg.BaseURL) == "" {
		return nil, errors.New("base url is required")
	}

	name := m.cfg.Model
	if common != nil && common.Model != nil && strings.TrimSpace(*common.Model) != "" {
		name = *common.Model
	}
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("model is required")
	}

	msgs := make([]openAIMessage, 0, len(input))
	for _, in := range input {
		if in == nil {
			continue
		}
		msgs = append(msgs, toOpenAIMessage(in))
	}

	req := &chatCompletionRequest{
		Model:    name,
		Messages: msgs,
		Stream:   stream,
	}
	if common != nil {
		if common.Temperature != nil {
			req.Temperature = common.Temperature
		}
		if common.MaxTokens != nil {
			req.MaxTokens = common.MaxTokens
		}
		if common.TopP != nil {
			req.TopP = common.TopP
		}
		if len(common.Stop) > 0 {
			req.Stop = common.Stop
		}
	}

	tools := cloneTools(m.tools)
	if common != nil && len(common.Tools) > 0 {
		tools = cloneTools(common.Tools)
	}
	if len(tools) > 0 {
		req.Tools = make([]openAITool, 0, len(tools))
		for _, t := range tools {
			req.Tools = append(req.Tools, toOpenAITool(t))
		}
		if common != nil && common.ToolChoice != nil {
			req.ToolChoice = toOpenAIToolChoice(*common.ToolChoice)
		}
	}

	return req, nil
}

func (m *ChatModel) doChatCompletion(ctx context.Context, reqBody *chatCompletionRequest) (*http.Response, error) {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSuffix(m.cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+m.cfg.APIKey)
	}
	return m.client.Do(req)
}

func parseSSEStream(body io.Reader, handleChunk func(chunk chatCompletionStreamChunk) bool) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	dataLines := make([]string, 0, 4)
	flush := func() (bool, error) {
		if len(dataLines) == 0 {
			return false, nil
		}
		data := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		data = strings.TrimSpace(data)
		if data == "" {
			return false, nil
		}
		if data == "[DONE]" {
			return true, nil
		}
		var chunk chatCompletionStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return false, fmt.Errorf("invalid sse chunk: %w", err)
		}
		if handleChunk(chunk) {
			return true, nil
		}
		return false, nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			done, err := flush()
			if err != nil {
				return err
			}
			if done {
				return nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	_, err := flush()
	return err
}

func toOpenAIMessage(in *schema.Message) openAIMessage {
	msg := openAIMessage{
		Role:    string(in.Role),
		Content: in.Content,
	}
	if in.Name != "" {
		msg.Name = in.Name
	}
	if in.Role == schema.Tool {
		msg.ToolCallID = in.ToolCallID
	}
	if len(in.ToolCalls) > 0 {
		msg.ToolCalls = make([]openAIToolCall, 0, len(in.ToolCalls))
		for _, call := range in.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, openAIToolCall{
				ID:   call.ID,
				Type: call.Type,
				Function: openAIFunctionCall{
					Name:      call.Function.Name,
					Arguments: call.Function.Arguments,
				},
			})
		}
	}
	if msg.Role == "" {
		msg.Role = "user"
	}
	return msg
}

func toSchemaMessage(in openAIMessage) *schema.Message {
	msg := &schema.Message{
		Role:    schema.RoleType(in.Role),
		Content: in.Content,
	}
	if msg.Role == "" {
		msg.Role = schema.Assistant
	}
	if len(in.ToolCalls) > 0 {
		msg.ToolCalls = make([]schema.ToolCall, 0, len(in.ToolCalls))
		for _, call := range in.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
				ID:   call.ID,
				Type: call.Type,
				Function: schema.FunctionCall{
					Name:      call.Function.Name,
					Arguments: call.Function.Arguments,
				},
			})
		}
	}
	return msg
}

func toOpenAITool(info *schema.ToolInfo) openAITool {
	fn := openAIToolFunction{
		Name:        info.Name,
		Description: info.Desc,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
	if info.ParamsOneOf != nil {
		if js, err := info.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
			fn.Parameters = js
		}
	}
	return openAITool{Type: "function", Function: fn}
}

func toOpenAIToolChoice(choice schema.ToolChoice) any {
	switch choice {
	case schema.ToolChoiceForbidden:
		return "none"
	case schema.ToolChoiceForced:
		return "required"
	default:
		return "auto"
	}
}

func cloneTools(in []*schema.ToolInfo) []*schema.ToolInfo {
	if len(in) == 0 {
		return nil
	}
	out := make([]*schema.ToolInfo, 0, len(in))
	for _, t := range in {
		if t == nil {
			continue
		}
		cp := *t
		out = append(out, &cp)
	}
	return out
}

type chatCompletionRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Stream      bool            `json:"stream,omitempty"`
	Temperature *float32        `json:"temperature,omitempty"`
	MaxTokens   *int            `json:"max_tokens,omitempty"`
	TopP        *float32        `json:"top_p,omitempty"`
	Stop        []string        `json:"stop,omitempty"`
	Tools       []openAITool    `json:"tools,omitempty"`
	ToolChoice  any             `json:"tool_choice,omitempty"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Index        int           `json:"index"`
		Message      openAIMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage,omitempty"`
}

type chatCompletionStreamChunk struct {
	Choices []struct {
		Index        int           `json:"index"`
		Delta        openAIMessage `json:"delta"`
		FinishReason string        `json:"finish_reason"`
	} `json:"choices"`
}

type openAIMessage struct {
	Role       string           `json:"role,omitempty"`
	Content    string           `json:"content,omitempty"`
	Name       string           `json:"name,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAITool struct {
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

type openAIToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
