// Package version 保存建置時以 -ldflags -X 寫入的版本資訊；本機開發未設定時為空字串。
package version

// Commit 是建置來源的 git commit（短格式，有未 commit 變更時帶 -dirty）。
var Commit string

// BuiltAt 是建置日期（Asia/Taipei，YYYY-MM-DD）。
var BuiltAt string

// Info 回傳公開的版本資訊；未設定的欄位為空字串。
func Info() map[string]string {
	return map[string]string{"commit": Commit, "built_at": BuiltAt}
}
