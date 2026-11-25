package main

import (
	"context"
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

func TestRunSteps_ContinuesAfterFailure(t *testing.T) {
	var called []string
	mk := func(name string, ok bool) step {
		return step{name: name, run: func() bool { called = append(called, name); return ok }}
	}
	got := runSteps([]step{mk("a", true), mk("b", false), mk("c", true)})
	if got != 1 {
		t.Fatalf("runSteps = %d, want 1", got)
	}
	if len(called) != 3 || called[2] != "c" {
		t.Fatalf("called = %v, want all three steps", called)
	}
}

func TestRunSteps_AllOK(t *testing.T) {
	ok := func() bool { return true }
	if got := runSteps([]step{{"a", ok}, {"b", ok}}); got != 0 {
		t.Fatalf("runSteps = %d, want 0", got)
	}
}

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestCleanupStep_OpenFailureOnlyFailsCleanup(t *testing.T) {
	// BLOB_BUCKET 格式錯誤：只讓清理步驟失敗，不能讓整個工作提早結束。
	s, closeFn := newCleanupStep(context.Background(), nil, envMap(map[string]string{"BLOB_BUCKET": "gs://x"}))
	defer closeFn()
	if s.run() {
		t.Fatal("cleanup should fail when storage cannot be opened")
	}
}

func TestCleanupStep_CloudRunWithoutBucketFails(t *testing.T) {
	// Cloud Run 工作漏設 BLOB_BUCKET 時會清到容器內的空目錄，必須回報失敗而不是默默成功。
	s, closeFn := newCleanupStep(context.Background(), nil, envMap(map[string]string{"CLOUD_RUN_JOB": "keel-job-daily"}))
	defer closeFn()
	if s.run() {
		t.Fatal("cleanup should fail on Cloud Run without BLOB_BUCKET")
	}
}
