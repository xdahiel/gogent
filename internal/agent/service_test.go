package agent

import "testing"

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
