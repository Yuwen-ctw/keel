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
	c := &clock{t: time.Unix(1000, 0)} // 固定時鐘：不補充權杖，允許次數必須剛好等於容量
	l := ratelimit.New(100, time.Minute, c.now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if ok, _ := l.Allow("x"); ok {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if allowed != 100 {
		t.Fatalf("allowed = %d, want 100", allowed)
	}
}

func TestLimiter_FullDeniesNewKeys(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := ratelimit.New(5, time.Minute, c.now).SetMaxKeys(3)
	for _, k := range []string{"a", "b", "c"} {
		if ok, _ := l.Allow(k); !ok {
			t.Fatalf("%s 應允許", k)
		}
	}
	if ok, retry := l.Allow("d"); ok || retry <= 0 {
		t.Fatalf("滿了應拒絕新 key，got ok=%v retry=%v", ok, retry)
	}
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("既有 key 仍可使用")
	}
	c.add(11 * time.Minute) // 閒置的 key 被清除後，新 key 可進來
	if ok, _ := l.Allow("d"); !ok {
		t.Fatal("清除後應可加入新 key")
	}
}

func TestClientIP_IPv6SharesSlash64(t *testing.T) {
	key := func(xff string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("X-Forwarded-For", xff)
		return ratelimit.ClientIP(r)
	}
	if key("2001:db8:0:1::1") != key("2001:db8:0:1:ffff::2") {
		t.Fatal("同一個 /64 應共用額度")
	}
	if key("2001:db8:0:1::1") == key("2001:db8:0:2::1") {
		t.Fatal("不同 /64 不該共用")
	}
	l := ratelimit.New(2, time.Minute, time.Now)
	l.Allow(key("2001:db8:0:1::1"))
	l.Allow(key("2001:db8:0:1::2"))
	if ok, _ := l.Allow(key("2001:db8:0:1::3")); ok {
		t.Fatal("同 /64 輪換位址不該繞過限制")
	}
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
		{" 2001:db8::1 ", "10.0.0.1:1234", "2001:db8::"},
		{"2001:db8:0:1:aaaa::2", "10.0.0.1:1234", "2001:db8:0:1::"},
		{"::ffff:5.6.7.8", "10.0.0.1:1234", "5.6.7.8"},
		{"", "[2001:db8::7]:99", "2001:db8::"},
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

func TestLimiter_FullIPLimiterEvictsAndAdmits(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := ratelimit.New(5, time.Minute, c.now).Named("ip").SetMaxKeys(3).EvictWhenFull()
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
		c.add(time.Millisecond)
	}
	for _, k := range []string{"d", "e", "f"} {
		if ok, _ := l.Allow(k); !ok {
			t.Fatalf("IP 限制器滿了應踢掉一個 key 並放行新 key %s", k)
		}
		if l.Len() != 3 {
			t.Fatalf("len = %d, want 3（維持在上限）", l.Len())
		}
	}
}

func TestClientIP_MultipleXFFHeaderLines(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:1"
	r.Header.Add("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	r.Header.Add("X-Forwarded-For", "3.3.3.3, 4.4.4.4")
	if got := ratelimit.ClientIP(r); got != "4.4.4.4" {
		t.Fatalf("got %q, want 最後一行的最後一段 4.4.4.4", got)
	}
}
