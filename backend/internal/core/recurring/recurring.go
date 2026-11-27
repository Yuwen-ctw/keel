// Package recurring 管理週期性範本（房租、保險、定期定額等），並由排程工作在到期時產生草稿。
// 範本只會產生草稿，不會自動入帳（規格 3.8）。
package recurring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

type Template struct {
	ID          uuid.UUID                  `json:"id"`
	Name        string                     `json:"name"`
	EventKind   string                     `json:"event_kind"` // general|salary
	Payload     map[string]json.RawMessage `json:"payload"`    // 與 events.CreateInput.Payload 相同格式
	EveryMonths int                        `json:"every_months"`
	DayOfMonth  int                        `json:"day_of_month"`
	NextOn      string                     `json:"next_on"` // 2006-01-02
	Status      string                     `json:"status"`  // active|paused
}

type Service struct {
	Pool   *pgxpool.Pool
	Events *events.Service
	// Now 回傳目前時間，用來計算 next_on 的下限；nil 時使用 time.Now。
	Now func() time.Time
}

type GenerateResult struct {
	Created   int       // 產生的草稿筆數
	Failed    int       // 失敗（已 rollback）的範本數
	Failures  []Failure // 每個失敗範本一筆；只有 ID 與錯誤代碼，不含內容
	Remaining int       // context 結束（逾時或取消）時尚未處理的到期範本數
}

// Failure 是單一範本產生失敗的摘要。Code 為 apperr 的代碼（例如 invalid）、
// PostgreSQL 的 SQLSTATE，或其他錯誤時的 "error"。
type Failure struct {
	TemplateID uuid.UUID
	Code       string
}

const (
	maxName = 50
	// maxCatchUp 是單一範本每次執行最多補產生的期數。
	maxCatchUp = 12
)

// MaxActiveTemplates 是每位使用者 active 範本的上限；暫停的範本不計入。
const MaxActiveTemplates = 100

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// earliestNextOn 回傳 next_on 可設定的最早日期：Asia/Taipei 今天的一年前。
func (s *Service) earliestNextOn() string {
	today, _ := time.Parse(time.DateOnly, clock.TodayTaipei(s.now()))
	return today.AddDate(-1, 0, 0).Format(time.DateOnly)
}

// checkNextOn 拒絕早於一年前的 next_on，避免一個範本每天都補產生大量過去的期別。
func (s *Service) checkNextOn(nextOn string) error {
	if min := s.earliestNextOn(); nextOn < min {
		return apperr.Invalid("next_on", fmt.Sprintf("下次產生日最早只能是一年前（%s）", min))
	}
	return nil
}

// checkActiveLimit 確認使用者 active 範本數未達上限；以使用者為單位的 advisory lock
// 讓並行的新增或重新啟用依序檢查。exclude 為正在修改的範本（不重複計算）。
func checkActiveLimit(ctx context.Context, tx pgx.Tx, uid, exclude uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('recurring_templates:' || $1::text))`, uid); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.recurring_templates WHERE status = 'active' AND id <> $1`, exclude).Scan(&n); err != nil {
		return err
	}
	if n >= MaxActiveTemplates {
		return apperr.Invalid("status", fmt.Sprintf("啟用中的週期性範本最多 %d 個，請先暫停不再使用的範本", MaxActiveTemplates))
	}
	return nil
}

var validKinds = map[string]bool{"general": true, "salary": true}

const cols = `id, name, event_kind, payload, every_months, day_of_month, to_char(next_on, 'YYYY-MM-DD'), status`

func scan(row pgx.Row) (Template, error) {
	var t Template
	var payload []byte
	if err := row.Scan(&t.ID, &t.Name, &t.EventKind, &payload, &t.EveryMonths, &t.DayOfMonth, &t.NextOn, &t.Status); err != nil {
		return Template{}, err
	}
	if err := json.Unmarshal(payload, &t.Payload); err != nil {
		return Template{}, err
	}
	return t, nil
}

func notFound() error { return apperr.NotFound("找不到此週期性範本") }

// validateFields 驗證 payload 以外的欄位，回傳整理後的範本。
func validateFields(t Template) (Template, error) {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || utf8.RuneCountInString(t.Name) > maxName {
		return t, apperr.Invalid("name", "名稱須為 1 到 50 字")
	}
	if !validKinds[t.EventKind] {
		return t, apperr.Invalid("event_kind", "事件類型只能是 general 或 salary")
	}
	if t.EveryMonths < 1 || t.EveryMonths > 12 {
		return t, apperr.Invalid("every_months", "週期須為 1 到 12 個月")
	}
	if t.DayOfMonth < 1 || t.DayOfMonth > 31 {
		return t, apperr.Invalid("day_of_month", "日期須為 1 到 31")
	}
	if _, err := time.Parse(time.DateOnly, t.NextOn); err != nil {
		return t, apperr.Invalid("next_on", "日期格式須為 YYYY-MM-DD")
	}
	if t.Status == "" {
		t.Status = "active"
	}
	if t.Status != "active" && t.Status != "paused" {
		return t, apperr.Invalid("status", "狀態只能是 active 或 paused")
	}
	if t.Payload == nil {
		t.Payload = map[string]json.RawMessage{}
	}
	return t, nil
}

// draftInput 是範本在 on 這一期要產生的草稿。
func draftInput(t Template, on string) events.CreateInput {
	return events.CreateInput{
		Kind:       t.EventKind,
		OccurredOn: on,
		Note:       t.Name,
		Source:     events.Source{Type: "recurring", Ref: t.ID.String() + ":" + on},
		Payload:    t.Payload,
	}
}

// checkPayload 以事件服務實際建立一次草稿（最後 rollback）來驗證 payload。
// 不帶 source_ref，避免與該期已產生的草稿撞到唯一索引。
func (s *Service) checkPayload(ctx context.Context, uid uuid.UUID, t Template) error {
	in := draftInput(t, t.NextOn)
	in.Source.Ref = ""
	return s.Events.CheckDraft(ctx, uid, in)
}

// checkPayloadTx 在 tx 的 savepoint 內實際建立一次草稿來驗證 payload，之後一律 rollback 該 savepoint。
func (s *Service) checkPayloadTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, t Template) error {
	in := draftInput(t, t.NextOn)
	in.Source.Ref = ""
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	_, err = s.Events.CreateDraftTx(ctx, sp, uid, in)
	if rbErr := sp.Rollback(ctx); err == nil && rbErr != nil {
		return rbErr
	}
	return err
}

// FromDraftInput 是以草稿建立範本的輸入；明細一律取自草稿，不接受另外提供。
type FromDraftInput struct {
	EventID     uuid.UUID `json:"from_event_id"`
	Name        string    `json:"name"`
	EveryMonths int       `json:"every_months"`
	DayOfMonth  int       `json:"day_of_month"`
	NextOn      string    `json:"next_on"`
}

var errNotTemplatable = "這類草稿不能存成範本"

// templatePayload 把草稿讀回的各模組明細轉成範本輸入；任何一個模組不支援就整份拒絕。
func (s *Service) templatePayload(p map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if len(p) == 0 {
		return nil, apperr.Invalid("payload", errNotTemplatable)
	}
	out := make(map[string]json.RawMessage, len(p))
	for name, raw := range p {
		var tp events.TemplatePayloader
		for _, m := range s.Events.Modules {
			if m.Name() != name {
				continue
			}
			tp, _ = m.(events.TemplatePayloader)
			break
		}
		if tp == nil {
			return nil, apperr.Invalid("payload", errNotTemplatable)
		}
		conv, err := tp.TemplatePayload(raw)
		if err != nil {
			return nil, err
		}
		out[name] = conv
	}
	return out, nil
}

// CreateFromDraft 以草稿的明細建立範本；草稿本身不變。他人的草稿由 RLS 擋成 not_found。
func (s *Service) CreateFromDraft(ctx context.Context, uid uuid.UUID, in FromDraftInput) (Template, error) {
	if in.EventID == uuid.Nil {
		return Template{}, apperr.Invalid("from_event_id", "請指定要存成範本的草稿")
	}
	ev, err := s.Events.Get(ctx, uid, in.EventID)
	if err != nil {
		return Template{}, err
	}
	if ev.Status != "draft" {
		return Template{}, apperr.Invalid("from_event_id", "只有草稿可以存成範本")
	}
	if !validKinds[ev.Kind] {
		return Template{}, apperr.Invalid("from_event_id", errNotTemplatable)
	}
	payload, err := s.templatePayload(ev.Payload)
	if err != nil {
		return Template{}, err
	}
	return s.insert(ctx, uid, Template{Name: in.Name, EventKind: ev.Kind, Payload: payload,
		EveryMonths: in.EveryMonths, DayOfMonth: in.DayOfMonth, NextOn: in.NextOn, Status: "active"})
}

func (s *Service) insert(ctx context.Context, uid uuid.UUID, t Template) (Template, error) {
	t, err := validateFields(t)
	if err != nil {
		return Template{}, err
	}
	if err := s.checkNextOn(t.NextOn); err != nil {
		return Template{}, err
	}
	if err := s.checkPayload(ctx, uid, t); err != nil {
		return Template{}, err
	}
	payload, err := json.Marshal(t.Payload)
	if err != nil {
		return Template{}, err
	}
	var out Template
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if t.Status == "active" {
			if err := checkActiveLimit(ctx, tx, uid, uuid.Nil); err != nil {
				return err
			}
		}
		out, err = scan(tx.QueryRow(ctx,
			`INSERT INTO core.recurring_templates (user_id, name, event_kind, payload, every_months, day_of_month, next_on, status)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+cols,
			uid, t.Name, t.EventKind, payload, t.EveryMonths, t.DayOfMonth, t.NextOn, t.Status))
		return err
	})
	return out, err
}

// Update 以 t 整份取代範本（驗證同 Create），可切換 active／paused。
// 比對、驗證與寫入在同一交易內並先鎖住範本，避免並行修改時以過時的內容比對。
func (s *Service) Update(ctx context.Context, uid, id uuid.UUID, t Template) (Template, error) {
	t, err := validateFields(t)
	if err != nil {
		return Template{}, err
	}
	t.ID = id
	if err := s.checkNextOn(t.NextOn); err != nil {
		return Template{}, err
	}
	payload, err := json.Marshal(t.Payload)
	if err != nil {
		return Template{}, err
	}
	var out Template
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		// 先確認範本存在且屬於此使用者，避免以他人範本的 payload 驗證而回傳 invalid。
		var unchanged bool
		err := tx.QueryRow(ctx, `SELECT payload = $2::jsonb FROM core.recurring_templates WHERE id = $1 FOR UPDATE`,
			id, payload).Scan(&unchanged)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		// payload 有變動才套用範本轉換（拒絕餘額與修改提案、清掉唯讀欄位）並驗證內容；
		// 沒變動時（例如舊範本只改名或暫停）照舊保留，引用的分類可能已封存或刪除，列表會顯示原因。
		if !unchanged {
			if t.Payload, err = s.templatePayload(t.Payload); err != nil {
				return err
			}
			if err := s.checkPayloadTx(ctx, tx, uid, t); err != nil {
				return err
			}
			if payload, err = json.Marshal(t.Payload); err != nil {
				return err
			}
		}
		if t.Status == "active" {
			if err := checkActiveLimit(ctx, tx, uid, id); err != nil {
				return err
			}
		}
		out, err = scan(tx.QueryRow(ctx,
			`UPDATE core.recurring_templates
			 SET name = $2, event_kind = $3, payload = $4, every_months = $5, day_of_month = $6, next_on = $7,
			     status = $8, updated_at = now()
			 WHERE id = $1 RETURNING `+cols,
			id, t.Name, t.EventKind, payload, t.EveryMonths, t.DayOfMonth, t.NextOn, t.Status))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, notFound()
	}
	return out, err
}

// Delete 刪除範本；已產生的草稿保留（source_ref 只是文字，不是外鍵）。
func (s *Service) Delete(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM core.recurring_templates WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return notFound()
		}
		return nil
	})
}

// Problem 是範本目前無法產生草稿的原因（以目前內容試產生一次得到的驗證錯誤）。
type Problem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ListItem 是列表中的範本，附上目前能否產生草稿。
type ListItem struct {
	Template
	Problem *Problem `json:"problem"`
}

// List 列出範本，並以目前內容試產生一次草稿（rollback），invalid 錯誤放進 Problem。
func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]ListItem, error) {
	list, err := s.list(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]ListItem, len(list))
	for i, t := range list {
		out[i].Template = t
		err := s.checkPayload(ctx, uid, t)
		var ae *apperr.Error
		switch {
		case err == nil:
		case errors.As(err, &ae) && ae.Code == "invalid":
			out[i].Problem = &Problem{Field: ae.Field, Message: ae.Message}
		default:
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) list(ctx context.Context, uid uuid.UUID) ([]Template, error) {
	out := []Template{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM core.recurring_templates ORDER BY created_at, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

// Get 依 ID 取得範本；不存在或屬於其他使用者回 not_found。
func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Template, error) {
	var out Template
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		t, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM core.recurring_templates WHERE id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound()
		}
		out = t
		return err
	})
	return out, err
}

type due struct{ userID, templateID uuid.UUID }

// GenerateDue 為所有使用者到期（next_on <= today）的 active 範本產生草稿並推進 next_on。
// 每個範本各自一個交易；單一範本失敗只 rollback 該範本並計入 Failed，其他範本照常處理。
// ctx 結束（例如排程步驟逾時）時停止處理，回傳已完成的結果、尚未處理的範本數與 ctx 的錯誤。
func (s *Service) GenerateDue(ctx context.Context, today string) (GenerateResult, error) {
	var res GenerateResult
	if _, err := time.Parse(time.DateOnly, today); err != nil {
		return res, apperr.Invalid("today", "日期格式須為 YYYY-MM-DD")
	}
	rows, err := s.Pool.Query(ctx, `SELECT user_id, template_id FROM core.recurring_due($1)`, today)
	if err != nil {
		return res, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		err := r.Scan(&d.userID, &d.templateID)
		return d, err
	})
	if err != nil {
		return res, err
	}
	for i, d := range list {
		if err := ctx.Err(); err != nil {
			res.Remaining = len(list) - i
			return res, err
		}
		n, err := s.generateOne(ctx, d.userID, d.templateID, today)
		if err != nil {
			if ctx.Err() != nil {
				// 這個範本的交易已 rollback，與其後的範本都算尚未處理。
				res.Remaining = len(list) - i
				return res, ctx.Err()
			}
			res.Failed++
			res.Failures = append(res.Failures, Failure{TemplateID: d.templateID, Code: ErrorCode(err)})
			continue
		}
		res.Created += n
	}
	return res, nil
}

// generateOne 鎖住範本後重新檢查是否到期（可能已被同時執行的另一個排程處理），
// 再逐期建立草稿，每次最多補 maxCatchUp 期。
func (s *Service) generateOne(ctx context.Context, uid, id uuid.UUID, today string) (int, error) {
	created := 0
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		created = 0
		t, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM core.recurring_templates WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		next := t.NextOn
		for i := 0; i < maxCatchUp && t.Status == "active" && next <= today; i++ {
			ok, err := s.createPeriod(ctx, tx, uid, t, next)
			if err != nil {
				return err
			}
			if ok {
				created++
			}
			next = NextOn(t.DayOfMonth, t.EveryMonths, next)
		}
		if next == t.NextOn {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE core.recurring_templates SET next_on = $2, updated_at = now() WHERE id = $1`, id, next)
		return err
	})
	if err != nil {
		return 0, err
	}
	return created, nil
}

// recurringRefIndex 是 core.events 上 (user_id, source_ref) WHERE source_type='recurring' 的唯一索引。
const recurringRefIndex = "events_recurring_ref_uniq"

// createPeriod 在 savepoint 中建立 on 這一期的草稿。該期已產生過（唯一索引衝突）時
// 回傳 false 且不視為錯誤，外層交易仍可繼續使用。
func (s *Service) createPeriod(ctx context.Context, tx pgx.Tx, uid uuid.UUID, t Template, on string) (bool, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	if _, err := s.Events.CreateDraftTx(ctx, sp, uid, draftInput(t, on)); err != nil {
		_ = sp.Rollback(ctx)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == recurringRefIndex {
			return false, nil
		}
		return false, err
	}
	return true, sp.Commit(ctx)
}

// ErrorCode 把錯誤轉成可記錄的代碼（apperr code、SQLSTATE 或 "error"），不含任何內容。
func ErrorCode(err error) string {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return "error"
}
