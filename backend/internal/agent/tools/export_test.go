package tools

// SetMaxPivotCells 暫時調整 pivot 工具的格數上限，回傳還原函式。
func SetMaxPivotCells(n int) (restore func()) {
	old := maxPivotCells
	maxPivotCells = n
	return func() { maxPivotCells = old }
}

// DraftCreateGuidance 回傳 create_draft 的說明文字，供外部測試套件檢查。
func DraftCreateGuidance() string { return draftCreateGuidance }

// BalanceGuidance 回傳餘額快照的共用說明，供外部測試套件檢查。
func BalanceGuidance() string { return balanceGuidance }

// RecordQuery 供測試直接記錄一筆查詢。
func (tb *Toolbox) RecordQuery(name string, args, result any) { tb.recordQuery(name, args, result) }

// IsWriteTool、IsQueryTool 供測試檢查工具分類。
func IsWriteTool(name string) bool { return writeTools[name] }
func IsQueryTool(name string) bool { return queryTools[name] }
