package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"gogent/internal/config"
	openaimodel "gogent/internal/llm/openai"
	"gogent/internal/session"
	"gogent/internal/skills"
	"gogent/internal/tools"
)

// Service coordinates session, prompting, tool execution and model interaction.
type Service struct {
	cfg      config.Config
	model    model.ToolCallingChatModel
	sessions *session.Store
	tools    *tools.Registry
	skills   *skills.Registry
}

type usageStats struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	ModelCalls       int
}

func (u *usageStats) addFromMessage(msg *schema.Message) {
	if u == nil || msg == nil || msg.ResponseMeta == nil || msg.ResponseMeta.Usage == nil {
		return
	}
	usage := msg.ResponseMeta.Usage
	u.PromptTokens += usage.PromptTokens
	u.CompletionTokens += usage.CompletionTokens
	u.TotalTokens += usage.TotalTokens
	u.ModelCalls++
}

func (u *usageStats) toSessionUsage() session.Usage {
	if u == nil {
		return session.Usage{}
	}
	return session.Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
		ModelCalls:       u.ModelCalls,
	}
}

// NewService creates the agent service.
func NewService(cfg config.Config, m model.ToolCallingChatModel, sessions *session.Store, toolReg *tools.Registry, skillReg *skills.Registry) *Service {
	return &Service{
		cfg:      cfg,
		model:    m,
		sessions: sessions,
		tools:    toolReg,
		skills:   skillReg,
	}
}

// StreamChat processes a user message with SSE events.
func (s *Service) StreamChat(ctx context.Context, req ChatRequest, sink EventSink) error {
	if strings.TrimSpace(req.SessionID) == "" {
		return errors.New("session id is required")
	}
	if strings.TrimSpace(req.Message) == "" {
		return errors.New("message is required")
	}

	sess, ok := s.sessions.Get(req.SessionID)
	if !ok {
		return fmt.Errorf("session not found: %s", req.SessionID)
	}

	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		modelName = sess.Model
	}
	if modelName == "" {
		modelName = s.cfg.DefaultModel
	}

	s.sessions.SetModel(req.SessionID, modelName)
	s.sessions.AppendMessages(req.SessionID, schema.UserMessage(req.Message))
	usage := &usageStats{}

	if err := s.ensureContextBudget(ctx, req.SessionID, modelName, sink, usage); err != nil {
		return err
	}

	sess, _ = s.sessions.Get(req.SessionID)
	conversation := s.buildConversationMessages(sess)
	if ctxMsg := clientContextSystemMessage(req); ctxMsg != nil {
		conversation = append([]*schema.Message{ctxMsg}, conversation...)
	}
	bound, err := s.model.WithTools(s.tools.ListInfos())
	if err != nil {
		return err
	}

	intent, err := s.classifyIntent(ctx, bound, conversation, modelName, usage)
	if err != nil {
		return err
	}
	if err := sink.Send("intent", intent); err != nil {
		return err
	}

	if strings.EqualFold(intent.Intent, "direct") {
		if err := s.handleDirect(ctx, req.SessionID, modelName, conversation, bound, sink, usage); err != nil {
			return err
		}
		s.emitTokenUsage(req.SessionID, usage, sink)
		return nil
	}

	if err := s.handleReAct(ctx, req, modelName, conversation, bound, sink, usage); err != nil {
		return err
	}
	s.emitTokenUsage(req.SessionID, usage, sink)
	return nil
}

func (s *Service) emitTokenUsage(sessionID string, usage *usageStats, sink EventSink) {
	if sink == nil {
		return
	}
	turn := usage.toSessionUsage()
	snapshot := session.TurnUsage{
		TurnPromptTokens:        turn.PromptTokens,
		TurnCompletionTokens:    turn.CompletionTokens,
		TurnTotalTokens:         turn.TotalTokens,
		TurnModelCalls:          turn.ModelCalls,
		SessionPromptTokens:     turn.PromptTokens,
		SessionCompletionTokens: turn.CompletionTokens,
		SessionTotalTokens:      turn.TotalTokens,
		SessionModelCalls:       turn.ModelCalls,
	}
	if saved, ok := s.sessions.RecordTurnUsage(sessionID, turn); ok {
		snapshot = saved
	} else if total, ok := s.sessions.AddUsage(sessionID, turn); ok {
		snapshot.SessionPromptTokens = total.PromptTokens
		snapshot.SessionCompletionTokens = total.CompletionTokens
		snapshot.SessionTotalTokens = total.TotalTokens
		snapshot.SessionModelCalls = total.ModelCalls
	}

	_ = sink.Send("token_usage", map[string]any{
		// Backward-compatible fields (turn-level).
		"prompt_tokens":     snapshot.TurnPromptTokens,
		"completion_tokens": snapshot.TurnCompletionTokens,
		"total_tokens":      snapshot.TurnTotalTokens,
		"model_calls":       snapshot.TurnModelCalls,
		// Explicit turn fields.
		"turn_prompt_tokens":     snapshot.TurnPromptTokens,
		"turn_completion_tokens": snapshot.TurnCompletionTokens,
		"turn_total_tokens":      snapshot.TurnTotalTokens,
		"turn_model_calls":       snapshot.TurnModelCalls,
		// Session cumulative fields.
		"session_prompt_tokens":     snapshot.SessionPromptTokens,
		"session_completion_tokens": snapshot.SessionCompletionTokens,
		"session_total_tokens":      snapshot.SessionTotalTokens,
		"session_model_calls":       snapshot.SessionModelCalls,
	})
}

func (s *Service) handleDirect(
	ctx context.Context,
	sessionID, modelName string,
	conversation []*schema.Message,
	m model.ToolCallingChatModel,
	sink EventSink,
	usage *usageStats,
) error {
	msgs := append([]*schema.Message{
		schema.SystemMessage("直接回答用户问题。不要调用工具。"),
		schema.SystemMessage(userReplyJSONPrompt),
	}, cloneMessages(conversation)...)
	final, err := s.generateUserReplyJSON(ctx, m, msgs, modelName, sink, usage)
	if err != nil {
		return err
	}
	s.sessions.AppendMessages(sessionID, schema.AssistantMessage(final, nil))
	_ = sink.Send("final", map[string]any{"content": final})
	return nil
}

func (s *Service) handleReAct(
	ctx context.Context,
	req ChatRequest,
	modelName string,
	conversation []*schema.Message,
	m model.ToolCallingChatModel,
	sink EventSink,
	usage *usageStats,
) error {
	plan, err := s.makePlan(ctx, m, conversation, modelName, usage)
	if err != nil {
		return err
	}
	if len(plan.Todos) == 0 {
		assistantReply, err := s.buildNoToolFallbackReply(
			ctx, m, modelName, conversation, req.Message, plan.FallbackReason, plan.FallbackAnswer, nil, sink, usage,
		)
		if err != nil {
			return err
		}
		s.sessions.AppendMessages(req.SessionID, schema.AssistantMessage(assistantReply, nil))
		_ = sink.Send("final", map[string]any{"content": assistantReply})
		return nil
	}

	execLogs := make([]string, 0, 32)
	assistantReply := ""
	for round := 1; round <= s.cfg.MaxReactRounds; round++ {
		if err := sink.Send("plan", map[string]any{"round": round, "todos": plan.Todos}); err != nil {
			return err
		}

		replanned := false
		for idx, td := range plan.Todos {
			if strings.TrimSpace(td.ID) == "" {
				td.ID = fmt.Sprintf("r%d_t%d", round, idx+1)
			}
			if err := sink.Send("tool_start", map[string]any{
				"round":      round,
				"todo":       td,
				"todo_index": idx,
			}); err != nil {
				return err
			}

			start := time.Now()
			result, runErr := s.tools.Execute(ctx, td.ToolName, td.Args)
			if runErr != nil {
				result = "ERROR: " + runErr.Error()
			}
			costMs := time.Since(start).Milliseconds()

			execLine := fmt.Sprintf("round=%d todo=%s tool=%s args=%s result=%s", round, td.ID, td.ToolName, mustJSON(td.Args), result)
			execLogs = append(execLogs, execLine)
			s.sessions.AppendMessages(req.SessionID, schema.ToolMessage(result, td.ID, schema.WithToolName(td.ToolName)))

			if err := sink.Send("tool_result", map[string]any{
				"round":       round,
				"todo":        td,
				"duration_ms": costMs,
				"result":      result,
				"error":       errString(runErr),
			}); err != nil {
				return err
			}

			check, chkErr := s.checkStep(ctx, m, modelName, req.Message, td, result, plan.Todos, execLogs, usage)
			if chkErr != nil {
				return chkErr
			}
			if err := sink.Send("step_check", map[string]any{"round": round, "todo": td, "check": check}); err != nil {
				return err
			}

			if check.Done {
				assistantReply = strings.TrimSpace(check.AssistantReply)
				goto FINAL
			}

			if !check.Success {
				if len(check.UpdatedTodos) > 0 {
					plan.Todos = check.UpdatedTodos
					replanned = true
					break
				}

				replan, rErr := s.replan(ctx, m, modelName, req.Message, execLogs, usage)
				if rErr != nil {
					return rErr
				}
				plan = replan
				replanned = true
				break
			}
		}

		if replanned {
			if len(plan.Todos) == 0 {
				assistantReply, err = s.buildNoToolFallbackReply(
					ctx, m, modelName, conversation, req.Message, plan.FallbackReason, plan.FallbackAnswer, execLogs, sink, usage,
				)
				if err != nil {
					return err
				}
				goto FINAL
			}
			continue
		}

		// All todos succeeded but not done, ask for another plan.
		nextPlan, rErr := s.replan(ctx, m, modelName, req.Message, execLogs, usage)
		if rErr != nil {
			return rErr
		}
		if len(nextPlan.Todos) == 0 {
			assistantReply, err = s.buildNoToolFallbackReply(
				ctx, m, modelName, conversation, req.Message, nextPlan.FallbackReason, nextPlan.FallbackAnswer, execLogs, sink, usage,
			)
			if err != nil {
				return err
			}
			break
		}
		plan = nextPlan
	}

FINAL:
	if assistantReply == "" {
		finalMsgs := append(cloneMessages(conversation),
			schema.SystemMessage(finalAnswerPrompt),
			schema.SystemMessage(userReplyJSONPrompt),
			schema.UserMessage("用户目标："+req.Message+"\n\n执行日志：\n"+strings.Join(execLogs, "\n")),
		)
		answer, err := s.generateUserReplyJSON(ctx, m, finalMsgs, modelName, sink, usage)
		if err != nil {
			return err
		}
		assistantReply = answer
	}
	assistantReply = normalizeUserFacingAnswer(assistantReply)

	s.sessions.AppendMessages(req.SessionID, schema.AssistantMessage(assistantReply, nil))
	if err := sink.Send("final", map[string]any{"content": assistantReply}); err != nil {
		return err
	}
	return nil
}

func (s *Service) classifyIntent(
	ctx context.Context,
	m model.ToolCallingChatModel,
	conversation []*schema.Message,
	modelName string,
	usage *usageStats,
) (*intentResult, error) {
	msgs := append([]*schema.Message{schema.SystemMessage(intentPrompt)}, cloneMessages(conversation)...)
	intent := &intentResult{}
	raw, err := s.generateJSON(ctx, m, msgs, modelName, "intent_result", intentResultSchema(), intent, usage)
	if err != nil {
		return nil, fmt.Errorf("decode intent json: %w raw=%s", err, raw)
	}
	intent.Intent = strings.ToLower(strings.TrimSpace(intent.Intent))
	if intent.Intent == "" {
		intent.Intent = "react"
	}
	if intent.Intent != "direct" && intent.Intent != "react" {
		intent.Intent = "react"
	}
	return intent, nil
}

func (s *Service) makePlan(
	ctx context.Context,
	m model.ToolCallingChatModel,
	conversation []*schema.Message,
	modelName string,
	usage *usageStats,
) (*todoPlan, error) {
	msgs := append([]*schema.Message{schema.SystemMessage(planPrompt)}, cloneMessages(conversation)...)
	plan := &todoPlan{}
	raw, err := s.generateJSON(ctx, m, msgs, modelName, "todo_plan", todoPlanSchema(), plan, usage)
	if err != nil {
		return nil, fmt.Errorf("decode plan json: %w raw=%s", err, raw)
	}
	plan.Todos = filterValidTodos(plan.Todos, s.tools)
	return plan, nil
}

func (s *Service) checkStep(
	ctx context.Context,
	m model.ToolCallingChatModel,
	modelName, userGoal string,
	todo todoItem,
	toolResult string,
	currentTodos []todoItem,
	execLogs []string,
	usage *usageStats,
) (*stepCheck, error) {
	payload := map[string]any{
		"user_goal":     userGoal,
		"todo":          todo,
		"tool_result":   toolResult,
		"current_todos": currentTodos,
		"exec_logs":     execLogs,
	}
	msgs := []*schema.Message{
		schema.SystemMessage(baseSystemPrompt),
		schema.SystemMessage(s.catalogPrompt()),
		schema.SystemMessage(stepCheckPrompt),
		schema.UserMessage(mustJSON(payload)),
	}
	out := &stepCheck{}
	raw, err := s.generateJSON(ctx, m, msgs, modelName, "step_check", stepCheckSchema(), out, usage)
	if err != nil {
		return nil, fmt.Errorf("decode step check json: %w raw=%s", err, raw)
	}
	if len(out.UpdatedTodos) > 0 {
		out.UpdatedTodos = filterValidTodos(out.UpdatedTodos, s.tools)
	}
	return out, nil
}

func (s *Service) replan(
	ctx context.Context,
	m model.ToolCallingChatModel,
	modelName, userGoal string,
	execLogs []string,
	usage *usageStats,
) (*todoPlan, error) {
	payload := map[string]any{
		"user_goal": userGoal,
		"exec_logs": execLogs,
	}
	msgs := []*schema.Message{
		schema.SystemMessage(baseSystemPrompt),
		schema.SystemMessage(s.catalogPrompt()),
		schema.SystemMessage(replanPrompt),
		schema.UserMessage(mustJSON(payload)),
	}
	plan := &todoPlan{}
	raw, err := s.generateJSON(ctx, m, msgs, modelName, "todo_replan", todoPlanSchema(), plan, usage)
	if err != nil {
		return nil, fmt.Errorf("decode replan json: %w raw=%s", err, raw)
	}
	plan.Todos = filterValidTodos(plan.Todos, s.tools)
	return plan, nil
}

func (s *Service) buildNoToolFallbackReply(
	ctx context.Context,
	m model.ToolCallingChatModel,
	modelName string,
	conversation []*schema.Message,
	userGoal string,
	reason string,
	fallbackAnswer string,
	execLogs []string,
	sink EventSink,
	usage *usageStats,
) (string, error) {
	if direct := strings.TrimSpace(fallbackAnswer); direct != "" {
		if sink != nil {
			_ = sink.Send("no_tool_fallback", map[string]any{
				"reason":   strings.TrimSpace(reason),
				"mode":     "llm_direct_answer",
				"exec_log": len(execLogs),
			})
		}
		return normalizeUserFacingAnswer(direct), nil
	}

	if sink != nil {
		_ = sink.Send("no_tool_fallback", map[string]any{
			"reason":   strings.TrimSpace(reason),
			"mode":     "llm_generate_answer",
			"exec_log": len(execLogs),
		})
	}

	availableTools := make([]string, 0, len(s.tools.List()))
	for _, t := range s.tools.List() {
		availableTools = append(availableTools, t.Info.Name)
	}

	payload := map[string]any{
		"user_goal":         userGoal,
		"fallback_reason":   strings.TrimSpace(reason),
		"fallback_answer":   strings.TrimSpace(fallbackAnswer),
		"available_tools":   availableTools,
		"execution_summary": strings.Join(execLogs, "\n"),
	}

	msgs := append(cloneMessages(conversation),
		schema.SystemMessage(noToolFallbackPrompt),
		schema.SystemMessage(userReplyJSONPrompt),
		schema.UserMessage(mustJSON(payload)),
	)
	return s.generateUserReplyJSON(ctx, m, msgs, modelName, sink, usage)
}

func (s *Service) ensureContextBudget(ctx context.Context, sessionID, modelName string, sink EventSink, usage *usageStats) error {
	sess, ok := s.sessions.Get(sessionID)
	if !ok {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	window := s.cfg.ResolveContextWindow(modelName)
	before := estimateTokens(sess.Summary, sess.Messages)
	limit := int(float64(window) * s.cfg.ContextThreshold)
	if before <= limit {
		return nil
	}

	payload := map[string]any{
		"current_summary": sess.Summary,
		"history":         renderMessages(sess.Messages),
	}
	msgs := []*schema.Message{
		schema.SystemMessage(summaryPrompt),
		schema.UserMessage(mustJSON(payload)),
	}

	out := &contextSummary{}
	raw, err := s.generateJSON(ctx, s.model, msgs, modelName, "context_summary", contextSummarySchema(), out, usage)
	if err != nil {
		return fmt.Errorf("decode context summary json: %w raw=%s", err, raw)
	}
	text := strings.TrimSpace(out.Summary)
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	s.sessions.SetSummaryAndTrim(sessionID, text, s.cfg.KeepRecentMessages)
	afterSess, _ := s.sessions.Get(sessionID)
	after := estimateTokens(afterSess.Summary, afterSess.Messages)
	if sink != nil {
		_ = sink.Send("context_summary", map[string]any{
			"before_tokens": before,
			"after_tokens":  after,
			"window":        window,
		})
	}
	return nil
}

func (s *Service) generateUserReplyJSON(
	ctx context.Context,
	m model.ToolCallingChatModel,
	messages []*schema.Message,
	modelName string,
	sink EventSink,
	usage *usageStats,
) (string, error) {
	out := &userReply{}
	raw, err := s.generateJSON(ctx, m, messages, modelName, "user_reply", userReplySchema(), out, usage)
	if err != nil {
		return "", fmt.Errorf("decode user reply json: %w raw=%s", err, raw)
	}
	reply := normalizeUserFacingAnswer(out.Reply)
	if reply == "" {
		reply = normalizeUserFacingAnswer(raw)
	}
	if reply == "" {
		return "", errors.New("empty user reply")
	}
	if sink != nil {
		if err := sink.Send("token", map[string]any{"content": reply}); err != nil {
			return "", err
		}
	}
	return reply, nil
}

func (s *Service) generateJSON(
	ctx context.Context,
	m model.ToolCallingChatModel,
	messages []*schema.Message,
	modelName, schemaName string,
	schemaDef map[string]any,
	dest any,
	usage *usageStats,
) (string, error) {
	strictOpts := []model.Option{
		model.WithModel(modelName),
		model.WithToolChoice(schema.ToolChoiceForbidden),
		openaimodel.WithResponseFormatJSONSchema(schemaName, schemaDef, true),
	}
	looseOpts := []model.Option{
		model.WithModel(modelName),
		model.WithToolChoice(schema.ToolChoiceForbidden),
		openaimodel.WithResponseFormatJSONObject(),
	}

	msg, err := m.Generate(ctx, messages, strictOpts...)
	if err != nil {
		// Some OpenAI-compatible backends may not support json_schema.
		msg, err = m.Generate(ctx, messages, looseOpts...)
		if err != nil {
			return "", err
		}
	}
	if msg == nil {
		return "", errors.New("empty model response")
	}
	usage.addFromMessage(msg)
	raw := strings.TrimSpace(msg.Content)
	if err := decodeLooseJSON(raw, dest); err == nil {
		return raw, nil
	}

	// One repair attempt: force model to re-output valid JSON only.
	repairMsgs := append(cloneMessages(messages),
		schema.SystemMessage("你上一条输出不是合法 JSON。现在只输出符合 schema 的 JSON，不要输出其他文本。"),
		schema.UserMessage("schema="+mustJSON(schemaDef)+"\ninvalid_output="+raw),
	)
	repairMsg, repairErr := m.Generate(ctx, repairMsgs, strictOpts...)
	if repairErr != nil {
		repairMsg, repairErr = m.Generate(ctx, repairMsgs, looseOpts...)
		if repairErr != nil {
			return raw, repairErr
		}
	}
	if repairMsg == nil {
		return raw, errors.New("empty model response in repair")
	}
	usage.addFromMessage(repairMsg)
	repairRaw := strings.TrimSpace(repairMsg.Content)
	if err := decodeLooseJSON(repairRaw, dest); err != nil {
		return repairRaw, err
	}
	return repairRaw, nil
}

func (s *Service) buildConversationMessages(sess *session.Session) []*schema.Message {
	msgs := []*schema.Message{
		schema.SystemMessage(baseSystemPrompt),
		schema.SystemMessage(s.catalogPrompt()),
	}
	if strings.TrimSpace(sess.Summary) != "" {
		msgs = append(msgs, schema.SystemMessage("会话摘要（压缩上下文）：\n"+sess.Summary))
	}
	msgs = append(msgs, cloneMessages(sess.Messages)...)
	return msgs
}

func clientContextSystemMessage(req ChatRequest) *schema.Message {
	language := strings.TrimSpace(req.Language)
	region := strings.TrimSpace(req.Region)
	accountID := strings.TrimSpace(req.AccountID)
	if language == "" && region == "" && accountID == "" {
		return nil
	}
	return schema.SystemMessage(
		"请求上下文（由前端提供）：" +
			"\nlanguage=" + language +
			"\nregion=" + region +
			"\naccount_id=" + accountID,
	)
}

func (s *Service) catalogPrompt() string {
	var b strings.Builder

	toolList := s.tools.List()
	b.WriteString("可用 tools：\n")
	for _, t := range toolList {
		b.WriteString("- ")
		b.WriteString(t.Info.Name)
		b.WriteString(": ")
		b.WriteString(strings.TrimSpace(t.Info.Desc))
		if t.Info.ParamsOneOf != nil {
			if js, err := t.Info.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
				if raw, err := json.Marshal(js); err == nil {
					b.WriteString(" params=")
					b.WriteString(string(raw))
				}
			}
		}
		b.WriteString("\n")
	}

	skillList := s.skills.List()
	sort.Slice(skillList, func(i, j int) bool { return skillList[i].Name < skillList[j].Name })
	b.WriteString("\n可用 skills：\n")
	for _, sk := range skillList {
		b.WriteString("- ")
		b.WriteString(sk.Name)
		b.WriteString(": ")
		b.WriteString(sk.Description)
		b.WriteString("\n  content: ")
		b.WriteString(sk.Content)
		b.WriteString("\n")
	}

	return b.String()
}

func estimateTokens(summary string, messages []*schema.Message) int {
	totalChars := len(summary)
	for _, m := range messages {
		if m == nil {
			continue
		}
		totalChars += len(m.Content) + len(m.ToolCallID) + len(m.ToolName) + 8
		if len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				totalChars += len(tc.Function.Name) + len(tc.Function.Arguments)
			}
		}
	}
	if totalChars == 0 {
		return 0
	}
	return totalChars/4 + 1
}

func renderMessages(messages []*schema.Message) string {
	var b strings.Builder
	for i, m := range messages {
		if m == nil {
			continue
		}
		role := string(m.Role)
		if role == "" {
			role = "unknown"
		}
		b.WriteString(fmt.Sprintf("[%d][%s] %s\n", i+1, role, strings.TrimSpace(m.Content)))
		if m.Role == schema.Tool {
			b.WriteString(fmt.Sprintf("tool_name=%s tool_call_id=%s\n", m.ToolName, m.ToolCallID))
		}
	}
	return b.String()
}

func cloneMessages(in []*schema.Message) []*schema.Message {
	if len(in) == 0 {
		return nil
	}
	out := make([]*schema.Message, 0, len(in))
	for _, m := range in {
		if m == nil {
			continue
		}
		cp := *m
		out = append(out, &cp)
	}
	return out
}

var preferredAnswerKeys = []string{
	"reply",
	"final_answer",
	"answer",
	"assistant_reply",
	"content",
	"message",
	"output",
	"result",
	"text",
	"fallback_answer",
	"summary",
}

func normalizeUserFacingAnswer(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}

	var parsed any
	if err := decodeLooseJSON(text, &parsed); err != nil {
		return text
	}

	if picked := pickAnswerText(parsed); picked != "" {
		return picked
	}
	if flat := flattenJSONToText(parsed); flat != "" {
		return flat
	}
	return text
}

func pickAnswerText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case map[string]any:
		for _, k := range preferredAnswerKeys {
			if val, ok := x[k]; ok {
				if s := scalarToText(val); s != "" {
					return s
				}
			}
		}
		if len(x) == 1 {
			for _, val := range x {
				if s := scalarToText(val); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func flattenJSONToText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strings.TrimSpace(fmt.Sprintf("%v", x))
	case []any:
		lines := make([]string, 0, len(x))
		for _, item := range x {
			val := scalarToText(item)
			if val == "" {
				val = compactJSON(item)
			}
			if val == "" {
				continue
			}
			lines = append(lines, "- "+val)
		}
		return strings.Join(lines, "\n")
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		lines := make([]string, 0, len(keys))
		for _, k := range keys {
			val := x[k]
			oneLine := scalarToText(val)
			if oneLine != "" {
				lines = append(lines, fmt.Sprintf("%s: %s", k, oneLine))
				continue
			}
			flat := flattenJSONToText(val)
			if flat == "" {
				flat = compactJSON(val)
			}
			if flat == "" {
				continue
			}
			if strings.Contains(flat, "\n") {
				lines = append(lines, k+":")
				lines = append(lines, flat)
			} else {
				lines = append(lines, fmt.Sprintf("%s: %s", k, flat))
			}
		}
		return strings.Join(lines, "\n")
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", x))
	}
}

func scalarToText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strings.TrimSpace(fmt.Sprintf("%v", x))
	default:
		return ""
	}
}

func compactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func filterValidTodos(in []todoItem, registry *tools.Registry) []todoItem {
	out := make([]todoItem, 0, len(in))
	for _, td := range in {
		if strings.TrimSpace(td.ToolName) == "" {
			continue
		}
		if !registry.Exists(td.ToolName) {
			continue
		}
		if td.Args == nil {
			td.Args = map[string]any{}
		}
		out = append(out, td)
	}
	return out
}

func decodeLooseJSON(raw string, dest any) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("empty json")
	}
	if json.Unmarshal([]byte(raw), dest) == nil {
		return nil
	}
	if seg := extractBracketJSON(raw, '{', '}'); seg != "" {
		if json.Unmarshal([]byte(seg), dest) == nil {
			return nil
		}
	}
	if seg := extractBracketJSON(raw, '[', ']'); seg != "" {
		if json.Unmarshal([]byte(seg), dest) == nil {
			return nil
		}
	}
	return errors.New("cannot decode json")
}

func extractBracketJSON(raw string, left, right byte) string {
	start := strings.IndexByte(raw, left)
	if start < 0 {
		return ""
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(raw); i++ {
		c := raw[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			continue
		}
		if c == left {
			depth++
		}
		if c == right {
			depth--
			if depth == 0 {
				return raw[start : i+1]
			}
		}
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
