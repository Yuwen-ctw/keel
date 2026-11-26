package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

const (
	envDailyTokens     = "KEEL_AI_DAILY_TOKENS"
	defaultDailyTokens = 1_000_000
	msgDailyLimit      = "今日 AI 用量已達上限，明天 00:00 重置"
)

// DailyTokenLimitFromEnv 讀取 KEEL_AI_DAILY_TOKENS：每位使用者每天（Asia/Taipei 換日）的 AI token 上限。
// 未設定時為 1,000,000；0 表示不限制；負數或非整數回錯誤。
func DailyTokenLimitFromEnv(getenv func(string) string) (int64, error) {
	v := strings.TrimSpace(getenv(envDailyTokens))
	if v == "" {
		return defaultDailyTokens, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s 必須是不小於 0 的整數（0 表示不限制）", envDailyTokens)
	}
	return n, nil
}

var taipei = mustLoadTaipei()

func mustLoadTaipei() *time.Location {
	loc, err := time.LoadLocation("Asia/Taipei") // tzdata 由 platform/clock 內嵌
	if err != nil {
		panic(err)
	}
	return loc
}

// startOfTaipeiDay 回傳 now 所在的 Asia/Taipei 日期的 00:00。
func startOfTaipeiDay(now time.Time) time.Time {
	t := now.In(taipei)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, taipei)
}

// UntilTaipeiMidnight 回傳 now 到 Asia/Taipei 隔日 00:00 的時間。
func UntilTaipeiMidnight(now time.Time) time.Duration {
	return startOfTaipeiDay(now).AddDate(0, 0, 1).Sub(now)
}

// dailyLimitError 是每日用量上限錯誤的 Cause，帶著到重置時間的間隔，供 handler 設定 Retry-After。
type dailyLimitError struct{ retryAfter time.Duration }

func (e *dailyLimitError) Error() string { return "agent: 已達每日 token 上限" }

// RetryAfter 回傳每日用量上限錯誤距離重置的時間；其他錯誤回 0。
func RetryAfter(err error) time.Duration {
	var e *dailyLimitError
	if errors.As(err, &e) {
		return e.retryAfter
	}
	return 0
}

// dailyLimit 回傳每日 token 上限：DailyTokenLimit 有設定時以它為準，否則讀環境變數（只讀一次）。
func (s *Service) dailyLimit() (int64, error) {
	if s.DailyTokenLimit != nil {
		return *s.DailyTokenLimit, nil
	}
	s.envLimitOnce.Do(func() {
		s.envLimit, s.envLimitErr = DailyTokenLimitFromEnv(os.Getenv)
	})
	return s.envLimit, s.envLimitErr
}

// checkDailyLimit 在呼叫模型前檢查使用者今天（Asia/Taipei）的 token 用量：已達上限回 rate_limited。
// 同時送出的多則訊息都會在各自檢查時通過，所以實際用量可能略超過上限（每次回覆另有模型呼叫次數與時間上限）。
func (s *Service) checkDailyLimit(ctx context.Context, uid uuid.UUID) error {
	limit, err := s.dailyLimit()
	if err != nil {
		log.Printf("agent daily_limit code=config_error")
		return &apperr.Error{Code: "internal", Message: "AI 用量上限設定錯誤", Cause: err}
	}
	if limit == 0 {
		return nil
	}
	now := s.now()
	var used int64
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		used, err = chat.TokensSince(ctx, tx, uid, startOfTaipeiDay(now))
		return err
	})
	if err != nil {
		return err
	}
	if used >= limit {
		return &apperr.Error{Code: "rate_limited", Message: msgDailyLimit, Cause: &dailyLimitError{retryAfter: UntilTaipeiMidnight(now)}}
	}
	return nil
}
