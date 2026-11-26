// Package analytics 放分析層各模組共用的 SQL 片段與工具。
package analytics

import "slices"

// TWDAmountSQL 回傳把明細金額換算成台幣的 SQL 片段；alias 為明細的別名，須有 currency、amount、occurred_on 欄位。
// join 以 occurred_on 查 finance.fx_rates_effective 當天或之前最近一筆 <currency>TWD 匯率（台幣明細不查）；
// expr 為換算後的台幣金額，外幣缺匯率時為 NULL，sum 會略過。
func TWDAmountSQL(alias string) (join, expr string) {
	fx := "fx_" + alias
	join = `LEFT JOIN LATERAL (
    SELECT r.rate FROM finance.fx_rates_effective r
    WHERE r.pair = ` + alias + `.currency || 'TWD' AND r.date <= ` + alias + `.occurred_on
    ORDER BY r.date DESC LIMIT 1
) ` + fx + ` ON ` + alias + `.currency <> 'TWD'`
	expr = `CASE WHEN ` + alias + `.currency = 'TWD' THEN ` + alias + `.amount ELSE ` + alias + `.amount * ` + fx + `.rate END`
	return join, expr
}

// MissingRateSQL 回傳「外幣明細缺匯率」的條件；須與 TWDAmountSQL 的 join 一起使用。
func MissingRateSQL(alias string) string {
	return `(` + alias + `.currency <> 'TWD' AND fx_` + alias + `.rate IS NULL)`
}

// MissingPairsSQL 回傳彙總缺匯率代號的 SQL 運算式（text[]，沒有時為空陣列）；須與 TWDAmountSQL 的 join 一起使用。
func MissingPairsSQL(alias string) string {
	return `coalesce(array_agg(DISTINCT ` + alias + `.currency || 'TWD') FILTER (WHERE ` + MissingRateSQL(alias) + `), '{}')`
}

// Missing 收集缺匯率的代號。
type Missing map[string]bool

// Add 加入代號。
func (m Missing) Add(pairs ...string) {
	for _, p := range pairs {
		m[p] = true
	}
}

// List 回傳排序後的代號；沒有時為空 slice（JSON 為 []）。
func (m Missing) List() []string {
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}
