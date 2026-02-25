package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
)

// DefaultTools returns built-in tools for debugging agent behavior.
func DefaultTools() []Tool {
	return []Tool{
		{
			Info: &schema.ToolInfo{
				Name: "bash.exec",
				Desc: "在服务端执行一条 bash 命令。",
				ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
					"command": {
						Type:     schema.String,
						Desc:     "要执行的 bash 命令。",
						Required: true,
					},
					"timeout_seconds": {
						Type:     schema.Integer,
						Desc:     "命令超时时间（秒），默认 10，最大 120。",
						Required: false,
					},
					"user_consent": {
						Type:     schema.Boolean,
						Desc:     "当命令涉及查询用户信息时，必须显式为 true（表示已获得用户同意）。",
						Required: false,
					},
				}),
			},
			Handler: bashExecHandler,
		},
	}
}

func bashExecHandler(ctx context.Context, args map[string]any) (string, error) {
	command := strings.TrimSpace(readString(args, "command", ""))
	if command == "" {
		return "", errors.New("command is required")
	}
	userConsent := readBool(args, "user_consent", false)
	if needConsent, reason := commandNeedsUserConsent(command); needConsent && !userConsent {
		return "", fmt.Errorf(
			"consent_required: bash.exec 检测到命令可能查询用户信息（%s）。请先向用户征得同意，再以 args.user_consent=true 重新执行。\ncommand: %s",
			reason, command,
		)
	}

	timeoutSeconds := readInt(args, "timeout_seconds", 10)
	if timeoutSeconds <= 0 {
		timeoutSeconds = 10
	}
	if timeoutSeconds > 120 {
		timeoutSeconds = 120
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "bash", "-lc", command)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	runErr := cmd.Run()
	costMs := time.Since(start).Milliseconds()

	stdoutText := truncateTextBlock(strings.TrimSpace(stdout.String()), 12000)
	stderrText := truncateTextBlock(strings.TrimSpace(stderr.String()), 12000)

	if runCtx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("bash timeout after %ds\ncommand: %s\nstdout:\n%s\nstderr:\n%s", timeoutSeconds, command, stdoutText, stderrText)
	}

	if runErr != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		return "", fmt.Errorf("bash failed (exit_code=%d, duration_ms=%d)\ncommand: %s\nstdout:\n%s\nstderr:\n%s", exitCode, costMs, command, stdoutText, stderrText)
	}

	if stdoutText == "" {
		stdoutText = "<empty>"
	}
	if stderrText == "" {
		stderrText = "<empty>"
	}
	return fmt.Sprintf("bash succeeded (duration_ms=%d)\ncommand: %s\nstdout:\n%s\nstderr:\n%s", costMs, command, stdoutText, stderrText), nil
}

func readString(args map[string]any, key, def string) string {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	s, ok := v.(string)
	if !ok {
		return def
	}
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func readInt(args map[string]any, key string, def int) int {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	default:
		return def
	}
}

func readBool(args map[string]any, key string, def bool) bool {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	default:
		return def
	}
}

type sensitiveCommandRule struct {
	re     *regexp.Regexp
	reason string
}

var sensitiveCommandRules = []sensitiveCommandRule{
	{
		re:     regexp.MustCompile(`\b(whoami|id|groups|finger|last|users|w)\b`),
		reason: "账号/登录身份查询",
	},
	{
		re:     regexp.MustCompile(`\b(printenv|env|set|history)\b`),
		reason: "环境变量或历史命令查询",
	},
	{
		re:     regexp.MustCompile(`(^|[\s;&|])~\/|/users/|/home/`),
		reason: "访问用户主目录路径",
	},
	{
		re:     regexp.MustCompile(`\.(ssh|aws|gnupg|kube|docker)/|id_rsa|id_ed25519`),
		reason: "访问凭据或密钥相关路径",
	},
	{
		re:     regexp.MustCompile(`/etc/passwd|/etc/shadow|\bdscl\b|\bsecurity\s+find-`),
		reason: "系统账户或钥匙串信息查询",
	},
}

func commandNeedsUserConsent(command string) (bool, string) {
	normalized := strings.ToLower(strings.TrimSpace(command))
	if normalized == "" {
		return false, ""
	}
	for _, rule := range sensitiveCommandRules {
		if rule.re.MatchString(normalized) {
			return true, rule.reason
		}
	}
	return false, ""
}

func truncateTextBlock(text string, maxChars int) string {
	if text == "" {
		return ""
	}
	if maxChars <= 0 || len(text) <= maxChars {
		return text
	}
	return text[:maxChars] + fmt.Sprintf("\n... [truncated %d chars]", len(text)-maxChars)
}
