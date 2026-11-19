package main

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"keel/internal/core/recurring"
)

func TestExitCode(t *testing.T) {
	inv := recurring.Failure{TemplateID: uuid.New(), Code: "invalid"}
	other := recurring.Failure{TemplateID: uuid.New(), Code: "40001"}
	cases := []struct {
		name string
		res  recurring.GenerateResult
		err  error
		want int
	}{
		{"沒有到期範本", recurring.GenerateResult{}, nil, 0},
		{"全部成功", recurring.GenerateResult{Created: 3}, nil, 0},
		{"只有 invalid 範本被跳過", recurring.GenerateResult{Created: 1, Failed: 2, Failures: []recurring.Failure{inv, inv}}, nil, 0},
		{"有非 invalid 的失敗", recurring.GenerateResult{Failed: 2, Failures: []recurring.Failure{inv, other}}, nil, 1},
		{"code 為 error", recurring.GenerateResult{Failed: 1, Failures: []recurring.Failure{{Code: "error"}}}, nil, 1},
		{"執行本身出錯", recurring.GenerateResult{}, errors.New("boom"), 1},
	}
	for _, c := range cases {
		if got := exitCode(c.res, c.err); got != c.want {
			t.Errorf("%s: exitCode = %d, want %d", c.name, got, c.want)
		}
	}
}
