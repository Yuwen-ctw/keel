// Package metrics 管理使用者自訂的指標（ratio）與報表（report）定義並計算其數值。
//
// 定義由「項（Term）」組成，每一項是一個有正負號的篩選加總；計算時一律從明細即時重算，
// 所以修改定義會立即反映到所有歷史期間。
package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// Source 是一項加總的資料來源。
type Source string

const (
	SourceIncome     Source = "income"
	SourceExpense    Source = "expense"
	SourceTransferIn Source = "transfer_in"
)

const (
	KindRatio  = "ratio"
	KindReport = "report"

	NatureConsumption  = "consumption"
	NatureBusinessCost = "business_cost"
)

// Filter 限定一項加總要計入的明細；空的欄位代表不限制。
type Filter struct {
	CategoryIDs []uuid.UUID `json:"category_ids"` // income/expense：resolve 後比對，大類包含其子類
	TagIDs      []uuid.UUID `json:"tag_ids"`      // expense：含任一標籤
	Natures     []string    `json:"natures"`      // expense：effective_nature 屬於其中之一
	AccountIDs  []uuid.UUID `json:"account_ids"`  // income：入帳帳戶；transfer_in：轉入帳戶
}

// Term 是一個有正負號的篩選加總。
type Term struct {
	Sign   int    `json:"sign"` // +1 | -1
	Source Source `json:"source"`
	Filter Filter `json:"filter"`
}

// Item 是報表中的一列。
type Item struct {
	Name  string `json:"name"`
	Terms []Term `json:"terms"`
}

// Definition 是一個指標或報表定義。
type Definition struct {
	ID          uuid.UUID `json:"id"`
	Kind        string    `json:"kind"` // ratio | report
	Name        string    `json:"name"`
	Year        *int      `json:"year"` // 只有 report 可設定
	Numerator   []Term    `json:"numerator"`
	Denominator []Term    `json:"denominator"`
	Items       []Item    `json:"items"`
	Status      string    `json:"status"` // active | archived
}

// spec 是存進 metric_definitions.spec 的定義內容。
type spec struct {
	Numerator   []Term `json:"numerator"`
	Denominator []Term `json:"denominator"`
	Items       []Item `json:"items"`
}

// Service 管理指標定義。
type Service struct{ Pool *pgxpool.Pool }

const cols = `id, kind, name, year, spec, status`

func scan(row pgx.Row) (Definition, error) {
	var d Definition
	var raw []byte
	if err := row.Scan(&d.ID, &d.Kind, &d.Name, &d.Year, &raw, &d.Status); err != nil {
		return d, err
	}
	var sp spec
	if err := json.Unmarshal(raw, &sp); err != nil {
		return d, err
	}
	d.Numerator, d.Denominator, d.Items = sp.Numerator, sp.Denominator, sp.Items
	return normalize(d), nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// dedupe 去除重複值並保留第一次出現的順序；nil 換成空切片。
func dedupe[T comparable](s []T) []T {
	out := make([]T, 0, len(s))
	seen := make(map[T]bool, len(s))
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func normFilter(f Filter) Filter {
	return Filter{
		CategoryIDs: dedupe(f.CategoryIDs),
		TagIDs:      dedupe(f.TagIDs),
		Natures:     dedupe(f.Natures),
		AccountIDs:  dedupe(f.AccountIDs),
	}
}

func normTerms(ts []Term) []Term {
	out := make([]Term, len(ts))
	for i, t := range ts {
		out[i] = Term{Sign: t.Sign, Source: t.Source, Filter: normFilter(t.Filter)}
	}
	return out
}

// normalize 把 nil 切片換成空切片（讓 JSON 一律輸出陣列），並去除篩選中重複的值。
func normalize(d Definition) Definition {
	d.Numerator = normTerms(d.Numerator)
	d.Denominator = normTerms(d.Denominator)
	items := make([]Item, len(d.Items))
	for i, it := range d.Items {
		items[i] = Item{Name: it.Name, Terms: normTerms(it.Terms)}
	}
	d.Items = items
	return d
}

// 定義的數量上限：計算時每一項各執行一次查詢，篩選 ID 數直接放大每筆明細的比對成本。
const (
	maxTerms     = 40 // 一個定義的項數合計（分子＋分母，或報表所有項目的項）
	maxFilterIDs = 50 // 每項篩選的分類、標籤、帳戶 ID 各自的數量（去重後）
)

func notFound() error { return apperr.NotFound("找不到此指標定義") }

func mapErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return apperr.Conflict("已有相同名稱（與年度）的指標定義")
	}
	return err
}

// validateTerm 檢查單一項的格式；資料庫參照另由 checkRefs 檢查。t 的篩選須已去重。
func validateTerm(field string, t Term) error {
	if t.Sign != 1 && t.Sign != -1 {
		return apperr.Invalid(field+".sign", "正負號只能是 1 或 -1")
	}
	f := t.Filter
	for _, c := range []struct {
		name string
		n    int
	}{{"category_ids", len(f.CategoryIDs)}, {"tag_ids", len(f.TagIDs)}, {"account_ids", len(f.AccountIDs)}} {
		if c.n > maxFilterIDs {
			return apperr.Invalid(field+".filter."+c.name, fmt.Sprintf("每項篩選最多 %d 個 ID", maxFilterIDs))
		}
	}
	switch t.Source {
	case SourceIncome:
		if len(f.TagIDs) > 0 {
			return apperr.Invalid(field+".filter.tag_ids", "收入不可依標籤篩選")
		}
		if len(f.Natures) > 0 {
			return apperr.Invalid(field+".filter.natures", "收入不可依資金性質篩選")
		}
	case SourceExpense:
		if len(f.AccountIDs) > 0 {
			return apperr.Invalid(field+".filter.account_ids", "支出不可依帳戶篩選")
		}
		for _, n := range f.Natures {
			if n != NatureConsumption && n != NatureBusinessCost {
				return apperr.Invalid(field+".filter.natures", "資金性質只能是 consumption 或 business_cost")
			}
		}
	case SourceTransferIn:
		if len(f.CategoryIDs) > 0 {
			return apperr.Invalid(field+".filter.category_ids", "轉入不可依分類篩選")
		}
		if len(f.TagIDs) > 0 {
			return apperr.Invalid(field+".filter.tag_ids", "轉入不可依標籤篩選")
		}
		if len(f.Natures) > 0 {
			return apperr.Invalid(field+".filter.natures", "轉入不可依資金性質篩選")
		}
		if len(f.AccountIDs) == 0 {
			return apperr.Invalid(field+".filter.account_ids", "轉入必須指定轉入帳戶")
		}
	default:
		return apperr.Invalid(field+".source", "資料來源只能是 income、expense 或 transfer_in")
	}
	return nil
}

func validateTerms(field string, ts []Term, required bool) error {
	if required && len(ts) == 0 {
		return apperr.Invalid(field, "至少需要一項")
	}
	for i, t := range ts {
		if err := validateTerm(fmt.Sprintf("%s[%d]", field, i), t); err != nil {
			return err
		}
	}
	return nil
}

// validate 檢查定義格式並回傳整理後的定義（名稱去除前後空白、篩選去重）。
func validate(d Definition) (Definition, error) {
	d = normalize(d)
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" {
		return d, apperr.Invalid("name", "名稱不得為空")
	}
	if utf8.RuneCountInString(d.Name) > 50 {
		return d, apperr.Invalid("name", "名稱長度不得超過 50 字")
	}
	switch d.Kind {
	case KindRatio:
		if d.Year != nil {
			return d, apperr.Invalid("year", "只有報表可以設定年度")
		}
		if len(d.Items) > 0 {
			return d, apperr.Invalid("items", "比率指標不可設定報表項目")
		}
		if err := validateTerms("numerator", d.Numerator, true); err != nil {
			return d, err
		}
		if err := validateTerms("denominator", d.Denominator, true); err != nil {
			return d, err
		}
	case KindReport:
		if d.Year != nil && (*d.Year < 1900 || *d.Year > 9999) {
			return d, apperr.Invalid("year", "年度不正確")
		}
		if len(d.Numerator) > 0 || len(d.Denominator) > 0 {
			return d, apperr.Invalid("numerator", "報表不可設定分子或分母")
		}
		if len(d.Items) == 0 {
			return d, apperr.Invalid("items", "報表至少需要一個項目")
		}
		seen := map[string]bool{}
		for i := range d.Items {
			field := fmt.Sprintf("items[%d]", i)
			name := strings.TrimSpace(d.Items[i].Name)
			if name == "" {
				return d, apperr.Invalid(field+".name", "項目名稱不得為空")
			}
			if utf8.RuneCountInString(name) > 50 {
				return d, apperr.Invalid(field+".name", "項目名稱長度不得超過 50 字")
			}
			if seen[name] {
				return d, apperr.Invalid(field+".name", "項目名稱不得重複")
			}
			seen[name] = true
			d.Items[i].Name = name
			if err := validateTerms(field+".terms", d.Items[i].Terms, true); err != nil {
				return d, err
			}
		}
	default:
		return d, apperr.Invalid("kind", "定義類型只能是 ratio 或 report")
	}
	if n := len(allTerms(d)); n > maxTerms {
		return d, apperr.Invalid("terms", fmt.Sprintf("一個定義最多 %d 項，目前 %d 項", maxTerms, n))
	}
	return d, nil
}

type termRef struct {
	field string
	term  Term
}

func allTerms(d Definition) []termRef {
	var out []termRef
	for i, t := range d.Numerator {
		out = append(out, termRef{fmt.Sprintf("numerator[%d]", i), t})
	}
	for i, t := range d.Denominator {
		out = append(out, termRef{fmt.Sprintf("denominator[%d]", i), t})
	}
	for i, it := range d.Items {
		for j, t := range it.Terms {
			out = append(out, termRef{fmt.Sprintf("items[%d].terms[%d]", i, j), t})
		}
	}
	return out
}

// checkRefs 確認篩選中的 ID 存在（RLS 下只看得到自己的資料）且種類正確。
// 已封存或已合併的分類仍可引用，計算時依合併後的目標歸併。
func checkRefs(ctx context.Context, tx pgx.Tx, d Definition) error {
	var catIDs, acctIDs []uuid.UUID
	terms := allTerms(d)
	for _, r := range terms {
		catIDs = append(catIDs, r.term.Filter.CategoryIDs...)
		catIDs = append(catIDs, r.term.Filter.TagIDs...)
		acctIDs = append(acctIDs, r.term.Filter.AccountIDs...)
	}
	kinds := map[uuid.UUID]string{}
	if len(catIDs) > 0 {
		rows, err := tx.Query(ctx, `SELECT id, kind FROM finance.categories WHERE id = ANY($1)`, catIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			var k string
			if err := rows.Scan(&id, &k); err != nil {
				rows.Close()
				return err
			}
			kinds[id] = k
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	accts := map[uuid.UUID]bool{}
	if len(acctIDs) > 0 {
		rows, err := tx.Query(ctx, `SELECT id FROM finance.accounts WHERE id = ANY($1)`, acctIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			accts[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for _, r := range terms {
		f := r.term.Filter
		for _, id := range f.CategoryIDs {
			if kinds[id] != string(r.term.Source) {
				return apperr.Invalid(r.field+".filter.category_ids", "分類不存在或與資料來源不符")
			}
		}
		for _, id := range f.TagIDs {
			if kinds[id] != "tag" {
				return apperr.Invalid(r.field+".filter.tag_ids", "標籤不存在")
			}
		}
		for _, id := range f.AccountIDs {
			if !accts[id] {
				return apperr.Invalid(r.field+".filter.account_ids", "帳戶不存在")
			}
		}
	}
	return nil
}

func specJSON(d Definition) []byte {
	b, _ := json.Marshal(spec{Numerator: d.Numerator, Denominator: d.Denominator, Items: d.Items})
	return b
}

func logChange(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, action string, before, after *Definition) error {
	var b, a []byte
	if before != nil {
		b, _ = json.Marshal(before)
	}
	if after != nil {
		a, _ = json.Marshal(after)
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO analytics.metric_definition_changes (user_id, definition_id, action, before, after) VALUES ($1,$2,$3,$4,$5)`,
		uid, id, action, b, a)
	return err
}

func load(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Definition, error) {
	q := `SELECT ` + cols + ` FROM analytics.metric_definitions WHERE id=$1`
	if lock {
		q += ` FOR UPDATE`
	}
	d, err := scan(tx.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, notFound()
	}
	return d, err
}

func insert(ctx context.Context, tx pgx.Tx, uid uuid.UUID, d Definition) (Definition, error) {
	out, err := scan(tx.QueryRow(ctx,
		`INSERT INTO analytics.metric_definitions (user_id, kind, name, year, spec) VALUES ($1,$2,$3,$4,$5) RETURNING `+cols,
		uid, d.Kind, d.Name, d.Year, specJSON(d)))
	if err != nil {
		return out, mapErr(err)
	}
	return out, logChange(ctx, tx, uid, out.ID, "create", nil, &out)
}

// Create 新增定義（status 一律為 active）。
func (s *Service) Create(ctx context.Context, uid uuid.UUID, d Definition) (Definition, error) {
	var out Definition
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = CreateTx(ctx, tx, uid, d)
		return err
	})
	return out, err
}

// CreateTx 在呼叫端的交易內新增定義；tx 須已設定 app.user_id。
func CreateTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, d Definition) (Definition, error) {
	d, err := validate(d)
	if err != nil {
		return Definition{}, err
	}
	if err := checkRefs(ctx, tx, d); err != nil {
		return Definition{}, err
	}
	return insert(ctx, tx, uid, d)
}

// Update 以 d 取代定義內容；類型不可變更（d.Kind 空白時沿用原類型），已封存的定義不可修改。
func (s *Service) Update(ctx context.Context, uid, id uuid.UUID, d Definition) (Definition, error) {
	var out Definition
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = UpdateTx(ctx, tx, uid, id, d)
		return err
	})
	return out, err
}

// UpdateTx 在呼叫端的交易內修改定義；tx 須已設定 app.user_id。
func UpdateTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, d Definition) (Definition, error) {
	cur, err := load(ctx, tx, id, true)
	if err != nil {
		return Definition{}, err
	}
	if cur.Status == "archived" {
		return Definition{}, apperr.Conflict("已封存的指標定義不可修改")
	}
	if d.Kind == "" {
		d.Kind = cur.Kind
	}
	if d.Kind != cur.Kind {
		return Definition{}, apperr.Invalid("kind", "定義類型不可變更")
	}
	d, err = validate(d)
	if err != nil {
		return Definition{}, err
	}
	if err := checkRefs(ctx, tx, d); err != nil {
		return Definition{}, err
	}
	out, err := scan(tx.QueryRow(ctx,
		`UPDATE analytics.metric_definitions SET name=$2, year=$3, spec=$4, updated_at=now() WHERE id=$1 RETURNING `+cols,
		id, d.Name, d.Year, specJSON(d)))
	if err != nil {
		return Definition{}, mapErr(err)
	}
	return out, logChange(ctx, tx, uid, id, "update", &cur, &out)
}

var errValidateRollback = errors.New("validate metric definition rollback")

// Validate 執行與 Create（d.ID 為空）或 Update（d.ID 為既有定義）相同的驗證、引用檢查與寫入，
// 最後一律 rollback，回傳整理後的定義（新建時 ID 為空）；不留下任何資料或修改紀錄。
func (s *Service) Validate(ctx context.Context, uid uuid.UUID, d Definition) (Definition, error) {
	var out Definition
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		if d.ID == uuid.Nil {
			out, err = CreateTx(ctx, tx, uid, d)
		} else {
			out, err = UpdateTx(ctx, tx, uid, d.ID, d)
		}
		if err != nil {
			return err
		}
		return errValidateRollback
	})
	if !errors.Is(err, errValidateRollback) {
		return Definition{}, err
	}
	if d.ID == uuid.Nil {
		out.ID = uuid.Nil
	}
	return out, nil
}

// Archive 封存定義；封存後仍可計算歷史數字，但不可再修改。
func (s *Service) Archive(ctx context.Context, uid, id uuid.UUID) (Definition, error) {
	var out Definition
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = ArchiveTx(ctx, tx, uid, id)
		return err
	})
	return out, err
}

// ArchiveTx 在呼叫端的交易內封存定義；tx 須已設定 app.user_id。
func ArchiveTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID) (Definition, error) {
	cur, err := load(ctx, tx, id, true)
	if err != nil {
		return Definition{}, err
	}
	if cur.Status == "archived" {
		return Definition{}, apperr.Conflict("此指標定義已封存")
	}
	out, err := scan(tx.QueryRow(ctx,
		`UPDATE analytics.metric_definitions SET status='archived', updated_at=now() WHERE id=$1 RETURNING `+cols, id))
	if err != nil {
		return Definition{}, err
	}
	return out, logChange(ctx, tx, uid, id, "archive", &cur, &out)
}

// Get 取得一個定義。
func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Definition, error) {
	var out Definition
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = GetTx(ctx, tx, id)
		return err
	})
	return out, err
}

// GetTx 在呼叫端的交易內取得一個定義；找不到回 not_found。tx 須已設定 app.user_id。
func GetTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Definition, error) {
	return load(ctx, tx, id, false)
}

// List 列出所有定義（含已封存）。使用者還沒有任何定義時，先寫入預設定義；
// 以使用者為單位的 advisory lock 確保並行的第一次 List 只會寫入一次。
func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Definition, error) {
	out := []Definition{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('metric_defaults:' || $1::text))`, uid); err != nil {
			return err
		}
		var has bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM analytics.metric_definitions)`).Scan(&has); err != nil {
			return err
		}
		if !has {
			for _, d := range defaults() {
				if _, err := insert(ctx, tx, uid, d); err != nil {
					return err
				}
			}
		}
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM analytics.metric_definitions ORDER BY created_at, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}
