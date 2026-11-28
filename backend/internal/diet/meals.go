package diet

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

// MealQuery 是飲食紀錄的查詢條件；From、To 為台北日期 YYYY-MM-DD（含），可留空。
type MealQuery struct {
	From, To      string
	Q             string
	IncludeDrafts bool
}

// MealEntry 是一筆飲食紀錄，含所屬事件的狀態。
type MealEntry struct {
	ID          uuid.UUID        `json:"id"`
	EventID     uuid.UUID        `json:"event_id"`
	EventStatus string           `json:"event_status"`
	EatenAt     time.Time        `json:"eaten_at"`
	EatenOn     string           `json:"eaten_on"`
	MealTag     *string          `json:"meal_tag"`
	Name        string           `json:"name"`
	FoodID      *uuid.UUID       `json:"food_id"`
	Quantity    *decimal.Decimal `json:"quantity"`
	Unit        *string          `json:"unit"`
	Nutrients   Nutrients        `json:"nutrients"`
	Source      string           `json:"source"`
	Note        *string          `json:"note"`
	Components  []Component      `json:"components"`
}

// DietDraftSummary 是所有飲食草稿的筆數（以事件計）與熱量合計。
type DietDraftSummary struct {
	Count  int             `json:"count"`
	Energy decimal.Decimal `json:"energy"`
}

// MealService 查詢飲食紀錄。
type MealService struct{ Pool *pgxpool.Pool }

// likeEscape 跳脫 LIKE 的萬用字元。
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func checkDate(field, v string) error {
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return apperr.Invalid(field, "日期格式必須是 YYYY-MM-DD")
	}
	return nil
}

// maxListDays 是飲食紀錄查詢區間的天數上限（含首尾）。
const maxListDays = 400

// List 依 eaten_at 排序回傳紀錄；未作廢，草稿僅在 IncludeDrafts 時包含。
// from 與 to 必填，區間含首尾最長 400 天。
func (s *MealService) List(ctx context.Context, uid uuid.UUID, q MealQuery) ([]MealEntry, error) {
	if q.From == "" {
		return nil, apperr.Invalid("from", "請提供起始日期")
	}
	if q.To == "" {
		return nil, apperr.Invalid("to", "請提供結束日期")
	}
	if err := checkDate("from", q.From); err != nil {
		return nil, err
	}
	if err := checkDate("to", q.To); err != nil {
		return nil, err
	}
	from, _ := time.Parse("2006-01-02", q.From)
	to, _ := time.Parse("2006-01-02", q.To)
	if from.After(to) {
		return nil, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	if int(to.Sub(from).Hours()/24)+1 > maxListDays {
		return nil, apperr.Invalid("to", "查詢區間最長 400 天")
	}
	out := []MealEntry{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT m.id, m.event_id, e.status, m.eaten_at, to_char((m.eaten_at AT TIME ZONE 'Asia/Taipei')::date, 'YYYY-MM-DD'),
       m.meal_tag, m.name, m.food_id, m.quantity, m.unit,
       m.energy, m.protein, m.fat, m.saturated_fat, m.trans_fat, m.carbohydrate, m.sugar, m.sodium, m.fiber,
       m.source, m.note
FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id
WHERE m.voided_at IS NULL
  AND (e.status = 'confirmed' OR ($1 AND e.status = 'draft'))
  AND (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date >= $2::date
  AND (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date <= $3::date
  AND ($4 = '' OR m.name ILIKE '%' || $4 || '%' OR COALESCE(m.note, '') ILIKE '%' || $4 || '%')
ORDER BY m.eaten_at, m.position, m.id`,
			q.IncludeDrafts, q.From, q.To, likeEscape(q.Q))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m MealEntry
			dests := []any{&m.ID, &m.EventID, &m.EventStatus, &m.EatenAt, &m.EatenOn,
				&m.MealTag, &m.Name, &m.FoodID, &m.Quantity, &m.Unit}
			dests = append(dests, nutrientDests(&m.Nutrients)...)
			dests = append(dests, &m.Source, &m.Note)
			if err := rows.Scan(dests...); err != nil {
				return err
			}
			m.EatenAt = m.EatenAt.In(clock.Taipei()) // 輸出一律帶台北時區位移
			out = append(out, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		ids := make([]uuid.UUID, len(out))
		for i, m := range out {
			ids[i] = m.ID
		}
		comps, err := loadComponents(ctx, tx, ids)
		if err != nil {
			return err
		}
		for i := range out {
			out[i].Components = componentsOf(comps, out[i].ID)
		}
		return nil
	})
	return out, err
}

// DraftSummary 回傳所有飲食草稿的筆數（以事件計）與熱量合計。
func (s *MealService) DraftSummary(ctx context.Context, uid uuid.UUID) (DietDraftSummary, error) {
	out := DietDraftSummary{Energy: decimal.Zero}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
SELECT (SELECT count(*) FROM core.events WHERE kind = 'meal' AND status = 'draft'),
       COALESCE((SELECT sum(m.energy) FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id
                 WHERE e.kind = 'meal' AND e.status = 'draft' AND m.voided_at IS NULL), 0)`).Scan(&out.Count, &out.Energy)
	})
	return out, err
}
