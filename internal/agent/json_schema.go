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
			"interaction": interactionRequestSchema(),
		},
		"required": []string{"reply"},
		"additionalProperties": map[string]any{
			"type": "string",
		},
	}
}

func interactionOptionSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"label": map[string]any{"type": "string"},
			"value": map[string]any{"type": "string"},
		},
		"required":             []string{"label", "value"},
		"additionalProperties": false,
	}
}

func interactionFieldSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":  map[string]any{"type": "string"},
			"label": map[string]any{"type": "string"},
			"type": map[string]any{
				"type": "string",
				"enum": []string{"text", "textarea", "select", "checkbox"},
			},
			"required":    map[string]any{"type": "boolean"},
			"placeholder": map[string]any{"type": "string"},
			"default": map[string]any{
				"oneOf": []map[string]any{
					{"type": "string"},
					{"type": "boolean"},
				},
			},
			"options": map[string]any{
				"type":  "array",
				"items": interactionOptionSchema(),
			},
		},
		"required":             []string{"name", "label", "type", "required"},
		"additionalProperties": false,
	}
}

func interactionActionSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"label": map[string]any{"type": "string"},
			"value": map[string]any{"type": "string"},
			"style": map[string]any{
				"type": "string",
				"enum": []string{"primary", "secondary"},
			},
		},
		"required":             []string{"label", "value", "style"},
		"additionalProperties": false,
	}
}

func interactionRequestSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"interaction_id": map[string]any{"type": "string"},
			"kind":           map[string]any{"type": "string"},
			"title":          map[string]any{"type": "string"},
			"description":    map[string]any{"type": "string"},
			"context": map[string]any{
				"type":                 "object",
				"additionalProperties": true,
			},
			"fields": map[string]any{
				"type":  "array",
				"items": interactionFieldSchema(),
			},
			"actions": map[string]any{
				"type":  "array",
				"items": interactionActionSchema(),
			},
			"submit_label": map[string]any{"type": "string"},
		},
		"required":             []string{"interaction_id", "kind", "title", "description", "context", "fields", "actions", "submit_label"},
		"additionalProperties": false,
	}
}

func interactionReplySchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"reply":       map[string]any{"type": "string"},
			"interaction": interactionRequestSchema(),
		},
		"required":             []string{"reply", "interaction"},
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
