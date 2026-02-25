package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"gogent/internal/config"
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

	if err := s.ensureContextBudget(ctx, req.SessionID, modelName, sink); err != nil {
		return err
	}

	sess, _ = s.sessions.Get(req.SessionID)
	conversation := s.buildConversationMessages(sess)
	bound, err := s.model.WithTools(s.tools.ListInfos())
	if err != nil {
		return err
	}

	intent, err := s.classifyIntent(ctx, bound, conversation, modelName)
	if err != nil {
		return err
	}
	if err := sink.Send("intent", intent); err != nil {
		return err
	}

	if strings.EqualFold(intent.Intent, "direct") {
		return s.handleDirect(ctx, req.SessionID, modelName, conversation, bound, sink)
	}

	return s.handleReAct(ctx, req, modelName, conversation, bound, sink)
}

func (s *Service) handleDirect(
	ctx context.Context,
	sessionID, modelName string,
	conversation []*schema.Message,
	m model.ToolCallingChatModel,
	sink EventSink,
) error {
	msgs := append([]*schema.Message{schema.SystemMessage("直接回答用户问题。不要调用工具。")}, cloneMessages(conversation)...)
	final, err := s.streamAnswer(ctx, m, msgs, modelName, sink)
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
) error {
	plan, err := s.makePlan(ctx, m, conversation, modelName)
	if err != nil {
		return err
	}
	if len(plan.Todos) == 0 {
		return errors.New("empty todo list")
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

			check, chkErr := s.checkStep(ctx, m, modelName, req.Message, td, result, plan.Todos, execLogs)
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

				replan, rErr := s.replan(ctx, m, modelName, req.Message, execLogs)
				if rErr != nil {
					return rErr
				}
				plan = replan
				replanned = true
				break
			}
		}

		if replanned {
			continue
		}

		// All todos succeeded but not done, ask for another plan.
		nextPlan, rErr := s.replan(ctx, m, modelName, req.Message, execLogs)
		if rErr != nil {
			return rErr
		}
		if len(nextPlan.Todos) == 0 {
			break
		}
		plan = nextPlan
	}

FINAL:
	if assistantReply == "" {
		finalMsgs := append(cloneMessages(conversation),
			schema.SystemMessage(finalAnswerPrompt),
			schema.UserMessage("用户目标："+req.Message+"\n\n执行日志：\n"+strings.Join(execLogs, "\n")),
		)
		answer, err := s.streamAnswer(ctx, m, finalMsgs, modelName, sink)
		if err != nil {
			return err
		}
		assistantReply = answer
	}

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
) (*intentResult, error) {
	msgs := append([]*schema.Message{schema.SystemMessage(intentPrompt)}, cloneMessages(conversation)...)
	raw, err := s.generateText(ctx, m, msgs, modelName)
	if err != nil {
		return nil, err
	}

	intent := &intentResult{}
	if err := decodeLooseJSON(raw, intent); err != nil {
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
) (*todoPlan, error) {
	msgs := append([]*schema.Message{schema.SystemMessage(planPrompt)}, cloneMessages(conversation)...)
	raw, err := s.generateText(ctx, m, msgs, modelName)
	if err != nil {
		return nil, err
	}
	plan := &todoPlan{}
	if err := decodeLooseJSON(raw, plan); err != nil {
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
	text, err := s.generateText(ctx, m, msgs, modelName)
	if err != nil {
		return nil, err
	}
	out := &stepCheck{}
	if err := decodeLooseJSON(text, out); err != nil {
		return nil, fmt.Errorf("decode step check json: %w raw=%s", err, text)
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
	text, err := s.generateText(ctx, m, msgs, modelName)
	if err != nil {
		return nil, err
	}
	plan := &todoPlan{}
	if err := decodeLooseJSON(text, plan); err != nil {
		return nil, fmt.Errorf("decode replan json: %w raw=%s", err, text)
	}
	plan.Todos = filterValidTodos(plan.Todos, s.tools)
	return plan, nil
}

func (s *Service) ensureContextBudget(ctx context.Context, sessionID, modelName string, sink EventSink) error {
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

	text, err := s.generateText(ctx, s.model, msgs, modelName)
	if err != nil {
		return err
	}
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

func (s *Service) generateText(
	ctx context.Context,
	m model.ToolCallingChatModel,
	messages []*schema.Message,
	modelName string,
) (string, error) {
	msg, err := m.Generate(ctx, messages,
		model.WithModel(modelName),
		model.WithToolChoice(schema.ToolChoiceForbidden),
	)
	if err != nil {
		return "", err
	}
	if msg == nil {
		return "", errors.New("empty model response")
	}
	return strings.TrimSpace(msg.Content), nil
}

func (s *Service) streamAnswer(
	ctx context.Context,
	m model.ToolCallingChatModel,
	messages []*schema.Message,
	modelName string,
	sink EventSink,
) (string, error) {
	stream, err := m.Stream(ctx, messages,
		model.WithModel(modelName),
		model.WithToolChoice(schema.ToolChoiceForbidden),
	)
	if err != nil {
		return "", err
	}
	defer stream.Close()

	var builder strings.Builder
	for {
		chunk, recvErr := stream.Recv()
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			return "", recvErr
		}
		if chunk == nil || chunk.Content == "" {
			continue
		}
		builder.WriteString(chunk.Content)
		if err := sink.Send("token", map[string]any{"content": chunk.Content}); err != nil {
			return "", err
		}
	}

	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "", errors.New("empty streaming response")
	}
	return result, nil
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
