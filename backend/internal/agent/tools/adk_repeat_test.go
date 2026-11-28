package tools

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"keel/internal/platform/apperr"
)

func TestLimitRepeats(t *testing.T) {
	tb := &Toolbox{}
	e := apperr.Invalid("a", "份量必須大於 0")
	if got := tb.limitRepeats("create_meal_draft", nil); got != nil {
		t.Fatalf("nil error: %v", got)
	}
	for i := 1; i <= 2; i++ {
		if got := tb.limitRepeats("create_meal_draft", e); got != e {
			t.Fatalf("call %d should pass through: %v", i, got)
		}
	}
	for i := 3; i <= 4; i++ {
		got := tb.limitRepeats("create_meal_draft", e)
		if got == nil || !strings.Contains(got.Error(), "請停止重試，向使用者說明無法完成的原因") || !strings.Contains(got.Error(), "份量必須大於 0") {
			t.Fatalf("call %d should stop: %v", i, got)
		}
	}
	// 不同工具或不同訊息各自計數。
	if got := tb.limitRepeats("replace_draft", e); got != e {
		t.Fatalf("other tool: %v", got)
	}
	if got := tb.limitRepeats("create_meal_draft", errors.New("x")); strings.Contains(got.Error(), "停止重試") {
		t.Fatalf("other message: %v", got)
	}
	// 不同 Toolbox（不同回覆）不共用計數。
	if got := (&Toolbox{}).limitRepeats("create_meal_draft", e); got != e {
		t.Fatalf("new toolbox: %v", got)
	}
}

func TestLimitRepeatsConcurrent(t *testing.T) {
	tb := &Toolbox{}
	e := apperr.Invalid("a", "bad")
	var wg sync.WaitGroup
	var mu sync.Mutex
	stopped := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := tb.limitRepeats("t", e); strings.Contains(err.Error(), "停止重試") {
				mu.Lock()
				stopped++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if stopped != 8 {
		t.Fatalf("want 8 stopped, got %d", stopped)
	}
}
