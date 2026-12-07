// Package events 管理事件與草稿的生命週期；各業務模組透過 Module 介面寫入與讀取明細。
package events

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Source struct {
	Type string `json:"type"` // chat|upload|manual|import|recurring
	Ref  string `json:"ref"`
}

type Event struct {
	ID          uuid.UUID                  `json:"id"`
	Kind        string                     `json:"kind"`        // general|salary|amendment|snapshot_revision|settings_change|meal|meal_amendment|batch_edit
	Status      string                     `json:"status"`      // draft|confirmed|discarded
	OccurredOn  string                     `json:"occurred_on"` // 2006-01-02
	Source      Source                     `json:"source"`
	Note        string                     `json:"note"`
	Payload     map[string]json.RawMessage `json:"payload,omitempty"` // key 為模組名稱；List 不填
	CreatedAt   time.Time                  `json:"created_at"`
	ConfirmedAt *time.Time                 `json:"confirmed_at"`
}

// Module 是業務模組（例如 finance）掛進事件生命週期的介面。
type Module interface {
	Name() string
	// WriteDraft 先驗證輸入，再刪除該事件草稿狀態的明細並重新寫入；payload 為 nil 代表沒有明細。
	WriteDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, kind string, payload json.RawMessage) error
	// ReadDraft 讀回該事件目前的明細（未作廢者）。
	ReadDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (json.RawMessage, error)
	// Validate 在確認前呼叫。
	Validate(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev Event) error
	OnConfirm(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev Event) error
}

// ManualScoper 是 Module 的選用介面：手動新增（建立並確認）在交易內、建立草稿前檢查該模組的內容是否在允許範圍內；
// occurredOn 為事件日期，payload 為該模組的內容，沒有時為 nil。
type ManualScoper interface {
	CheckManual(ctx context.Context, tx pgx.Tx, kind, occurredOn string, payload json.RawMessage) error
}

type CreateInput struct {
	Kind       string                     `json:"kind"`
	OccurredOn string                     `json:"occurred_on"`
	Note       string                     `json:"note"`
	Source     Source                     `json:"source"`
	Payload    map[string]json.RawMessage `json:"payload"`
}

type ListFilter struct {
	Status, Kind string
	Limit        int
	// Before 為上一頁最後一筆的游標（見 Cursor）；nil 代表從最新開始。
	Before *Cursor
}

// Cursor 標示 created_at 由新到舊排序中的位置；下一頁取排在它之後的事件。
type Cursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// String 輸出 <RFC3339Nano>,<uuid>。
func (c Cursor) String() string {
	return c.CreatedAt.UTC().Format(time.RFC3339Nano) + "," + c.ID.String()
}

// ParseCursor 解析 String 輸出的游標；格式不正確回 invalid（field=before）。
func ParseCursor(s string) (*Cursor, error) {
	ts, id, ok := strings.Cut(s, ",")
	bad := apperr.Invalid("before", "before 游標格式不正確")
	if !ok {
		return nil, bad
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return nil, bad
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil, bad
	}
	return &Cursor{CreatedAt: t, ID: u}, nil
}

// CurrencyAmount 是單一幣別的金額。
type CurrencyAmount struct {
	Currency string          `json:"currency"`
	Amount   decimal.Decimal `json:"amount"`
}

// DraftSummarizer 是 Module 的選用介面：回報該使用者所有草稿事件依幣別分列的支出合計（含退款的有號合計），
// 不做匯率換算。
type DraftSummarizer interface {
	DraftExpenseTotals(ctx context.Context, tx pgx.Tx) ([]CurrencyAmount, error)
}

// TemplatePayloader 是 Module 的選用介面：把草稿讀回的明細轉成可存成週期性範本的輸入（去掉唯讀欄位）；
// 內容不能存成範本時回 invalid。
type TemplatePayloader interface {
	TemplatePayload(payload json.RawMessage) (json.RawMessage, error)
}

// DraftSummary 是尚未入帳的草稿摘要；ExpenseTotals 依幣別分列（台幣在前、其餘依代號排序），不跨幣別相加。
type DraftSummary struct {
	Count         int              `json:"count"`
	ExpenseTotals []CurrencyAmount `json:"expense_totals"`
}

type Service struct {
	Pool    *pgxpool.Pool
	Modules []Module
}

const (
	defaultLimit = 50
	maxLimit     = 200
	maxNote      = 500
	maxRef       = 200
)

var (
	validKinds = map[string]bool{"general": true, "salary": true, "amendment": true, "snapshot_revision": true, "settings_change": true,
		"meal": true, "meal_amendment": true, "batch_edit": true}
	validStatuses = map[string]bool{"draft": true, "confirmed": true, "discarded": true}
	validSources  = map[string]bool{"chat": true, "upload": true, "manual": true, "import": true, "recurring": true}
)

const cols = `id, kind, status, to_char(occurred_on, 'YYYY-MM-DD'), coalesce(source_type, ''), coalesce(source_ref, ''),
	coalesce(note, ''), created_at, confirmed_at`

func scan(row pgx.Row) (Event, error) {
	var e Event
	err := row.Scan(&e.ID, &e.Kind, &e.Status, &e.OccurredOn, &e.Source.Type, &e.Source.Ref, &e.Note, &e.CreatedAt, &e.ConfirmedAt)
	return e, err
}

func notFound() error { return apperr.NotFound("找不到此事件") }

// normalize 驗證事件本身的欄位與 payload 的模組名稱，回傳整理後的輸入。
func (s *Service) normalize(in CreateInput) (CreateInput, error) {
	if !validKinds[in.Kind] {
		return in, apperr.Invalid("kind", "事件類型不正確")
	}
	if _, err := time.Parse(time.DateOnly, in.OccurredOn); err != nil {
		return in, apperr.Invalid("occurred_on", "日期格式須為 YYYY-MM-DD")
	}
	in.Note = strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(in.Note) > maxNote {
		return in, apperr.Invalid("note", "備註不得超過 500 字")
	}
	if in.Source.Type == "" {
		in.Source.Type = "manual"
	}
	if !validSources[in.Source.Type] {
		return in, apperr.Invalid("source.type", "來源類型不正確")
	}
	if utf8.RuneCountInString(in.Source.Ref) > maxRef {
		return in, apperr.Invalid("source.ref", "來源參照不得超過 200 字")
	}
	for key := range in.Payload {
		if s.module(key) == nil {
			return in, apperr.Invalid("payload", "未知的模組")
		}
	}
	return in, nil
}

func (s *Service) module(name string) Module {
	for _, m := range s.Modules {
		if m.Name() == name {
			return m
		}
	}
	return nil
}

func nullable(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// writeAll 讓每個模組寫入自己的明細；payload 沒有該模組時傳 nil，代表清空。
func (s *Service) writeAll(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev Event, in CreateInput) error {
	for _, m := range s.Modules {
		if err := m.WriteDraft(ctx, tx, uid, ev.ID, ev.Kind, in.Payload[m.Name()]); err != nil {
			// 驗證通過後、寫入前引用的分類或食物剛好被刪除
			if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "23503" {
				return apperr.Conflict("引用的項目已被刪除，請重新整理後再試")
			}
			return err
		}
	}
	return nil
}

// fill 以各模組的 ReadDraft 填入 Payload。
func (s *Service) fill(ctx context.Context, tx pgx.Tx, ev *Event) error {
	ev.Payload = map[string]json.RawMessage{}
	for _, m := range s.Modules {
		p, err := m.ReadDraft(ctx, tx, ev.ID)
		if err != nil {
			return err
		}
		if p != nil {
			ev.Payload[m.Name()] = p
		}
	}
	return nil
}

// errRecurringSource：source.type=recurring 只能由週期性排程經 CreateDraftTx 產生，公開 API 不可指定，
// 否則可能搶先佔用範本某一期的唯一來源參照。
func errRecurringSource() error {
	return apperr.Invalid("source.type", "週期性來源只能由系統產生")
}

// CreateDraft 建立草稿（公開 API 使用）；不接受 source.type=recurring。
func (s *Service) CreateDraft(ctx context.Context, uid uuid.UUID, in CreateInput) (Event, error) {
	if in.Source.Type == "recurring" {
		return Event{}, errRecurringSource()
	}
	var out Event
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		ev, err := s.CreateDraftTx(ctx, tx, uid, in)
		out = ev
		return err
	})
	return out, err
}

// CreateDraftTx 在呼叫端的交易中建立草稿；tx 必須已設定 app.user_id 為 uid。
func (s *Service) CreateDraftTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, in CreateInput) (Event, error) {
	return s.createDraftTx(ctx, tx, uid, nil, in)
}

// createDraftTx 建立草稿；id 非 nil 時以該 ID 寫入，否則由資料庫產生。
func (s *Service) createDraftTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, id *uuid.UUID, in CreateInput) (Event, error) {
	in, err := s.normalize(in)
	if err != nil {
		return Event{}, err
	}
	ev, err := scan(tx.QueryRow(ctx,
		`INSERT INTO core.events (id, user_id, kind, status, occurred_on, source_type, source_ref, note)
		 VALUES (coalesce($7, gen_random_uuid()), $1, $2, 'draft', $3, $4, $5, $6) RETURNING `+cols,
		uid, in.Kind, in.OccurredOn, in.Source.Type, nullable(in.Source.Ref), nullable(in.Note), id))
	if err != nil {
		return Event{}, err
	}
	if err := s.writeAll(ctx, tx, uid, ev, in); err != nil {
		return Event{}, err
	}
	if err := s.fill(ctx, tx, &ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

var errCheckRollback = errors.New("check draft rollback")

// CheckDraft 執行與 CreateDraft 相同的驗證與寫入，最後一律 rollback。
func (s *Service) CheckDraft(ctx context.Context, uid uuid.UUID, in CreateInput) error {
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if _, err := s.CreateDraftTx(ctx, tx, uid, in); err != nil {
			return err
		}
		return errCheckRollback
	})
	if errors.Is(err, errCheckRollback) {
		return nil
	}
	return err
}

// lockDraft 鎖住事件列並確認仍是草稿。
func lockDraft(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM core.events WHERE id=$1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return err
	}
	if status != "draft" {
		return apperr.Conflict("只有草稿可以修改或作廢")
	}
	return nil
}

// ReplaceDraft 以新內容整份替換草稿；非草稿時回 conflict。
// 週期性排程產生的草稿一律保留原類型與來源（不論傳入的 kind 與 source）；其他草稿不接受 source.type=recurring。
func (s *Service) ReplaceDraft(ctx context.Context, uid, id uuid.UUID, in CreateInput) (Event, error) {
	var out Event
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := lockDraft(ctx, tx, id); err != nil {
			return err
		}
		// 週期性排程產生的草稿一律保留原類型與來源（type 與 ref），維持與範本期別的對應；
		// 其他草稿不能改成週期性來源。
		var kind, typ, ref string
		if err := tx.QueryRow(ctx, `SELECT kind, coalesce(source_type, ''), coalesce(source_ref, '') FROM core.events WHERE id=$1`, id).Scan(&kind, &typ, &ref); err != nil {
			return err
		}
		if typ == "recurring" {
			in.Kind, in.Source = kind, Source{Type: typ, Ref: ref}
		} else if in.Source.Type == "recurring" {
			return errRecurringSource()
		}
		in, err := s.normalize(in)
		if err != nil {
			return err
		}
		ev, err := scan(tx.QueryRow(ctx,
			`UPDATE core.events SET kind=$2, occurred_on=$3, source_type=$4, source_ref=$5, note=$6
			 WHERE id=$1 RETURNING `+cols,
			id, in.Kind, in.OccurredOn, in.Source.Type, nullable(in.Source.Ref), nullable(in.Note)))
		if err != nil {
			return err
		}
		if err := s.writeAll(ctx, tx, uid, ev, in); err != nil {
			return err
		}
		if err := s.fill(ctx, tx, &ev); err != nil {
			return err
		}
		out = ev
		return nil
	})
	return out, err
}

// Discard 作廢草稿（狀態改為 discarded，明細保留）；非草稿時回 conflict。
func (s *Service) Discard(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := lockDraft(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE core.events SET status='discarded' WHERE id=$1`, id)
		return err
	})
}

// Confirm 把草稿確認入帳：在同一個交易中鎖住事件列，填入 Payload，
// 依序呼叫所有模組的 Validate、OnConfirm，最後改為 confirmed。
// 找不到（含他人事件）回 not_found；不是草稿（含已確認、同時確認的另一方）回 conflict。
func (s *Service) Confirm(ctx context.Context, uid, id uuid.UUID) (Event, error) {
	var out Event
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		ev, err := s.confirmTx(ctx, tx, uid, id)
		out = ev
		return err
	})
	return out, err
}

type confirmingKey struct{}

// Confirming 回傳 ctx 是否在確認流程中。模組的 ReadDraft 在確認流程中被呼叫時不可改寫草稿
// （例如批次修改讀取時自動取消勾選），確認的結果必須只取決於確認前存下的內容。
func Confirming(ctx context.Context) bool {
	v, _ := ctx.Value(confirmingKey{}).(bool)
	return v
}

// confirmTx 是 Confirm 在呼叫端交易中的內容。
func (s *Service) confirmTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID) (Event, error) {
	ctx = context.WithValue(ctx, confirmingKey{}, true)
	ev, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM core.events WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, notFound()
	}
	if err != nil {
		return Event{}, err
	}
	if ev.Status != "draft" {
		return Event{}, apperr.Conflict("只有草稿可以確認")
	}
	if err := s.fill(ctx, tx, &ev); err != nil {
		return Event{}, err
	}
	for _, m := range s.Modules {
		if err := m.Validate(ctx, tx, uid, ev); err != nil {
			return Event{}, err
		}
	}
	for _, m := range s.Modules {
		if err := m.OnConfirm(ctx, tx, uid, ev); err != nil {
			return Event{}, err
		}
	}
	// 用 clock_timestamp 而非交易開始時間，讓後取得帳戶鎖的扣款確認時間排在後面。
	if err := tx.QueryRow(ctx,
		`UPDATE core.events SET status='confirmed', confirmed_at=clock_timestamp() WHERE id=$1 RETURNING status, confirmed_at`,
		id).Scan(&ev.Status, &ev.ConfirmedAt); err != nil {
		return Event{}, err
	}
	// 以確認後的狀態重新讀回明細，回應與之後的 Get 一致。
	if err := s.fill(ctx, tx, &ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// eventsPKey 是 core.events 主鍵的限制名稱；只有它的衝突代表 ID 已被使用。
const eventsPKey = "events_pkey"

func errIDTaken() error { return apperr.Conflict("這個 ID 已被使用") }

// CreateConfirmed 手動新增：以呼叫端指定的 id 一次建立並確認事件，不經草稿。
// 只支援 general、meal；來源一律為 manual。同 ID 已是自己的已確認事件時回傳該事件（created=false，內容不更新），
// 其他狀態或他人的 ID 回 conflict。
func (s *Service) CreateConfirmed(ctx context.Context, uid, id uuid.UUID, in CreateInput) (Event, bool, error) {
	// 先查 ID：已確認的事件一律原樣回傳（重送時不論新內容是否有效），避免成功後遺失回應的重試被誤判為失敗。
	switch ev, err := s.Get(ctx, uid, id); {
	case err == nil && ev.Status == "confirmed":
		return ev, false, nil
	case err == nil:
		return Event{}, false, errIDTaken()
	default:
		if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Code != "not_found" {
			return Event{}, false, err
		}
	}
	if in.Kind != "general" && in.Kind != "meal" {
		return Event{}, false, apperr.Invalid("kind", "手動新增只支援 general 或 meal")
	}
	in.Source = Source{Type: "manual"}
	var out Event
	created := false
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		ev, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM core.events WHERE id=$1 FOR UPDATE`, id))
		if err == nil {
			if ev.Status != "confirmed" {
				return errIDTaken()
			}
			if err := s.fill(ctx, tx, &ev); err != nil {
				return err
			}
			out = ev
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		for _, m := range s.Modules {
			if sc, ok := m.(ManualScoper); ok {
				if err := sc.CheckManual(ctx, tx, in.Kind, in.OccurredOn, in.Payload[m.Name()]); err != nil {
					return err
				}
			}
		}
		if _, err := s.createDraftTx(ctx, tx, uid, &id, in); err != nil {
			return err
		}
		ev, err = s.confirmTx(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		out, created = ev, true
		return nil
	})
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "23505" && pe.ConstraintName == eventsPKey {
		// 並行的同 ID 請求或他人的 ID：交易外重讀，已確認就當作重送。
		ev, gerr := s.Get(ctx, uid, id)
		if gerr == nil && ev.Status == "confirmed" {
			return ev, false, nil
		}
		if ae, ok := errors.AsType[*apperr.Error](gerr); gerr == nil || (ok && ae.Code == "not_found") {
			return Event{}, false, errIDTaken()
		}
		return Event{}, false, gerr
	}
	if err != nil {
		return Event{}, false, err
	}
	return out, created, nil
}

// Get 回傳事件並以各模組的 ReadDraft 填入 Payload。
func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Event, error) {
	var out Event
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		ev, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM core.events WHERE id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		if err := s.fill(ctx, tx, &ev); err != nil {
			return err
		}
		out = ev
		return nil
	})
	return out, err
}

// List 依 created_at 由新到舊列出事件；不填 Payload（需要明細時呼叫 Get）。
func (s *Service) List(ctx context.Context, uid uuid.UUID, f ListFilter) ([]Event, error) {
	if f.Status != "" && !validStatuses[f.Status] {
		return nil, apperr.Invalid("status", "狀態不正確")
	}
	if f.Kind != "" && !validKinds[f.Kind] {
		return nil, apperr.Invalid("kind", "事件類型不正確")
	}
	limit := EffectiveLimit(f.Limit)
	var before *time.Time
	var beforeID *uuid.UUID
	if f.Before != nil {
		before, beforeID = &f.Before.CreatedAt, &f.Before.ID
	}
	out := []Event{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM core.events
			WHERE ($1 = '' OR status = $1) AND ($2 = '' OR kind = $2)
			  AND ($4::timestamptz IS NULL OR (created_at, id) < ($4::timestamptz, $5::uuid))
			ORDER BY created_at DESC, id DESC LIMIT $3`, f.Status, f.Kind, limit, before, beforeID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// EffectiveLimit 套用事件列表的預設（50）與上限（200）。
func EffectiveLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}
	return min(limit, maxLimit)
}

// DraftSummary 回傳該使用者所有草稿事件的筆數（含飲食草稿），與各模組回報、依幣別合併的草稿支出合計。
func (s *Service) DraftSummary(ctx context.Context, uid uuid.UUID) (DraftSummary, error) {
	out := DraftSummary{ExpenseTotals: []CurrencyAmount{}}
	sums := map[string]decimal.Decimal{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.events
			WHERE status = 'draft'`).Scan(&out.Count); err != nil {
			return err
		}
		for _, m := range s.Modules {
			if ds, ok := m.(DraftSummarizer); ok {
				ts, err := ds.DraftExpenseTotals(ctx, tx)
				if err != nil {
					return err
				}
				for _, t := range ts {
					sums[t.Currency] = sums[t.Currency].Add(t.Amount)
				}
			}
		}
		return nil
	})
	for cur, amt := range sums {
		out.ExpenseTotals = append(out.ExpenseTotals, CurrencyAmount{Currency: cur, Amount: amt})
	}
	slices.SortFunc(out.ExpenseTotals, func(a, b CurrencyAmount) int {
		if (a.Currency == "TWD") != (b.Currency == "TWD") {
			if a.Currency == "TWD" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Currency, b.Currency)
	})
	return out, err
}
