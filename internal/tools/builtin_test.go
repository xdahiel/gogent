package tools

import (
	"context"
	"strings"
	"testing"
)

func TestCommandNeedsUserConsent(t *testing.T) {
	cases := []struct {
		command string
		want    bool
	}{
		{command: "echo hello", want: false},
		{command: "whoami", want: true},
		{command: "printenv", want: true},
		{command: "cat ~/.ssh/id_rsa", want: true},
	}

	for _, tc := range cases {
		got, _ := commandNeedsUserConsent(tc.command)
		if got != tc.want {
			t.Fatalf("commandNeedsUserConsent(%q)=%v, want %v", tc.command, got, tc.want)
		}
	}
}

func TestBashExecRequiresConsentForSensitiveQuery(t *testing.T) {
	_, err := bashExecHandler(context.Background(), map[string]any{
		"command": "whoami",
	})
	if err == nil {
		t.Fatalf("expected consent_required error")
	}
	if !strings.Contains(err.Error(), "consent_required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBashExecWithConsent(t *testing.T) {
	out, err := bashExecHandler(context.Background(), map[string]any{
		"command":      "whoami",
		"user_consent": true,
	})
	if err != nil {
		t.Fatalf("bashExecHandler error: %v", err)
	}
	if !strings.Contains(out, "bash succeeded") {
		t.Fatalf("unexpected output: %s", out)
	}
}
