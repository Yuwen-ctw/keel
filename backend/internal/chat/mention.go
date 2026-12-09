package chat

import (
	"regexp"

	"github.com/google/uuid"
)

// Mention 是使用者訊息中的一個食品引用標記 [顯示文字](food:UUID)。
type Mention struct {
	Text   string    // 顯示文字（插入當下的「名稱 · 品牌」）
	FoodID uuid.UUID // 食品 id
}

// mentionRe 是引用標記的正規式；前端 lib/mention.ts 使用同一個式子，共用案例在 testdata/mentions.json。
var mentionRe = regexp.MustCompile(`\[([^\[\]\n]{1,100})\]\(food:([0-9a-f-]{36})\)`)

// ParseMentions 依出現順序回傳訊息中的引用標記（同一食品多次引用就列多次）。UUID 解析失敗的標記照一般文字，略過。
func ParseMentions(s string) []Mention {
	var out []Mention
	ReplaceMentions(s, func(m Mention) string {
		out = append(out, m)
		return ""
	})
	return out
}

// ReplaceMentions 把訊息中每個引用標記換成 f 的回傳值，其餘文字（含 UUID 不合法的標記）照原樣。
func ReplaceMentions(s string, f func(Mention) string) string {
	return mentionRe.ReplaceAllStringFunc(s, func(raw string) string {
		sub := mentionRe.FindStringSubmatch(raw)
		id, err := uuid.Parse(sub[2])
		if err != nil {
			return raw
		}
		return f(Mention{Text: sub[1], FoodID: id})
	})
}

// PlainText 把訊息中的引用標記換成顯示文字，供只顯示純文字的地方使用（標題、通知等）。
func PlainText(s string) string {
	return ReplaceMentions(s, func(m Mention) string { return m.Text })
}
