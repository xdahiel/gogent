package agent

func todoItemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{
				"type": "string",
			},
			"tool_name": map[string]any{
				"type": "string",
			},
			"reason": map[string]any{
				"type": "string",
			},
			"args": map[string]any{
				"type":                 "object",
				"additionalProperties": true,
			},
		},
		"required":             []string{"id", "tool_name", "reason", "args"},
		"additionalProperties": false,
	}
}

func intentResultSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"intent": map[string]any{
				"type": "string",
				"enum": []string{"direct", "react"},
			},
			"reason": map[string]any{
				"type": "string",
			},
			"direct_answer": map[string]any{
				"type": "string",
			},
		},
		"required":             []string{"intent", "reason", "direct_answer"},
		"additionalProperties": false,
	}
}

func todoPlanSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"todos": map[string]any{
				"type":  "array",
				"items": todoItemSchema(),
			},
			"fallback_reason": map[string]any{
				"type": "string",
			},
			"fallback_answer": map[string]any{
				"type": "string",
			},
		},
		"required":             []string{"todos", "fallback_reason", "fallback_answer"},
		"additionalProperties": false,
	}
}

func stepCheckSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"success": map[string]any{
				"type": "boolean",
			},
			"done": map[string]any{
				"type": "boolean",
			},
			"reason": map[string]any{
				"type": "string",
			},
			"updated_todos": map[string]any{
				"type":  "array",
				"items": todoItemSchema(),
			},
			"assistant_reply": map[string]any{
				"type": "string",
			},
		},
		"required":             []string{"success", "done", "reason", "updated_todos", "assistant_reply"},
		"additionalProperties": false,
	}
}

func userReplySchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"reply": map[string]any{
				"type": "string",
			},
		},
		"required":             []string{"reply"},
		"additionalProperties": false,
	}
}

func contextSummarySchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": map[string]any{
				"type": "string",
			},
		},
		"required":             []string{"summary"},
		"additionalProperties": false,
	}
}
