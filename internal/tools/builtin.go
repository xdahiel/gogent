package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
)

// DefaultTools returns built-in tools for debugging agent behavior.
func DefaultTools() []Tool {
	return []Tool{
		{
			Info: &schema.ToolInfo{
				Name: "time.now",
				Desc: "获取当前时间，可指定时区（timezone，例如 Asia/Shanghai）。",
				ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
					"timezone": {
						Type:     schema.String,
						Desc:     "IANA 时区名，缺省为 UTC。",
						Required: false,
					},
				}),
			},
			Handler: timeNowHandler,
		},
		{
			Info: &schema.ToolInfo{
				Name: "math.calc",
				Desc: "计算基础数学表达式，例如 (2+3)*4/5。",
				ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
					"expression": {
						Type:     schema.String,
						Desc:     "仅允许 + - * / 和括号。",
						Required: true,
					},
				}),
			},
			Handler: mathCalcHandler,
		},
		{
			Info: &schema.ToolInfo{
				Name: "text.upper",
				Desc: "把输入文本转成大写。",
				ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
					"text": {
						Type:     schema.String,
						Desc:     "原始文本。",
						Required: true,
					},
				}),
			},
			Handler: textUpperHandler,
		},
	}
}

func timeNowHandler(_ context.Context, args map[string]any) (string, error) {
	tz := readString(args, "timezone", "UTC")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return "", fmt.Errorf("invalid timezone %q: %w", tz, err)
	}
	now := time.Now().In(loc)
	return now.Format(time.RFC3339), nil
}

func mathCalcHandler(_ context.Context, args map[string]any) (string, error) {
	expr := strings.TrimSpace(readString(args, "expression", ""))
	if expr == "" {
		return "", errors.New("expression is required")
	}
	value, err := evalExpression(expr)
	if err != nil {
		return "", err
	}
	return strconv.FormatFloat(value, 'f', -1, 64), nil
}

func textUpperHandler(_ context.Context, args map[string]any) (string, error) {
	text := readString(args, "text", "")
	if text == "" {
		return "", errors.New("text is required")
	}
	return strings.ToUpper(text), nil
}

// evalExpression evaluates + - * / and parentheses.
func evalExpression(input string) (float64, error) {
	p := &exprParser{src: strings.ReplaceAll(input, " ", "")}
	val, err := p.parseExpr()
	if err != nil {
		return 0, err
	}
	if p.pos != len(p.src) {
		return 0, fmt.Errorf("unexpected token at pos %d", p.pos)
	}
	if math.IsInf(val, 0) || math.IsNaN(val) {
		return 0, errors.New("invalid math result")
	}
	return val, nil
}

type exprParser struct {
	src string
	pos int
}

func (p *exprParser) parseExpr() (float64, error) {
	left, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for p.pos < len(p.src) {
		op := p.src[p.pos]
		if op != '+' && op != '-' {
			break
		}
		p.pos++
		right, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
	return left, nil
}

func (p *exprParser) parseTerm() (float64, error) {
	left, err := p.parseFactor()
	if err != nil {
		return 0, err
	}
	for p.pos < len(p.src) {
		op := p.src[p.pos]
		if op != '*' && op != '/' {
			break
		}
		p.pos++
		right, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		if op == '*' {
			left *= right
		} else {
			if right == 0 {
				return 0, errors.New("division by zero")
			}
			left /= right
		}
	}
	return left, nil
}

func (p *exprParser) parseFactor() (float64, error) {
	if p.pos >= len(p.src) {
		return 0, errors.New("unexpected end of expression")
	}
	if p.src[p.pos] == '(' {
		p.pos++
		val, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return 0, errors.New("missing closing parenthesis")
		}
		p.pos++
		return val, nil
	}
	if p.src[p.pos] == '+' || p.src[p.pos] == '-' {
		sign := p.src[p.pos]
		p.pos++
		val, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		if sign == '-' {
			return -val, nil
		}
		return val, nil
	}

	start := p.pos
	hasDot := false
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c >= '0' && c <= '9' {
			p.pos++
			continue
		}
		if c == '.' && !hasDot {
			hasDot = true
			p.pos++
			continue
		}
		break
	}
	if start == p.pos {
		return 0, fmt.Errorf("invalid number at pos %d", p.pos)
	}
	return strconv.ParseFloat(p.src[start:p.pos], 64)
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
