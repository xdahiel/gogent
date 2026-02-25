package agent

import "encoding/json"

// ChatRequest is one incoming user message.
type ChatRequest struct {
	SessionID string
	Message   string
	Model     string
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
	Todos []todoItem `json:"todos"`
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

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
