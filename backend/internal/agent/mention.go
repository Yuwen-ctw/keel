package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/agent/refs"
	"keel/internal/chat"
	"keel/internal/diet"
	"keel/internal/platform/apperr"
)

// foodBrief 是使用者訊息引用的食品中，送給模型所需的欄位（不含營養素：引用時營養由程式依 food_id 與用量計算）。
// Gone 表示食品已不可見：已封存。已不存在或看不到的食品不在 loadFoodBriefs 的結果中，foodRefLines 同樣視為已不存在。
type foodBrief struct {
	ID         uuid.UUID
	Name       string
	Brand      string
	Owner      string // me（我的食品）或 tfda（衛福部）
	BaseAmount string
	BaseUnit   string
	Units      []diet.Unit
	Gone       bool
}

// mentionIDs 回傳 ms 中不重複的食品 id，依首次出現順序。
func mentionIDs(ms []chat.Mention) []uuid.UUID {
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, m := range ms {
		if !seen[m.FoodID] {
			seen[m.FoodID] = true
			ids = append(ids, m.FoodID)
		}
	}
	return ids
}

// loadFoodBriefs 讀出使用者看得到的食品（自己的與衛福部的，RLS 決定），已封存的 Gone 為 true；看不到的 id 不在結果中。
func loadFoodBriefs(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]foodBrief, error) {
	out := map[uuid.UUID]foodBrief{}
	if len(ids) == 0 {
		return out, nil
	}
	err := func() error {
		rows, err := tx.Query(ctx, `SELECT id, name, brand, user_id IS NULL, base_amount::text, base_unit, status = 'archived'
		FROM diet.foods WHERE id = ANY($1)`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b foodBrief
			var tfda bool
			if err := rows.Scan(&b.ID, &b.Name, &b.Brand, &tfda, &b.BaseAmount, &b.BaseUnit, &b.Gone); err != nil {
				return err
			}
			b.Owner = "me"
			if tfda {
				b.Owner = "tfda"
			}
			out[b.ID] = b
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	urows, err := tx.Query(ctx, `SELECT food_id, name, amount::text FROM diet.food_units WHERE food_id = ANY($1) ORDER BY food_id, name`, ids)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var id uuid.UUID
		var name, amount string
		if err := urows.Scan(&id, &name, &amount); err != nil {
			return nil, err
		}
		b, ok := out[id]
		if !ok {
			continue
		}
		a, err := decimal.NewFromString(amount)
		if err != nil {
			return nil, err
		}
		b.Units = append(b.Units, diet.Unit{Name: name, Amount: a})
		out[id] = b
	}
	return out, urows.Err()
}

// checkMentions 檢查訊息中引用的食品都看得到且未封存；否則回 invalid（field 為 text），列出第一個失效的引用。
func checkMentions(ctx context.Context, tx pgx.Tx, text string) error {
	ms := chat.ParseMentions(text)
	if len(ms) == 0 {
		return nil
	}
	foods, err := loadFoodBriefs(ctx, tx, mentionIDs(ms))
	if err != nil {
		return err
	}
	for _, m := range ms {
		if b, ok := foods[m.FoodID]; !ok || b.Gone {
			return apperr.Invalid("text", "引用的食品已不存在："+m.Text)
		}
	}
	return nil
}

// foodRefLines 是訊息後附上的系統資料「引用食品：」，每個引用的食品一行，同一食品只列一次，依首次出現順序；沒有引用時回空字串。
// 一行為「代號｜名稱｜品牌｜我的食品或衛福部｜基準 100 ml｜單位 ml、瓶（1 瓶 = 400 ml）」，自己的食品與衛福部食品同一種格式；
// 食品已封存時為「代號｜（已不存在）」；code 回空字串表示沒有代號可用（食品已從資料庫移除或目前看不到，不在 loadFoodBriefs 的結果中），該行為「（已不存在）｜顯示文字」。code 把食品 id 換成要輸出的字串（對話代號，或歷史用的 UUID 由 encodeHistory 再換成代號）。
func foodRefLines(ms []chat.Mention, foods map[uuid.UUID]foodBrief, code func(uuid.UUID) string) string {
	ids := mentionIDs(ms)
	if len(ids) == 0 {
		return ""
	}
	lines := make([]string, 0, len(ids)+1)
	lines = append(lines, "引用食品：")
	texts := map[uuid.UUID]string{}
	for _, m := range ms {
		if _, seen := texts[m.FoodID]; !seen {
			texts[m.FoodID] = m.Text
		}
	}
	for _, id := range ids {
		b, ok := foods[id]
		if c := code(id); c == "" {
			lines = append(lines, "（已不存在）｜"+itemText(texts[id]))
			continue
		} else if !ok || b.Gone {
			lines = append(lines, c+"｜（已不存在）")
			continue
		}
		owner := "我的食品"
		if b.Owner == "tfda" {
			owner = "衛福部"
		}
		units := []string{itemText(b.BaseUnit)}
		for _, u := range b.Units {
			n := itemText(u.Name)
			units = append(units, fmt.Sprintf("%s（1 %s = %s %s）", n, n, u.Amount.String(), itemText(b.BaseUnit)))
		}
		lines = append(lines, strings.Join([]string{
			code(id), itemText(b.Name), itemText(b.Brand), owner,
			"基準 " + trimDecimal(b.BaseAmount) + " " + itemText(b.BaseUnit),
			"單位 " + strings.Join(units, "、"),
		}, "｜"))
	}
	return strings.Join(lines, "\n")
}

// encodeTurnText 把本輪使用者文字中標記內的 UUID 換成本對話的食品代號（記為已輸出），其他文字照原樣；
// 另回傳該輪的「引用食品：」各行（沒有引用時為空）。
func encodeTurnText(ctx context.Context, tx pgx.Tx, reg *refs.Registry, text string) (string, string, error) {
	ms := chat.ParseMentions(text)
	ids := mentionIDs(ms)
	if len(ids) == 0 {
		return text, "", nil
	}
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = id.String()
	}
	v, err := reg.Encode(ctx, tx, strs)
	if err != nil {
		return "", "", err
	}
	list, err := codeList(v, len(ids))
	if err != nil {
		return "", "", err
	}
	codes := make(map[uuid.UUID]string, len(ids))
	for i, id := range ids {
		codes[id] = list[i]
	}
	foods, err := loadFoodBriefs(ctx, tx, ids)
	if err != nil {
		return "", "", err
	}
	out := chat.ReplaceMentions(text, func(m chat.Mention) string {
		return "[" + m.Text + "](food:" + codes[m.FoodID] + ")"
	})
	return out, foodRefLines(ms, foods, func(id uuid.UUID) string { return codes[id] }), nil
}
