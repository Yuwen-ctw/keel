// Package ratelimit 提供記憶體內的權杖桶速率限制。
package ratelimit

import (
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	idleTTL        = 10 * time.Minute
	sweepBudget    = 200 // 每次 Allow 最多順帶檢查的 key 數，讓清除成本平均分攤
	evictScan      = 32  // 踢除時最多比較的 key 數
	fullSweepEvery = time.Second
	logEvery       = time.Minute
	DefaultMaxKeys = 100_000
)

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter 以 key 區分的權杖桶：容量為 rate，每 per 補滿。可並行使用。
//   - 閒置超過 10 分鐘的 key 會被清除：每次 Allow 只檢查有限數量的 key（攤銷），不使用背景 goroutine。
//   - key 數量有上限（預設 100k）。滿了先做一次完整清除（每秒最多一次，避免被灌爆時拖慢所有請求）；
//     仍然滿就拒絕新 key（fail closed），並每分鐘最多記一次日誌；
//     呼叫 EvictWhenFull 的限制器改為踢掉最久沒用的 key 並放行新 key（fail open，適用於以 IP 為 key 者）。
type Limiter struct {
	rate    float64
	per     time.Duration
	now     func() time.Time
	maxKeys int
	name    string
	evict   bool // 滿了時踢掉一個 key 並放行新 key（IP 限制器用）；否則拒絕新 key（fail closed）

	mu            sync.Mutex
	buckets       map[string]*bucket
	lastFullSweep time.Time
	lastLog       time.Time
}

func New(rate int, per time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{rate: float64(rate), per: per, now: now, maxKeys: DefaultMaxKeys, buckets: map[string]*bucket{}}
}

// Named 設定名稱，出現在 key 上限的日誌裡。
func (l *Limiter) Named(name string) *Limiter { l.name = name; return l }

// EvictWhenFull 讓限制器在滿了（完整清除後仍滿）時，從有限的掃描範圍踢掉最久沒用的 key 並放行新 key。
// 適合以 IP 為 key 的限制器：攻擊者灌滿 key 表時，fail closed 只會把合法的新 IP 鎖在外面，沒有額外的安全性。
func (l *Limiter) EvictWhenFull() *Limiter { l.evict = true; return l }

// SetMaxKeys 調整 key 數量上限；須在開始使用前呼叫。
func (l *Limiter) SetMaxKeys(n int) *Limiter { l.maxKeys = n; return l }

// sweep 檢查最多 budget 個 key（budget <= 0 為全部），刪除閒置過久者。呼叫者須持有鎖。
func (l *Limiter) sweep(now time.Time, budget int) {
	n := 0
	for k, b := range l.buckets {
		if now.Sub(b.last) > idleTTL {
			delete(l.buckets, k)
		}
		n++
		if budget > 0 && n >= budget {
			return
		}
	}
}

// evictOne 在有限的掃描範圍內踢掉最久沒用的 key。呼叫者須持有鎖。
func (l *Limiter) evictOne() {
	var oldest string
	var oldestAt time.Time
	n := 0
	for k, b := range l.buckets {
		if n == 0 || b.last.Before(oldestAt) {
			oldest, oldestAt = k, b.last
		}
		n++
		if n >= evictScan {
			break
		}
	}
	if n > 0 {
		delete(l.buckets, oldest)
	}
}

// Allow 消耗一個權杖；不足時回傳 false 與需等待的時間。
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now, sweepBudget)
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			if now.Sub(l.lastFullSweep) >= fullSweepEvery {
				l.lastFullSweep = now
				l.sweep(now, 0)
			}
			if len(l.buckets) >= l.maxKeys && l.evict {
				l.evictOne()
			}
			if len(l.buckets) >= l.maxKeys {
				if now.Sub(l.lastLog) >= logEvery {
					l.lastLog = now
					log.Printf("ratelimit[%s]: key 數量已達上限 %d，拒絕新 key", l.name, l.maxKeys)
				}
				return false, l.per
			}
		}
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

// normalize 轉成限速用的 key：IPv4-mapped IPv6 視為 IPv4；IPv6 取 /64
// （一般用戶端持有整段 /64，若以 /128 計會被輪換位址繞過，也會讓 key 數無限成長）。
func normalize(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String()
}

// ClientIP 取限速用的用戶端 IP key：優先 X-Forwarded-For 的最後一個標頭值的最後一段。
// 此假設服務由 *.run.app 直接存取：Cloud Run 的 Google 前端會把真實用戶端 IP 附加在最後，
// 前面的值可由用戶端任意偽造，所以不能取第一段。若日後前面加了負載平衡器或 Cloudflare，
// 最後一段會變成它們的位址，這裡必須跟著調整（例如跳過可信代理的跳數）。
// 最後一段為空或不是合法 IP 時，退回 RemoteAddr 的主機部分。
func ClientIP(r *http.Request) string {
	if vs := r.Header.Values("X-Forwarded-For"); len(vs) > 0 {
		v := vs[len(vs)-1]
		last := strings.TrimSpace(v[strings.LastIndex(v, ",")+1:])
		if ip := net.ParseIP(last); ip != nil {
			return normalize(ip)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		return normalize(ip)
	}
	return host
}
