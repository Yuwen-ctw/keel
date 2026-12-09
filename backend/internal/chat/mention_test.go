package chat_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"

	"keel/internal/chat"
)

// mentionCase 是 testdata/mentions.json 的一個案例；前端 lib/mention.test.ts 讀同一個檔案。
type mentionCase struct {
	Name     string `json:"name"`
	Input    string `json:"input"`
	Mentions []struct {
		Text   string    `json:"text"`
		FoodID uuid.UUID `json:"food_id"`
	} `json:"mentions"`
	Plain string `json:"plain"`
}

func loadMentionCases(t *testing.T) []mentionCase {
	t.Helper()
	b, err := os.ReadFile("testdata/mentions.json")
	if err != nil {
		t.Fatalf("讀取案例：%v", err)
	}
	var f struct {
		Cases []mentionCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil || len(f.Cases) == 0 {
		t.Fatalf("解析案例：%v（%d 筆）", err, len(f.Cases))
	}
	return f.Cases
}

// 解析結果依出現順序，含全形括號、換行、超過 100 字與不合法 UUID 的案例。
func TestParseMentions(t *testing.T) {
	for _, c := range loadMentionCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			got := chat.ParseMentions(c.Input)
			if len(got) != len(c.Mentions) {
				t.Fatalf("got %+v, want %+v", got, c.Mentions)
			}
			for i, m := range c.Mentions {
				if got[i].Text != m.Text || got[i].FoodID != m.FoodID {
					t.Fatalf("[%d] got %+v, want %+v", i, got[i], m)
				}
			}
		})
	}
}

// 標記換成顯示文字，其餘文字照原樣。
func TestPlainText(t *testing.T) {
	for _, c := range loadMentionCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			if got := chat.PlainText(c.Input); got != c.Plain {
				t.Fatalf("got %q, want %q", got, c.Plain)
			}
		})
	}
}
