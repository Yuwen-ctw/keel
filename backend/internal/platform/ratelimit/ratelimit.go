// Package ratelimit 提供記憶體內的權杖桶速率限制。
package ratelimit

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	idleTTL       = 10 * time.Minute
	sweepInterval = time.Minute
)

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter 以 key 區分的權杖桶：容量為 rate，每 per 補滿。可並行使用。
// 閒置超過 10 分鐘的 key 會在 Allow 時順帶清除（每分鐘最多掃描一次），不使用背景 goroutine。
type Limiter struct {
	rate      float64
	per       time.Duration
	now       func() time.Time
	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

func New(rate int, per time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{rate: float64(rate), per: per, now: now, buckets: map[string]*bucket{}, lastSweep: now()}
}

// Allow 消耗一個權杖；不足時回傳 false 與需等待的時間。
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) >= sweepInterval {
		for k, b := range l.buckets {
			if now.Sub(b.last) > idleTTL {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.rate, last: now}
		l.buckets[key] = b
	}
	perToken := float64(l.per) / l.rate
	if el := now.Sub(b.last); el > 0 {
		b.tokens += float64(el) / perToken
		if b.tokens > l.rate {
			b.tokens = l.rate
		}
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) * perToken)
}

// Len 回傳目前追蹤的 key 數量（測試用）。
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// ClientIP 取用戶端 IP：優先 X-Forwarded-For 的最後一段。
// 在 Cloud Run 上，Google 前端會把真實用戶端 IP 附加在最後，前面的值可由用戶端偽造，
// 所以不能取第一段。最後一段為空或不是合法 IP 時，退回 RemoteAddr 的主機部分。
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		last := strings.TrimSpace(xff[strings.LastIndex(xff, ",")+1:])
		if ip := net.ParseIP(last); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
