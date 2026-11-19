package ratelimit_test

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"keel/internal/platform/ratelimit"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func TestLimiter_RejectsThen_Recovers(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := ratelimit.New(30, time.Minute, c.now)
	for i := 1; i <= 30; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("第 %d 次不應被拒絕", i)
		}
	}
	ok, retry := l.Allow("a")
	if ok || retry <= 0 {
		t.Fatalf("第 31 次應被拒絕且 retryAfter > 0，got ok=%v retry=%v", ok, retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("不同 key 互不影響")
	}
	c.add(retry)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("等待 retryAfter 後應恢復")
	}
}

func TestLimiter_EvictsIdleKeys(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := ratelimit.New(5, time.Minute, c.now)
	for i := 0; i < 100; i++ {
		l.Allow("k" + string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	if l.Len() != 100 {
		t.Fatalf("len = %d", l.Len())
	}
	c.add(11 * time.Minute)
	l.Allow("fresh")
	if l.Len() != 1 {
		t.Fatalf("閒置 key 應被清除，len = %d", l.Len())
	}
}

func TestLimiter_Concurrent(t *testing.T) {
	l := ratelimit.New(1000, time.Minute, time.Now)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				l.Allow("x")
			}
		}()
	}
	wg.Wait()
}

func TestClientIP(t *testing.T) {
	// 在 Cloud Run 上，Google 前端會把真實用戶端 IP 附加在 X-Forwarded-For 最後；
	// 前面的值可由用戶端任意偽造，因此只取最後一段。
	cases := []struct{ xff, remote, want string }{
		{"1.2.3.4, 5.6.7.8", "10.0.0.1:1234", "5.6.7.8"},
		{"", "10.0.0.1:1234", "10.0.0.1"},
		{"5.6.7.8", "10.0.0.1:1234", "5.6.7.8"},
		{"1.2.3.4, ", "10.0.0.1:1234", "10.0.0.1"},
		{"1.2.3.4, garbage", "10.0.0.1:1234", "10.0.0.1"},
		{" 2001:db8::1 ", "10.0.0.1:1234", "2001:db8::1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := ratelimit.ClientIP(r); got != c.want {
			t.Errorf("xff=%q => %q, want %q", c.xff, got, c.want)
		}
	}
}

func TestClientIP_ForgedPrefixCannotBypass(t *testing.T) {
	l := ratelimit.New(3, time.Minute, time.Now)
	denied := 0
	for i := 0; i < 6; i++ {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("X-Forwarded-For", "9.9."+string(rune('0'+i))+".1, 7.7.7.7") // 偽造的前段每次不同
		if ok, _ := l.Allow(ratelimit.ClientIP(r)); !ok {
			denied++
		}
	}
	if denied != 3 {
		t.Fatalf("denied = %d, want 3", denied)
	}
}
