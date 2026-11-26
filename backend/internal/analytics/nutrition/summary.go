// Package nutrition 提供飲食的營養彙總：依日、週、月分組，並統計超出門檻的天數。
// 只讀 diet.posted_meal_entries 與 diet.TargetService.List。
package nutrition

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// maxDays 是查詢區間的天數上限。
const maxDays = 400

// Query 是彙總條件；From、To 為台北日期 YYYY-MM-DD（含），Period 為 day、week 或 month。
type Query struct {
	From, To string
	Period   string
}

// Breach 是組內超出上限（Over）與低於下限（Under）的天數。
type Breach struct {
	Over  int `json:"over"`
	Under int `json:"under"`
}

// Group 是一個分組；Days 為該組與查詢區間交集的天數（含沒紀錄的日子），
// RecordedDays 為其中有紀錄的天數。Values 是每日平均（組內各日合計之和 ÷ Days）。
type Group struct {
	Key          string            `json:"key"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Days         int               `json:"days"`
	RecordedDays int               `json:"recorded_days"`
	Values       diet.Nutrients    `json:"values"`
	Breaches     map[string]Breach `json:"breaches"`
}

// Result 是彙總結果。
type Result struct {
	Period  string        `json:"period"`
	From    string        `json:"from"`
	To      string        `json:"to"`
	Groups  []Group       `json:"groups"`
	Targets []diet.Target `json:"targets"`
}

// Service 計算營養彙總。
type Service struct{ Pool *pgxpool.Pool }

type day struct {
	date     time.Time
	n        diet.Nutrients
	recorded bool
}

func validate(q Query) (Query, error) {
	from, err := time.Parse("2006-01-02", q.From)
	if err != nil {
		return q, apperr.Invalid("from", "起始日期格式必須是 YYYY-MM-DD")
	}
	to, err := time.Parse("2006-01-02", q.To)
	if err != nil {
		return q, apperr.Invalid("to", "結束日期格式必須是 YYYY-MM-DD")
	}
	if from.After(to) {
		return q, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	if int(to.Sub(from).Hours()/24)+1 > maxDays {
		return q, apperr.Invalid("to", "查詢區間最長 400 天")
	}
	switch q.Period {
	case "":
		q.Period = "day"
	case "day", "week", "month":
	default:
		return q, apperr.Invalid("period", "週期必須是 day、week 或 month")
	}
	return q, nil
}

// groupKey 回傳某日所屬分組的鍵：日為該日、週為該週週一、月為 YYYY-MM。
func groupKey(period string, d time.Time) string {
	switch period {
	case "week":
		off := (int(d.Weekday()) + 6) % 7
		return d.AddDate(0, 0, -off).Format("2006-01-02")
	case "month":
		return d.Format("2006-01")
	}
	return d.Format("2006-01-02")
}

// dailyTotals 以 generate_series 產生區間內每一天，左外連接每日合計；沒紀錄的日子為 0。
func dailyTotals(ctx context.Context, tx pgx.Tx, from, to string) ([]day, error) {
	rows, err := tx.Query(ctx, `
SELECT g.d::date,
       COALESCE(s.energy, 0), COALESCE(s.protein, 0), COALESCE(s.fat, 0), COALESCE(s.saturated_fat, 0),
       COALESCE(s.trans_fat, 0), COALESCE(s.carbohydrate, 0), COALESCE(s.sugar, 0), COALESCE(s.sodium, 0),
       COALESCE(s.fiber, 0), s.eaten_on IS NOT NULL
FROM generate_series($1::date, $2::date, interval '1 day') AS g(d)
LEFT JOIN (
    SELECT eaten_on, sum(energy) AS energy, sum(protein) AS protein, sum(fat) AS fat,
           sum(saturated_fat) AS saturated_fat, sum(trans_fat) AS trans_fat, sum(carbohydrate) AS carbohydrate,
           sum(sugar) AS sugar, sum(sodium) AS sodium, sum(fiber) AS fiber
    FROM diet.posted_meal_entries
    WHERE eaten_on BETWEEN $1::date AND $2::date
    GROUP BY eaten_on
) s ON s.eaten_on = g.d::date
ORDER BY g.d`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []day
	for rows.Next() {
		var d day
		dests := []any{&d.date}
		dests = append(dests, nutrientPtrs(&d.n)...)
		dests = append(dests, &d.recorded)
		if err := rows.Scan(dests...); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func nutrientPtrs(n *diet.Nutrients) []any {
	return []any{&n.Energy, &n.Protein, &n.Fat, &n.SaturatedFat, &n.TransFat,
		&n.Carbohydrate, &n.Sugar, &n.Sodium, &n.Fiber}
}

// Summary 回傳區間內依 Period 分組的營養彙總與使用者的門檻。
func (s *Service) Summary(ctx context.Context, uid uuid.UUID, q Query) (Result, error) {
	q, err := validate(q)
	if err != nil {
		return Result{}, err
	}
	targets, err := (&diet.TargetService{Pool: s.Pool}).List(ctx, uid)
	if err != nil {
		return Result{}, err
	}
	var days []day
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		days, err = dailyTotals(ctx, tx, q.From, q.To)
		return err
	})
	if err != nil {
		return Result{}, err
	}

	res := Result{Period: q.Period, From: q.From, To: q.To, Groups: []Group{}, Targets: targets}
	if res.Targets == nil {
		res.Targets = []diet.Target{}
	}
	var cur *Group
	var sum diet.Nutrients
	flush := func() {
		if cur != nil {
			cur.Values = divide(sum, cur.Days)
			res.Groups = append(res.Groups, *cur)
		}
	}
	for _, d := range days {
		key := groupKey(q.Period, d.date)
		ds := d.date.Format("2006-01-02")
		if cur == nil || cur.Key != key {
			flush()
			cur = &Group{Key: key, From: ds, Breaches: map[string]Breach{}}
			for _, t := range targets {
				cur.Breaches[t.Nutrient] = Breach{}
			}
			sum = diet.Nutrients{}
		}
		cur.To = ds
		cur.Days++
		if d.recorded {
			cur.RecordedDays++
		}
		sum = sum.Add(d.n)
		for _, t := range targets {
			v := d.n.Get(t.Nutrient)
			b := cur.Breaches[t.Nutrient]
			if t.Max != nil && v.GreaterThan(*t.Max) {
				b.Over++
			}
			if t.Min != nil && v.LessThan(*t.Min) {
				b.Under++
			}
			cur.Breaches[t.Nutrient] = b
		}
	}
	flush()
	return res, nil
}

// divide 逐項除以天數，保留十進位除法的完整精度（不先算倒數，避免 1400÷7 變成 199.999…）。
// Days 為 1 時原值回傳；否則四捨五入到小數 4 位並去掉尾零。
func divide(n diet.Nutrients, days int) diet.Nutrients {
	if days == 1 {
		return n
	}
	var out diet.Nutrients
	d := decimal.NewFromInt(int64(days))
	src, dst := nutrientPtrs(&n), nutrientPtrs(&out)
	for i := range src {
		*dst[i].(*decimal.Decimal) = src[i].(*decimal.Decimal).DivRound(d, 4)
	}
	return out
}
