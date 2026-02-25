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

// Config defines OpenAI-compatible model config.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

// ChatModel implements Eino ToolCallingChatModel with OpenAI Responses API.
type ChatModel struct {
	client *http.Client
	cfg    Config
	tools  []*schema.ToolInfo
}

var _ model.ToolCallingChatModel = (*ChatModel)(nil)

// NewChatModel creates a model client.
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

type implOptions struct {
	ResponseFormat any
}

// WithResponseFormatJSONSchema sets response_format as json_schema.
func WithResponseFormatJSONSchema(name string, schemaDef map[string]any, strict bool) model.Option {
	return model.WrapImplSpecificOptFn(func(opts *implOptions) {
		opts.ResponseFormat = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   name,
				"strict": strict,
				"schema": schemaDef,
			},
		}
	})
}

// WithResponseFormatJSONObject sets response_format as json_object.
func WithResponseFormatJSONObject() model.Option {
	return model.WrapImplSpecificOptFn(func(opts *implOptions) {
		opts.ResponseFormat = map[string]any{
			"type": "json_object",
		}
	})
}

// WithTools returns a copied model with bound tools.
func (m *ChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	cp := *m
	cp.tools = cloneTools(tools)
	return &cp, nil
}

// Generate executes one non-streaming request.
func (m *ChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	common := model.GetCommonOptions(nil, opts...)
	impl := model.GetImplSpecificOptions(&implOptions{}, opts...)
	reqBody, err := m.buildResponsesRequest(input, common, impl, false)
	if err != nil {
		return nil, err
	}

	resp, err := m.doResponses(ctx, reqBody)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("responses api failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed responsesAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode responses api response: %w", err)
	}

	msg := responsesToSchemaMessage(&parsed)
	if msg == nil {
		return nil, errors.New("empty responses api output")
	}
	return msg, nil
}

// Stream executes one streaming request.
func (m *ChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	common := model.GetCommonOptions(nil, opts...)
	impl := model.GetImplSpecificOptions(&implOptions{}, opts...)
	reqBody, err := m.buildResponsesRequest(input, common, impl, true)
	if err != nil {
		return nil, err
	}

	resp, err := m.doResponses(ctx, reqBody)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("responses stream failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	sr, sw := schema.Pipe[*schema.Message](32)
	go func() {
		defer resp.Body.Close()
		defer sw.Close()

		hadDelta := false
		err := parseSSEData(resp.Body, func(data string) (bool, error) {
			if data == "[DONE]" {
				return true, nil
			}

			var event map[string]any
			if err := json.Unmarshal([]byte(data), &event); err != nil {
				return false, fmt.Errorf("invalid responses stream event: %w", err)
			}

			eventType := getMapString(event, "type")
			if strings.Contains(eventType, "output_text.delta") {
				delta := getMapString(event, "delta")
				if strings.TrimSpace(delta) != "" {
					hadDelta = true
					sw.Send(&schema.Message{Role: schema.Assistant, Content: delta}, nil)
				}
				return false, nil
			}

			if eventType == "response.error" {
				msg := extractErrorMessage(event)
				if msg == "" {
					msg = "responses stream error"
				}
				return true, errors.New(msg)
			}

			if eventType == "response.completed" {
				if respObj, ok := event["response"].(map[string]any); ok {
					if usage := usageFromResponseMap(respObj); usage != nil {
						sw.Send(&schema.Message{
							Role: schema.Assistant,
							ResponseMeta: &schema.ResponseMeta{
								FinishReason: strings.TrimSpace(getMapString(respObj, "status")),
								Usage:        usage,
							},
						}, nil)
					}
					if !hadDelta {
						finalText := strings.TrimSpace(extractTextFromResponseMap(respObj))
						if finalText != "" {
							sw.Send(&schema.Message{Role: schema.Assistant, Content: finalText}, nil)
						}
					}
				}
				return true, nil
			}

			if !hadDelta {
				fallbackText := strings.TrimSpace(extractTextFromResponseMap(event))
				if fallbackText != "" {
					hadDelta = true
					sw.Send(&schema.Message{Role: schema.Assistant, Content: fallbackText}, nil)
				}
			}

			return false, nil
		})
		if err != nil {
			sw.Send(nil, err)
		}
	}()

	return sr, nil
}

func (m *ChatModel) buildResponsesRequest(input []*schema.Message, common *model.Options, impl *implOptions, stream bool) (*responsesAPIRequest, error) {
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

	inputItems := make([]responsesInputMessage, 0, len(input))
	for _, in := range input {
		if in == nil {
			continue
		}
		inputItems = append(inputItems, toResponsesInputMessage(in))
	}

	req := &responsesAPIRequest{
		Model:  name,
		Input:  inputItems,
		Stream: stream,
	}
	if common != nil {
		if common.Temperature != nil {
			req.Temperature = common.Temperature
		}
		if common.MaxTokens != nil {
			req.MaxOutputTokens = common.MaxTokens
		}
		if common.TopP != nil {
			req.TopP = common.TopP
		}
		if len(common.Stop) > 0 {
			req.Stop = common.Stop
		}
	}
	if impl != nil && impl.ResponseFormat != nil {
		converted := convertResponseFormatForResponses(impl.ResponseFormat)
		if converted != nil {
			req.Text = &responsesTextConfig{Format: converted}
		}
	}

	return req, nil
}

func (m *ChatModel) doResponses(ctx context.Context, reqBody *responsesAPIRequest) (*http.Response, error) {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSuffix(m.cfg.BaseURL, "/") + "/responses"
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

func parseSSEData(body io.Reader, onData func(data string) (done bool, err error)) error {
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
		return onData(data)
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

func toResponsesInputMessage(in *schema.Message) responsesInputMessage {
	role := "user"
	text := strings.TrimSpace(in.Content)

	switch in.Role {
	case schema.System:
		role = "system"
	case schema.User:
		role = "user"
	case schema.Assistant:
		role = "assistant"
	case schema.Tool:
		role = "user"
		prefix := "[tool result]"
		if in.ToolName != "" {
			prefix = "[tool result:" + in.ToolName + "]"
		}
		if text != "" {
			text = prefix + " " + text
		} else {
			text = prefix
		}
	default:
		role = "user"
	}

	return responsesInputMessage{
		Role: role,
		Content: []responsesInputContent{
			{Type: "input_text", Text: text},
		},
	}
}

func responsesToSchemaMessage(resp *responsesAPIResponse) *schema.Message {
	if resp == nil {
		return nil
	}
	text := strings.TrimSpace(resp.OutputText)
	if text == "" {
		text = strings.TrimSpace(extractTextFromResponseOutput(resp.Output))
	}
	if text == "" {
		return &schema.Message{Role: schema.Assistant, Content: ""}
	}

	msg := &schema.Message{
		Role:    schema.Assistant,
		Content: text,
		ResponseMeta: &schema.ResponseMeta{
			FinishReason: strings.TrimSpace(resp.Status),
		},
	}
	if resp.Usage != nil {
		msg.ResponseMeta.Usage = &schema.TokenUsage{
			PromptTokens:     resp.Usage.InputTokens,
			CompletionTokens: resp.Usage.OutputTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		}
	}
	return msg
}

func extractTextFromResponseOutput(output []responsesOutputItem) string {
	parts := make([]string, 0, 4)
	for _, item := range output {
		if item.Role != "assistant" && item.Role != "" {
			continue
		}
		for _, c := range item.Content {
			if c.Type == "output_text" || c.Type == "text" || c.Type == "message" {
				t := strings.TrimSpace(c.Text)
				if t != "" {
					parts = append(parts, t)
				}
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func extractTextFromResponseMap(m map[string]any) string {
	if m == nil {
		return ""
	}
	if outText, ok := m["output_text"].(string); ok && strings.TrimSpace(outText) != "" {
		return strings.TrimSpace(outText)
	}
	output, ok := m["output"].([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, 4)
	for _, itemAny := range output {
		item, ok := itemAny.(map[string]any)
		if !ok {
			continue
		}
		role := getMapString(item, "role")
		if role != "" && role != "assistant" {
			continue
		}
		contentArr, ok := item["content"].([]any)
		if !ok {
			continue
		}
		for _, cAny := range contentArr {
			c, ok := cAny.(map[string]any)
			if !ok {
				continue
			}
			ct := getMapString(c, "type")
			if ct != "output_text" && ct != "text" && ct != "message" {
				continue
			}
			text := getMapString(c, "text")
			if strings.TrimSpace(text) != "" {
				parts = append(parts, strings.TrimSpace(text))
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func usageFromResponseMap(m map[string]any) *schema.TokenUsage {
	if m == nil {
		return nil
	}
	usageMap, ok := m["usage"].(map[string]any)
	if !ok || usageMap == nil {
		return nil
	}
	input := mapAnyToInt(usageMap["input_tokens"])
	output := mapAnyToInt(usageMap["output_tokens"])
	total := mapAnyToInt(usageMap["total_tokens"])
	if input == 0 && output == 0 && total == 0 {
		return nil
	}
	return &schema.TokenUsage{
		PromptTokens:     input,
		CompletionTokens: output,
		TotalTokens:      total,
	}
}

func convertResponseFormatForResponses(in any) any {
	m, ok := in.(map[string]any)
	if !ok {
		return in
	}
	t, _ := m["type"].(string)
	switch t {
	case "json_object":
		return map[string]any{"type": "json_object"}
	case "json_schema":
		if js, ok := m["json_schema"].(map[string]any); ok {
			ret := map[string]any{"type": "json_schema"}
			for _, k := range []string{"name", "schema", "strict"} {
				if v, exists := js[k]; exists {
					ret[k] = v
				}
			}
			return ret
		}
	}
	return in
}

func extractErrorMessage(event map[string]any) string {
	if e, ok := event["error"].(map[string]any); ok {
		if msg, ok := e["message"].(string); ok {
			return strings.TrimSpace(msg)
		}
	}
	if msg, ok := event["message"].(string); ok {
		return strings.TrimSpace(msg)
	}
	return ""
}

func getMapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func mapAnyToInt(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		n, err := t.Int64()
		if err == nil {
			return int(n)
		}
	}
	return 0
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

type responsesAPIRequest struct {
	Model           string                  `json:"model"`
	Input           []responsesInputMessage `json:"input"`
	Stream          bool                    `json:"stream,omitempty"`
	Temperature     *float32                `json:"temperature,omitempty"`
	MaxOutputTokens *int                    `json:"max_output_tokens,omitempty"`
	TopP            *float32                `json:"top_p,omitempty"`
	Stop            []string                `json:"stop,omitempty"`
	Text            *responsesTextConfig    `json:"text,omitempty"`
}

type responsesTextConfig struct {
	Format any `json:"format,omitempty"`
}

type responsesInputMessage struct {
	Role    string                  `json:"role"`
	Content []responsesInputContent `json:"content"`
}

type responsesInputContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responsesAPIResponse struct {
	ID         string                `json:"id"`
	Status     string                `json:"status"`
	OutputText string                `json:"output_text"`
	Output     []responsesOutputItem `json:"output"`
	Usage      *responsesUsage       `json:"usage,omitempty"`
}

type responsesOutputItem struct {
	ID      string                   `json:"id"`
	Type    string                   `json:"type"`
	Role    string                   `json:"role"`
	Status  string                   `json:"status"`
	Content []responsesOutputContent `json:"content"`
}

type responsesOutputContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}
