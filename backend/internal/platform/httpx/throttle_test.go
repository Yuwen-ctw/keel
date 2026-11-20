package httpx

import (
	"testing"
	"time"
)

func TestLogThrottle(t *testing.T) {
	now := time.Unix(1000, 0)
	th := &logThrottle{now: func() time.Time { return now }}
	if logIt, _ := th.check(); !logIt {
		t.Fatal("第一個 429 應記錄")
	}
	for i := 0; i < 5; i++ { // 同一秒內的 429 都被抑制
		if logIt, _ := th.check(); logIt {
			t.Fatal("同一秒第二個 429 應被抑制")
		}
	}
	now = now.Add(2 * time.Second)
	if logIt, _ := th.check(); !logIt {
		t.Fatal("過一秒後應再記錄一筆")
	}
	now = now.Add(time.Minute)
	logIt, summary := th.check()
	if !logIt || summary != 5 {
		t.Fatalf("每分鐘摘要應回報被抑制的 5 筆，got logIt=%v summary=%d", logIt, summary)
	}
	now = now.Add(time.Second)
	if _, summary := th.check(); summary != 0 {
		t.Fatalf("摘要後計數歸零，got %d", summary)
	}
}
