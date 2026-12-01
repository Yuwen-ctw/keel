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
	"keel/internal/platform/upcoming"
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

// MealList 是飲食列表的回應；Upcoming 為預排列（明天起的已確認與草稿紀錄，最多 500 筆），
// 有查詢時一定非 nil（空時為 []），未查詢時省略。
type MealList struct {
	Entries  []MealEntry  `json:"entries"`
	Upcoming *[]MealEntry `json:"upcoming,omitempty"`
}

// MealService 查詢飲食紀錄。
type MealService struct {
	Pool *pgxpool.Pool
	// Now 回傳目前時間，用來決定預排列的起始日（台北時間的明天）；nil 時使用 time.Now。
	Now func() time.Time
}

func (s *MealService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// maxUpcoming 是預排列的筆數上限。
const maxUpcoming = 500

// mealSelect 是一般列表與預排列共用的欄位與來源；欄位順序要與 scanMeals 一致。
const mealSelect = `
SELECT m.id, m.event_id, e.status, m.eaten_at, to_char((m.eaten_at AT TIME ZONE 'Asia/Taipei')::date, 'YYYY-MM-DD'),
       m.meal_tag, m.name, m.food_id, m.quantity, m.unit,
       m.energy, m.protein, m.fat, m.saturated_fat, m.trans_fat, m.carbohydrate, m.sugar, m.sodium, m.fiber,
       m.source, m.note
FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id`

// scanMeals 執行以 mealSelect 開頭的查詢，並載入各筆的成分。
func scanMeals(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]MealEntry, error) {
	out := []MealEntry{}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MealEntry
		dests := []any{&m.ID, &m.EventID, &m.EventStatus, &m.EatenAt, &m.EatenOn,
			&m.MealTag, &m.Name, &m.FoodID, &m.Quantity, &m.Unit}
		dests = append(dests, nutrientDests(&m.Nutrients)...)
		dests = append(dests, &m.Source, &m.Note)
		if err := rows.Scan(dests...); err != nil {
			return nil, err
		}
		m.EatenAt = m.EatenAt.In(clock.Taipei()) // 輸出一律帶台北時區位移
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	ids := make([]uuid.UUID, len(out))
	for i, m := range out {
		ids[i] = m.ID
	}
	comps, err := loadComponents(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Components = componentsOf(comps, out[i].ID)
	}
	return out, nil
}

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
	if err := validateRange(q); err != nil {
		return nil, err
	}
	var out []MealEntry
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = scanMeals(ctx, tx, mealSelect+`
WHERE m.voided_at IS NULL
  AND (e.status = 'confirmed' OR ($1 AND e.status = 'draft'))
  AND (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date >= $2::date
  AND (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date <= $3::date
  AND ($4 = '' OR m.name ILIKE '%' || $4 || '%' OR COALESCE(m.note, '') ILIKE '%' || $4 || '%')
ORDER BY m.eaten_at, m.position, m.id`,
			q.IncludeDrafts, q.From, q.To, likeEscape(q.Q))
		return err
	})
	return out, err
}

// validateRange 檢查 from、to 必填、格式、先後與 400 天上限。
func validateRange(q MealQuery) error {
	if q.From == "" {
		return apperr.Invalid("from", "請提供起始日期")
	}
	if q.To == "" {
		return apperr.Invalid("to", "請提供結束日期")
	}
	if err := checkDate("from", q.From); err != nil {
		return err
	}
	if err := checkDate("to", q.To); err != nil {
		return err
	}
	from, _ := time.Parse("2006-01-02", q.From)
	to, _ := time.Parse("2006-01-02", q.To)
	if from.After(to) {
		return apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	if int(to.Sub(from).Hours()/24)+1 > maxListDays {
		return apperr.Invalid("to", "查詢區間最長 400 天")
	}
	return nil
}

// ListWithUpcoming 回傳一般列表，並依 up 附上預排列（台北明天起的已確認與草稿紀錄，依 eaten_at 排序）。
// 預排列不受 IncludeDrafts 影響，Q 照常作用；Only 時不查一般列表，也完全忽略 From、To（不驗證）。
func (s *MealService) ListWithUpcoming(ctx context.Context, uid uuid.UUID, q MealQuery, up upcoming.Params) (MealList, error) {
	res := MealList{Entries: []MealEntry{}}
	if up.Mode != upcoming.Only {
		entries, err := s.List(ctx, uid, q)
		if err != nil {
			return MealList{}, err
		}
		res.Entries = entries
	}
	if up.Mode == upcoming.Off {
		return res, nil
	}
	list := []MealEntry{}
	res.Upcoming = &list
	from, to, empty := up.Bounds(clock.TodayTaipei(s.now()))
	if empty {
		return res, nil
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		list, err = scanMeals(ctx, tx, mealSelect+`
WHERE m.voided_at IS NULL
  AND e.status IN ('confirmed', 'draft')
  AND (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date >= $1::date
  AND ($2 = '' OR (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date <= $2::date)
  AND ($3 = '' OR m.name ILIKE '%' || $3 || '%' OR COALESCE(m.note, '') ILIKE '%' || $3 || '%')
ORDER BY m.eaten_at, m.position, m.id
LIMIT $4`, from, to, likeEscape(q.Q), maxUpcoming)
		return err
	})
	if err != nil {
		return MealList{}, err
	}
	res.Upcoming = &list
	return res, nil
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
