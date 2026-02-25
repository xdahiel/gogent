package agent

import (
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
