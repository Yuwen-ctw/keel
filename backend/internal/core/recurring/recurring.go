// Package recurring 管理週期性範本（房租、保險、定期定額等），並由排程工作在到期時產生草稿。
// 範本只會產生草稿，不會自動入帳（規格 3.8）。
package recurring

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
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
}

type GenerateResult struct {
	Created  int       // 產生的草稿筆數
	Failed   int       // 失敗（已 rollback）的範本數
	Failures []Failure // 每個失敗範本一筆；只有 ID 與錯誤代碼，不含內容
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

func (s *Service) Create(ctx context.Context, uid uuid.UUID, t Template) (Template, error) {
	t, err := validateFields(t)
	if err != nil {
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
		out, err = scan(tx.QueryRow(ctx,
			`INSERT INTO core.recurring_templates (user_id, name, event_kind, payload, every_months, day_of_month, next_on, status)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+cols,
			uid, t.Name, t.EventKind, payload, t.EveryMonths, t.DayOfMonth, t.NextOn, t.Status))
		return err
	})
	return out, err
}

// Update 以 t 整份取代範本（驗證同 Create），可切換 active／paused。
func (s *Service) Update(ctx context.Context, uid, id uuid.UUID, t Template) (Template, error) {
	t, err := validateFields(t)
	if err != nil {
		return Template{}, err
	}
	t.ID = id
	// 先確認範本存在且屬於此使用者，避免以他人範本的 payload 驗證而回傳 invalid。
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.recurring_templates WHERE id = $1`, id).Scan(&one)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, notFound()
	}
	if err != nil {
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

func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Template, error) {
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
	for _, d := range list {
		n, err := s.generateOne(ctx, d.userID, d.templateID, today)
		if err != nil {
			if ctx.Err() != nil {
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
