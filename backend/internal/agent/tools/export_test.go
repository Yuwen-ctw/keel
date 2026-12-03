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
