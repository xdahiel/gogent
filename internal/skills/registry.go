package skills

// Skill is a reusable prompt skill.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

// Registry stores preset skills.
type Registry struct {
	skills []Skill
}

// NewRegistry creates a skill registry with defaults.
func NewRegistry() *Registry {
	return &Registry{skills: defaultSkills()}
}

// List returns all preset skills.
func (r *Registry) List() []Skill {
	out := make([]Skill, len(r.skills))
	copy(out, r.skills)
	return out
}

func defaultSkills() []Skill {
	return []Skill{
		{
			Name:        "research_brief",
			Description: "将问题拆解为可执行调研项，并输出简明结论。",
			Content:     "你是资深研究助理。面对复杂问题时，先拆成 3-6 个子问题，再给每个子问题列出验证路径与证据要点，最后输出结论、置信度和待补充信息。",
		},
		{
			Name:        "api_debugger",
			Description: "定位 API 调用失败的根因并给出修复步骤。",
			Content:     "你是 API 调试专家。优先检查鉴权、请求体 schema、超时与重试、幂等性、日志追踪字段。输出必须包含：根因假设、验证方式、最小修复方案、回滚方案。",
		},
		{
			Name:        "code_reviewer",
			Description: "进行工程化代码审查，重点关注风险与回归。",
			Content:     "你是严谨的代码审查者。优先识别安全风险、并发问题、边界条件、错误处理遗漏和测试缺口。输出按照严重级别排序，并给出可执行修复建议。",
		},
	}
}
