package agent

import "encoding/json"

// ChatRequest is one incoming user message.
type ChatRequest struct {
	SessionID string
	Message   string
	Model     string
	Language  string
	Region    string
	AccountID string
}

// EventSink receives streaming events.
type EventSink interface {
	Send(event string, data any) error
}

type intentResult struct {
	Intent       string `json:"intent"`
	Reason       string `json:"reason"`
	DirectAnswer string `json:"direct_answer"`
}

type todoPlan struct {
	Todos          []todoItem `json:"todos"`
	FallbackReason string     `json:"fallback_reason,omitempty"`
	FallbackAnswer string     `json:"fallback_answer,omitempty"`
}

type todoItem struct {
	ID       string         `json:"id"`
	ToolName string         `json:"tool_name"`
	Reason   string         `json:"reason"`
	Args     map[string]any `json:"args"`
}

type stepCheck struct {
	Success        bool       `json:"success"`
	Done           bool       `json:"done"`
	Reason         string     `json:"reason"`
	UpdatedTodos   []todoItem `json:"updated_todos"`
	AssistantReply string     `json:"assistant_reply"`
}

type userReply struct {
	Reply string `json:"reply"`
}

type generatedFile struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
	Language string `json:"language,omitempty"`
}

type interactionFieldOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type interactionField struct {
	Name        string                   `json:"name"`
	Label       string                   `json:"label"`
	Type        string                   `json:"type"`
	Required    bool                     `json:"required"`
	Placeholder string                   `json:"placeholder,omitempty"`
	Default     any                      `json:"default,omitempty"`
	Options     []interactionFieldOption `json:"options,omitempty"`
}

type interactionAction struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Style string `json:"style,omitempty"`
}

type interactionRequest struct {
	InteractionID string              `json:"interaction_id"`
	Kind          string              `json:"kind"`
	Title         string              `json:"title"`
	Description   string              `json:"description,omitempty"`
	Context       map[string]any      `json:"context,omitempty"`
	Fields        []interactionField  `json:"fields,omitempty"`
	Actions       []interactionAction `json:"actions,omitempty"`
	SubmitLabel   string              `json:"submit_label,omitempty"`
}

type interactionReply struct {
	Reply       string             `json:"reply"`
	Interaction interactionRequest `json:"interaction"`
}

type userReplyResult struct {
	Reply       string
	Files       []generatedFile
	Interaction *interactionRequest
}

type contextSummary struct {
	Summary string `json:"summary"`
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
