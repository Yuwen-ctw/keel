package db

import "strings"

// LikeContains 把關鍵字轉成 ILIKE 的部分比對樣式（搭配 ESCAPE '\'），% _ \ 視為一般字元；空字串回傳空字串，表示不篩選。
func LikeContains(kw string) string {
	if kw == "" {
		return ""
	}
	r := strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(kw) + "%"
}
