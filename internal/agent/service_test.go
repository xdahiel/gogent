package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodeLooseJSON(t *testing.T) {
	raw := "prefix text {\"intent\":\"react\",\"reason\":\"need tools\"} suffix"
	var out intentResult
	if err := decodeLooseJSON(raw, &out); err != nil {
		t.Fatalf("decodeLooseJSON error: %v", err)
	}
	if out.Intent != "react" {
		t.Fatalf("intent = %s, want react", out.Intent)
	}
}

func TestDecodeLooseJSONErr(t *testing.T) {
	var out intentResult
	if err := decodeLooseJSON("not-json", &out); err == nil {
		t.Fatalf("expected error for invalid json")
	}
}

func TestNormalizeUserFacingAnswerSingleField(t *testing.T) {
	raw := `{"architecture":"采用分层架构，执行引擎按 ReAct 循环。"}`
	got := normalizeUserFacingAnswer(raw)
	if got != "采用分层架构，执行引擎按 ReAct 循环。" {
		t.Fatalf("unexpected normalized answer: %s", got)
	}
}

func TestNormalizeUserFacingAnswerPreferredField(t *testing.T) {
	raw := `{"answer":"这是最终答案","detail":"debug"}`
	got := normalizeUserFacingAnswer(raw)
	if got != "这是最终答案" {
		t.Fatalf("unexpected normalized answer: %s", got)
	}
}

func TestNormalizeUserFacingAnswerFlatObject(t *testing.T) {
	raw := `{"status":"ok","score":99}`
	got := normalizeUserFacingAnswer(raw)
	if !strings.Contains(got, "status: ok") || !strings.Contains(got, "score: 99") {
		t.Fatalf("unexpected flattened text: %s", got)
	}
}

func TestNormalizeUserFacingAnswerNonJSON(t *testing.T) {
	raw := "这是自然语言答案"
	got := normalizeUserFacingAnswer(raw)
	if got != raw {
		t.Fatalf("non-json answer should stay unchanged: %s", got)
	}
}

func TestParseUserReplyResultWithGeneratedPythonFile(t *testing.T) {
	raw := "{\"reply\":\"write a code to deal with csv, code: $transform.py$\",\"transform.py\":\"```python\\nimport csv\\n```\"}"
	result := parseUserReplyResult(raw, "")
	if result.Reply == "" || !strings.Contains(result.Reply, "$transform.py$") {
		t.Fatalf("unexpected reply: %q", result.Reply)
	}
	if len(result.Files) != 1 {
		t.Fatalf("file count = %d, want 1", len(result.Files))
	}
	if result.Files[0].Filename != "transform.py" {
		t.Fatalf("filename = %q", result.Files[0].Filename)
	}
	if !strings.Contains(result.Files[0].Content, "import csv") {
		t.Fatalf("unexpected file content: %q", result.Files[0].Content)
	}
}

func TestParseUserReplyResultRejectsInvalidFilename(t *testing.T) {
	raw := `{"reply":"ok","../hack.py":"print(1)","safe.py":"print(2)"}`
	result := parseUserReplyResult(raw, "")
	if len(result.Files) != 1 {
		t.Fatalf("file count = %d, want 1", len(result.Files))
	}
	if result.Files[0].Filename != "safe.py" {
		t.Fatalf("unexpected file kept: %+v", result.Files[0])
	}
}

func TestParseConsentRequiredError(t *testing.T) {
	err := errors.New("consent_required: 账号/登录身份查询\ncommand: whoami")
	got, ok := parseConsentRequiredError(err)
	if !ok {
		t.Fatalf("expected consent_required to be detected")
	}
	if got == nil || got.Reason == "" || got.Command != "whoami" {
		t.Fatalf("unexpected parsed consent request: %+v", got)
	}
}

func TestParseUserReplyResultWithInteraction(t *testing.T) {
	raw := `{
		"reply":"需要你的授权",
		"interaction":{
			"interaction_id":"consent_1",
			"kind":"consent",
			"title":"需要你的授权",
			"description":"该步骤会查询用户信息",
			"context":{"reason":"账号查询","command":"whoami"},
			"fields":[{"name":"decision","label":"执行决策","type":"select","required":true,"options":[{"label":"允许","value":"approve"},{"label":"拒绝","value":"deny"}]}],
			"actions":[{"label":"允许","value":"approve","style":"primary"},{"label":"拒绝","value":"deny","style":"secondary"}],
			"submit_label":"提交"
		}
	}`
	result := parseUserReplyResult(raw, "")
	if result.Interaction == nil {
		t.Fatalf("expected interaction in result")
	}
	if result.Interaction.Kind != "consent" {
		t.Fatalf("unexpected interaction kind: %q", result.Interaction.Kind)
	}
	if len(result.Interaction.Fields) == 0 || len(result.Interaction.Actions) == 0 {
		t.Fatalf("interaction fields/actions should not be empty: %+v", result.Interaction)
	}
}
