// Package refs 是 AI 對話的記錄代號登錄：工具輸出時把 UUID 換成短代號，工具輸入時把代號換回 UUID。
//
// 使用者層級代號（分類 c、帳戶 a、標的 i）為前綴加上該記錄的 ref_no，跨對話固定；
// 對話層級代號（e、x、m、f、p、L、r）在本對話內依前綴各自流水配發，存於 chat.ref_codes 與 chat.ref_lists。
// 只接受已輸出給模型的代號：對話代號表的 shown 欄位，或系統提示列出的分類與帳戶（PreShow）。
package refs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/platform/apperr"
)

// Kind 是代號的種類，即代號前綴。
type Kind string

const (
	Category   Kind = "c" // 分類（使用者層級）
	Account    Kind = "a" // 帳戶（使用者層級）
	Instrument Kind = "i" // 標的（使用者層級）
	Event      Kind = "e" // 事件
	Line       Kind = "x" // 財務明細
	Meal       Kind = "m" // 飲食紀錄
	Food       Kind = "f" // 食品
	Attachment Kind = "p" // 附件
	List       Kind = "L" // 清單
	Record     Kind = "r" // 分類不到種類的記錄
	AnyKind    Kind = "*" // Resolve 的 want：任何種類（多型 ID 欄位）
)

// kindNames 是錯誤訊息中的種類名稱。
var kindNames = map[Kind]string{
	Category: "分類", Account: "帳戶", Instrument: "標的", Event: "事件", Line: "財務明細",
	Meal: "飲食紀錄", Food: "食品", Attachment: "附件", List: "清單", Record: "記錄",
}

// userLevel 是使用者層級代號的種類與對應資料表。
var userLevel = map[Kind]string{
	Category:   "finance.categories",
	Account:    "finance.accounts",
	Instrument: "finance.instruments",
}

// 對外錯誤訊息（與規格一字不差）。
const (
	msgUseCode  = "請使用代號"
	msgNotFound = "代號不存在"
	msgNotShown = "這些代號尚未查看"
	// msgListNotRecord 是記錄 ID 欄位收到清單代號時的訊息。
	msgListNotRecord = "清單代號不是記錄代號，只能用於清單參數"
)

// Registry 是一個對話的代號登錄。不保存代號對照，每次都查資料庫，所以同一對話的多個 Registry 結果一致。
type Registry struct {
	conv, user uuid.UUID
	preShown   map[string]bool // 系統提示列出的分類、帳戶代號，視為已輸出
}

// New 建立對話 convID 的代號登錄。所有方法的交易都必須已設定 app.user_id 為 userID。
func New(convID, userID uuid.UUID) *Registry {
	return &Registry{conv: convID, user: userID, preShown: map[string]bool{}}
}

// PreShow 標記系統提示列出的代號（未封存的分類與帳戶）為已輸出；這些代號不寫入對話代號表。
func (r *Registry) PreShow(codes ...string) {
	for _, c := range codes {
		r.preShown[c] = true
	}
}

// Encode 把 v 序列化為 JSON 後走訪，整個字串值或整個物件鍵為 UUID 者換成代號並記為已輸出；
// 字串中夾帶的 UUID 與 nil UUID 不動。分類不到種類的 UUID 配發 r 代號。回傳的值可再序列化為 JSON。
// 同一物件的兩個鍵換成代號後相同時回錯誤（見 walk）。
func (r *Registry) Encode(ctx context.Context, tx pgx.Tx, v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // 保留數字原樣（金額等不經 float64）
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	if _, err := walk(tree, func(s string) string {
		if id, ok := wholeUUID(s); ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
		return s
	}); err != nil {
		return nil, err
	}
	codes, err := r.assign(ctx, tx, ids, true)
	if err != nil {
		return nil, err
	}
	return walk(tree, func(s string) string {
		if id, ok := wholeUUID(s); ok {
			return codes[id]
		}
		return s
	})
}

var uuidInText = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)

// EncodeText 把舊歷史文字中的 UUID 子字串換成代號並記為已輸出（只用於既有對話轉換）；
// 查不到種類、本對話也沒有代號的 UUID 原樣保留。
func (r *Registry) EncodeText(ctx context.Context, tx pgx.Tx, s string) (string, error) {
	out, err := r.EncodeTexts(ctx, tx, []string{s})
	if err != nil {
		return "", err
	}
	return out[0], nil
}

// EncodeTexts 同 EncodeText，一次處理多段文字：依文字順序與出現順序配發，只鎖一次對話列；
// 文字中沒有 UUID 時不查資料庫。
func (r *Registry) EncodeTexts(ctx context.Context, tx pgx.Tx, ss []string) ([]string, error) {
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, s := range ss {
		for _, m := range uuidInText.FindAllString(s, -1) {
			if id, err := uuid.Parse(m); err == nil && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	codes, err := r.assign(ctx, tx, ids, false)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = uuidInText.ReplaceAllStringFunc(s, func(m string) string {
			if id, err := uuid.Parse(m); err == nil && codes[id] != "" {
				return codes[id]
			}
			return m
		})
	}
	return out, nil
}

// UserCodes 回傳 ids 中分類、帳戶、標的的使用者層級代號（前綴加 ref_no），不寫入對話代號表、不鎖對話列；
// 其他種類與查不到的 UUID 不在結果中。用於系統提示的清單（之後以 PreShow 標記為已輸出）。
func UserCodes(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	codes := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return codes, nil
	}
	found, err := classify(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for id, c := range found {
		if _, ok := userLevel[c.kind]; ok {
			codes[id] = string(c.kind) + strconv.Itoa(c.refNo)
		}
	}
	return codes, nil
}

// Resolve 把代號換回 UUID。want 為欄位要求的種類，AnyKind 不檢查種類。
// 錯誤為 apperr.Invalid，Field 留空由呼叫端填入欄位路徑。
// 清單代號（L）沒有對應的 UUID，不經 Resolve：清單參數改用 ListPage、ExpandSelection。
// want 為 List 是呼叫端誤用，回一般錯誤；記錄 ID 欄位收到 L 代號回 invalid。
func (r *Registry) Resolve(ctx context.Context, tx pgx.Tx, code string, want Kind) (uuid.UUID, error) {
	if want == List {
		return uuid.Nil, errors.New("refs: 清單代號請用 ListPage 或 ExpandSelection")
	}
	code = strings.TrimSpace(code)
	if _, err := uuid.Parse(code); err == nil {
		return uuid.Nil, apperr.Invalid("", msgUseCode)
	}
	kind, n, ok := parseCode(code)
	if !ok {
		return uuid.Nil, apperr.Invalid("", msgNotFound)
	}
	if kind == List && want == AnyKind {
		return uuid.Nil, apperr.Invalid("", msgListNotRecord)
	}
	if want != AnyKind && kind != want {
		return uuid.Nil, apperr.Invalid("", "代號種類不符，應為"+kindNames[want])
	}
	var target uuid.UUID
	var shown bool
	if table, ok := userLevel[kind]; ok {
		err := tx.QueryRow(ctx, `SELECT id FROM `+table+` WHERE user_id = $1 AND ref_no = $2`, r.user, n).Scan(&target)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, apperr.Invalid("", msgNotFound)
		} else if err != nil {
			return uuid.Nil, err
		}
		if r.preShown[code] {
			return target, nil
		}
		err = tx.QueryRow(ctx, `SELECT shown FROM chat.ref_codes WHERE conversation_id = $1 AND code = $2`, r.conv, code).Scan(&shown)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, err
		}
	} else {
		err := tx.QueryRow(ctx, `SELECT target, shown FROM chat.ref_codes WHERE conversation_id = $1 AND code = $2`, r.conv, code).Scan(&target, &shown)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, apperr.Invalid("", msgNotFound)
		} else if err != nil {
			return uuid.Nil, err
		}
	}
	if !shown {
		return uuid.Nil, apperr.Invalid("", msgNotShown)
	}
	return target, nil
}

// assign 為 ids 取得代號並記為已輸出：本對話已有代號者沿用（優先非清單成員的代號），
// 其餘依種類配發；分類不到種類者 allocUnknown 時配發 r 代號，否則不列入結果。
func (r *Registry) assign(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, allocUnknown bool) (map[uuid.UUID]string, error) {
	codes := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return codes, nil
	}
	// 鎖住對話列：同一對話的配發依序進行，鎖內讀到的已有代號與最大號都是最新的。
	if err := r.lock(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx,
		`SELECT DISTINCT ON (target) target, code, shown FROM chat.ref_codes
		 WHERE conversation_id = $1 AND target = ANY($2)
		 ORDER BY target, list_code IS NOT NULL, created_at, code`, r.conv, ids)
	if err != nil {
		return nil, err
	}
	var hidden []string
	for rows.Next() {
		var id uuid.UUID
		var code string
		var shown bool
		if err := rows.Scan(&id, &code, &shown); err != nil {
			rows.Close()
			return nil, err
		}
		codes[id] = code
		if !shown {
			hidden = append(hidden, code)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(hidden) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE chat.ref_codes SET shown = true WHERE conversation_id = $1 AND code = ANY($2)`, r.conv, hidden); err != nil {
			return nil, err
		}
	}

	var missing []uuid.UUID
	for _, id := range ids {
		if _, ok := codes[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return codes, nil
	}
	found, err := classify(ctx, tx, missing)
	if err != nil {
		return nil, err
	}
	var next map[Kind]int
	var newCodes, newKinds []string
	var newTargets []uuid.UUID
	for _, id := range missing {
		c, ok := found[id]
		if !ok {
			if !allocUnknown {
				continue
			}
			c.kind = Record
		}
		var code string
		if _, user := userLevel[c.kind]; user {
			code = string(c.kind) + strconv.Itoa(c.refNo)
		} else {
			if next == nil {
				if next, err = r.maxNumbers(ctx, tx); err != nil {
					return nil, err
				}
			}
			next[c.kind]++
			code = string(c.kind) + strconv.Itoa(next[c.kind])
		}
		codes[id] = code
		newCodes = append(newCodes, code)
		newKinds = append(newKinds, string(c.kind))
		newTargets = append(newTargets, id)
	}
	if len(newCodes) > 0 {
		// 使用者層級代號的列只記錄「本對話已輸出」。鎖內已確認這些 UUID 沒有代號，
		// 所以不加 ON CONFLICT：代號重複代表配發出錯，應失敗而不是靜默對到別筆。
		_, err := tx.Exec(ctx,
			`INSERT INTO chat.ref_codes (conversation_id, user_id, code, kind, target, shown)
			 SELECT $1, $2, u.code, u.kind, u.target, true FROM unnest($3::text[], $4::text[], $5::uuid[]) AS u(code, kind, target)`,
			r.conv, r.user, newCodes, newKinds, newTargets)
		if err != nil {
			return nil, err
		}
	}
	return codes, nil
}

// lock 以 FOR UPDATE 鎖住對話列，交易結束時釋放。
func (r *Registry) lock(ctx context.Context, tx pgx.Tx) error {
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM chat.conversations WHERE id = $1 FOR UPDATE`, r.conv).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound("找不到對話")
	}
	return err
}

// maxNumbers 回傳本對話各對話層級前綴目前的最大號；使用者層級（c、a、i）的列不參與。須在 lock 之後呼叫。
func (r *Registry) maxNumbers(ctx context.Context, tx pgx.Tx) (map[Kind]int, error) {
	rows, err := tx.Query(ctx,
		`SELECT kind, max(substr(code, 2)::int) FROM chat.ref_codes
		 WHERE conversation_id = $1 AND kind NOT IN ('c', 'a', 'i') GROUP BY kind
		 UNION ALL
		 SELECT 'L', coalesce(max(substr(code, 2)::int), 0) FROM chat.ref_lists WHERE conversation_id = $1`, r.conv)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	next := map[Kind]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		next[Kind(k)] = n
	}
	return next, rows.Err()
}

// parseCode 拆出代號的種類與號碼；號碼為不帶前導零的正整數。
func parseCode(code string) (Kind, int, bool) {
	if len(code) < 2 {
		return "", 0, false
	}
	k := Kind(code[:1])
	if _, ok := kindNames[k]; !ok {
		return "", 0, false
	}
	n, err := strconv.Atoi(code[1:])
	if err != nil || n < 1 || strconv.Itoa(n) != code[1:] {
		return "", 0, false
	}
	return k, n, true
}

// wholeUUID 判斷整個字串是否為標準格式（36 字元）的 UUID；nil UUID 不是記錄 ID，不算。
func wholeUUID(s string) (uuid.UUID, bool) {
	if len(s) != 36 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(s)
	return id, err == nil && id != uuid.Nil
}

// walk 走訪 JSON 樹，以 f 的結果取代每個字串值與物件鍵；物件依鍵名排序走訪（先鍵後值），配發順序因此固定。
// 同一物件中兩個鍵取代後相同（例如大小寫不同的同一 UUID，或 UUID 換成的代號與既有的字面鍵相同）時回錯誤，
// 不讓其中一個值被靜默覆蓋。這是工具輸出形狀的程式錯誤（非模型輸入造成），所以不是 apperr。
func walk(v any, f func(string) string) (any, error) {
	switch t := v.(type) {
	case string:
		return f(t), nil
	case []any:
		for i := range t {
			w, err := walk(t[i], f)
			if err != nil {
				return nil, err
			}
			t[i] = w
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for _, k := range slices.Sorted(maps.Keys(t)) {
			nk := f(k)
			if _, dup := out[nk]; dup {
				return nil, fmt.Errorf("refs: 物件鍵換成代號後重複（%s）", nk)
			}
			w, err := walk(t[k], f)
			if err != nil {
				return nil, err
			}
			out[nk] = w
		}
		return out, nil
	}
	return v, nil
}

// errKind 用於程式內部的種類誤用（非模型輸入造成）。
func errKind(k Kind) error { return fmt.Errorf("refs: 不支援的清單種類 %q", k) }
