package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"keel/internal/analytics/networth"
	"keel/internal/core/recurring"
	"keel/internal/market"
)

func TestRecurringOK(t *testing.T) {
	inv := recurring.Failure{TemplateID: uuid.New(), Code: "invalid"}
	other := recurring.Failure{TemplateID: uuid.New(), Code: "40001"}
	cases := []struct {
		name string
		res  recurring.GenerateResult
		err  error
		want bool
	}{
		{"沒有到期範本", recurring.GenerateResult{}, nil, true},
		{"全部成功", recurring.GenerateResult{Created: 3}, nil, true},
		{"只有 invalid 範本被跳過", recurring.GenerateResult{Created: 1, Failed: 2, Failures: []recurring.Failure{inv, inv}}, nil, true},
		{"有非 invalid 的失敗", recurring.GenerateResult{Failed: 2, Failures: []recurring.Failure{inv, other}}, nil, false},
		{"code 為 error", recurring.GenerateResult{Failed: 1, Failures: []recurring.Failure{{Code: "error"}}}, nil, false},
		{"執行本身出錯", recurring.GenerateResult{}, errors.New("boom"), false},
	}
	for _, c := range cases {
		if got := recurringOK(c.res, c.err); got != c.want {
			t.Errorf("%s: recurringOK = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMarketOK(t *testing.T) {
	cases := []struct {
		name string
		res  market.RunResult
		err  error
		want bool
	}{
		{"全部成功", market.RunResult{Written: 3}, nil, true},
		{"沒有標的", market.RunResult{}, nil, true},
		{"有代號抓取失敗", market.RunResult{Written: 1, Failures: []market.Failure{{Market: "US", Symbol: "VT", Code: "http_500"}}}, nil, false},
		{"匯率抓取失敗", market.RunResult{Failures: []market.Failure{{Market: "FX", Symbol: "USDTWD", Code: "http_429"}}}, nil, false},
		{"執行本身出錯", market.RunResult{}, errors.New("boom"), false},
	}
	for _, c := range cases {
		if got := marketOK(c.res, c.err); got != c.want {
			t.Errorf("%s: marketOK = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSnapshotOK(t *testing.T) {
	cases := []struct {
		name string
		res  networth.CaptureResult
		err  error
		want bool
	}{
		{"成功", networth.CaptureResult{Created: 1, Skipped: 2}, nil, true},
		{"延後不算失敗", networth.CaptureResult{Deferred: 1}, nil, true},
		{"有使用者失敗", networth.CaptureResult{Created: 1, Failed: 1}, nil, false},
		{"執行出錯", networth.CaptureResult{}, errors.New("boom"), false},
	}
	for _, c := range cases {
		if got := snapshotOK(c.res, c.err); got != c.want {
			t.Errorf("%s: snapshotOK = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRunSteps_ContinuesAfterFailure(t *testing.T) {
	var called []string
	mk := func(name string, ok bool) step {
		return step{name: name, timeout: time.Second, run: func(context.Context) bool { called = append(called, name); return ok }}
	}
	got := runSteps(context.Background(), []step{mk("a", true), mk("b", false), mk("c", true)})
	if got != 1 {
		t.Fatalf("runSteps = %d, want 1", got)
	}
	if len(called) != 3 || called[2] != "c" {
		t.Fatalf("called = %v, want all three steps", called)
	}
}

func TestRunSteps_AllOK(t *testing.T) {
	ok := func(context.Context) bool { return true }
	if got := runSteps(context.Background(), []step{{"a", time.Second, ok}, {"b", time.Second, ok}}); got != 0 {
		t.Fatalf("runSteps = %d, want 0", got)
	}
}

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestCleanupStep_OpenFailureOnlyFailsCleanup(t *testing.T) {
	// BLOB_BUCKET 格式錯誤：只讓清理步驟失敗，不能讓整個工作提早結束。
	s, closeFn := newCleanupStep(context.Background(), nil, envMap(map[string]string{"BLOB_BUCKET": "gs://x"}))
	defer closeFn()
	if s.run(context.Background()) {
		t.Fatal("cleanup should fail when storage cannot be opened")
	}
}

func TestCleanupStep_CloudRunWithoutBucketFails(t *testing.T) {
	// Cloud Run 工作漏設 BLOB_BUCKET 時會清到容器內的空目錄，必須回報失敗而不是默默成功。
	s, closeFn := newCleanupStep(context.Background(), nil, envMap(map[string]string{"CLOUD_RUN_JOB": "keel-job-daily"}))
	defer closeFn()
	if s.run(context.Background()) {
		t.Fatal("cleanup should fail on Cloud Run without BLOB_BUCKET")
	}
}

// 每個步驟各有自己的期限：前一步逾時只讓該步驟失敗，後面的步驟仍以完整的期限執行。
func TestRunSteps_TimeoutOnlyAffectsThatStep(t *testing.T) {
	var laterErr error
	var laterHasDeadline bool
	steps := []step{
		{"slow", 20 * time.Millisecond, func(ctx context.Context) bool {
			<-ctx.Done() // 模擬卡住直到逾時
			return ctx.Err() == nil
		}},
		{"next", time.Minute, func(ctx context.Context) bool {
			laterErr = ctx.Err()
			dl, ok := ctx.Deadline()
			laterHasDeadline = ok && time.Until(dl) > 30*time.Second
			return true
		}},
	}
	if got := runSteps(context.Background(), steps); got != 1 {
		t.Fatalf("runSteps = %d, want 1", got)
	}
	if laterErr != nil || !laterHasDeadline {
		t.Fatalf("later step ctx err=%v hasDeadline=%v", laterErr, laterHasDeadline)
	}
}

// 各步驟期限合計須小於 Cloud Run 工作的 task-timeout（15 分鐘）。
func TestStepTimeouts_SumBelowTaskTimeout(t *testing.T) {
	var sum time.Duration
	for _, d := range stepTimeouts {
		sum += d
	}
	if sum >= 15*time.Minute {
		t.Fatalf("step timeouts sum to %v, want < 15m", sum)
	}
}
