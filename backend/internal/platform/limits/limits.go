// Package limits 集中所有資源上限：每個上限只在這裡定義一次，
// 驗證、錯誤訊息、工具說明與文件都引用同一個常數。
package limits

import (
	"strconv"
	"strings"
)

const (
	EventLines    = 200  // 單一事件所有明細（含修改項目）的合計上限
	SettingsOps   = 20   // 一份設定變更草稿的 ops 上限
	SearchRecords = 100  // search_records 每次最多回傳的筆數
	ListMembers   = 1000 // 一份清單（L 代號）最多的成員數
	ListPageRows  = 300  // 清單每頁的列數
	BatchLines    = 1000 // 單一批次修改最多的明細數
	ReplyLLMCalls = 20   // 一次回覆最多的模型呼叫次數
)

// Format 以千分位格式化上限數字，供文件與說明文字使用（1000 → "1,000"）。
func Format(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
