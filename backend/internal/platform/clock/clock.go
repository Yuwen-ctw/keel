// Package clock 提供以 Asia/Taipei 時區計算的日期。
package clock

import (
	"time"
	_ "time/tzdata" // 確保 Windows 等缺少系統時區資料庫的環境也能載入 Asia/Taipei
)

var taipei = mustLoad("Asia/Taipei")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// TodayTaipei 回傳 now 在 Asia/Taipei 時區的日期（2006-01-02）。
func TodayTaipei(now time.Time) string {
	return now.In(taipei).Format("2006-01-02")
}

// Taipei 回傳 Asia/Taipei 時區。
func Taipei() *time.Location { return taipei }
