package tools

import (
	"context"
	"fmt"
	"sort"

	"github.com/cloudwego/eino/schema"
)

// Handler executes a tool call.
type Handler func(ctx context.Context, args map[string]any) (string, error)

// Tool describes one available tool.
type Tool struct {
	Info    *schema.ToolInfo
	Handler Handler
}

// Registry holds tool definitions.
type Registry struct {
	items map[string]Tool
}

// NewRegistry creates a tool registry.
func NewRegistry(tools []Tool) *Registry {
	m := make(map[string]Tool, len(tools))
	for _, t := range tools {
		if t.Info == nil || t.Info.Name == "" || t.Handler == nil {
			continue
		}
		m[t.Info.Name] = t
	}
	return &Registry{items: m}
}

// List returns all tools sorted by name.
func (r *Registry) List() []Tool {
	keys := make([]string, 0, len(r.items))
	for k := range r.items {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]Tool, 0, len(keys))
	for _, k := range keys {
		out = append(out, r.items[k])
	}
	return out
}

// ListInfos returns all tool infos sorted by name.
func (r *Registry) ListInfos() []*schema.ToolInfo {
	items := r.List()
	infos := make([]*schema.ToolInfo, 0, len(items))
	for _, t := range items {
		infos = append(infos, t.Info)
	}
	return infos
}

// Execute executes a named tool.
func (r *Registry) Execute(ctx context.Context, name string, args map[string]any) (string, error) {
	item, ok := r.items[name]
	if !ok {
		return "", fmt.Errorf("unknown tool: %s", name)
	}
	return item.Handler(ctx, args)
}

// Exists checks tool name existence.
func (r *Registry) Exists(name string) bool {
	_, ok := r.items[name]
	return ok
}
