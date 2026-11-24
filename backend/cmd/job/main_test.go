package main

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"keel/internal/analytics/networth"
	"keel/internal/core/recurring"
	"keel/internal/market"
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

func TestMarketJob_FetchErrorExits1(t *testing.T) {
	cases := []struct {
		name string
		res  market.RunResult
		err  error
		want int
	}{
		{"全部成功", market.RunResult{Written: 3}, nil, 0},
		{"沒有標的", market.RunResult{}, nil, 0},
		{"有代號抓取失敗", market.RunResult{Written: 1, Failures: []market.Failure{{Market: "US", Symbol: "VT", Code: "http_500"}}}, nil, 1},
		{"匯率抓取失敗", market.RunResult{Failures: []market.Failure{{Market: "FX", Symbol: "USDTWD", Code: "http_429"}}}, nil, 1},
		{"執行本身出錯", market.RunResult{}, errors.New("boom"), 1},
	}
	for _, c := range cases {
		if got := marketExitCode(c.res, c.err); got != c.want {
			t.Errorf("%s: marketExitCode = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestExitCode_DailyCombinesRecurringAndMarket(t *testing.T) {
	inv := recurring.GenerateResult{Failed: 1, Failures: []recurring.Failure{{Code: "invalid"}}}
	bad := recurring.GenerateResult{Failed: 1, Failures: []recurring.Failure{{Code: "error"}}}
	mkOK := market.RunResult{Written: 2}
	mkBad := market.RunResult{Failures: []market.Failure{{Market: "US", Symbol: "VT", Code: "parse"}}}
	boom := errors.New("boom")
	cases := []struct {
		name  string
		rec   recurring.GenerateResult
		recEr error
		mk    market.RunResult
		mkEr  error
		want  int
	}{
		{"都成功", recurring.GenerateResult{Created: 1}, nil, mkOK, nil, 0},
		{"草稿只有 invalid 且市場成功", inv, nil, mkOK, nil, 0},
		{"草稿有失敗", bad, nil, mkOK, nil, 1},
		{"草稿執行出錯", recurring.GenerateResult{}, boom, mkOK, nil, 1},
		{"市場有失敗", recurring.GenerateResult{}, nil, mkBad, nil, 1},
		{"市場執行出錯", recurring.GenerateResult{}, nil, market.RunResult{}, boom, 1},
		{"兩者都失敗", bad, nil, mkBad, nil, 1},
	}
	for _, c := range cases {
		if got := dailyExitCode(c.rec, c.recEr, c.mk, c.mkEr); got != c.want {
			t.Errorf("%s: dailyExitCode = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestSnapshotExitCode(t *testing.T) {
	cases := []struct {
		name string
		res  networth.CaptureResult
		err  error
		want int
	}{
		{"成功", networth.CaptureResult{Created: 1, Skipped: 2}, nil, 0},
		{"延後不算失敗", networth.CaptureResult{Deferred: 1}, nil, 0},
		{"有使用者失敗", networth.CaptureResult{Created: 1, Failed: 1}, nil, 1},
		{"執行出錯", networth.CaptureResult{}, errors.New("boom"), 1},
	}
	for _, c := range cases {
		if got := snapshotExitCode(c.res, c.err); got != c.want {
			t.Errorf("%s: snapshotExitCode = %d, want %d", c.name, got, c.want)
		}
	}
}
