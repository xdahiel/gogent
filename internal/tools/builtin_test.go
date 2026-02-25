package tools

import "testing"

func TestEvalExpression(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want float64
	}{
		{name: "simple", expr: "1+2*3", want: 7},
		{name: "paren", expr: "(2+3)*4/5", want: 4},
		{name: "negative", expr: "-3+5", want: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := evalExpression(tt.expr)
			if err != nil {
				t.Fatalf("evalExpression() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("evalExpression() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEvalExpressionErr(t *testing.T) {
	if _, err := evalExpression("1/(2-2)"); err == nil {
		t.Fatalf("expected division by zero error")
	}
}
