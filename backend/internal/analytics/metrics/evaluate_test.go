package metrics_test

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/metrics"
	"keel/internal/finance/categories"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type savings struct {
	*fixture
	salary, freelance    uuid.UUID // 收入：薪資、接案
	aws, food, insurance uuid.UUID // 支出：AWS（business_cost）、伙食、保險
	def                  metrics.Definition
}

// setupSavings 建立 2026-10 的收入：薪資 60000、接案 10000；支出：AWS 1000、伙食 40000、保險 3000。
func setupSavings(t *testing.T) *savings {
	t.Helper()
	s := &savings{fixture: setup(t)}
	biz := categories.NatureBusinessCost
	s.salary = s.category(categories.KindIncome, "薪資", nil, nil)
	s.freelance = s.category(categories.KindIncome, "接案", nil, nil)
	s.aws = s.category(categories.KindExpense, "AWS", nil, &biz)
	s.food = s.category(categories.KindExpense, "伙食", nil, nil)
	s.insurance = s.category(categories.KindExpense, "保險", nil, nil)
	s.earn("2026-10-05", s.salary, "60000")
	s.earn("2026-10-20", s.freelance, "10000")
	s.spend("2026-10-06", s.aws, "1000")
	s.spend("2026-10-07", s.food, "40000")
	s.spend("2026-10-08", s.insurance, "3000")
	list, err := s.svc.List(s.ctx, s.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list: %v %+v", err, list)
	s.def = list[0]
	return s
}

func (f *fixture) eval(id uuid.UUID, q metrics.EvalQuery) metrics.EvalResult {
	f.t.Helper()
	res, err := f.svc.Evaluate(f.ctx, f.uid, id, q)
	testdb.Require(f.t, err == nil, "evaluate: %v", err)
	return res
}

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func wantRatio(t *testing.T, p metrics.RatioPoint, num, den, value string) {
	t.Helper()
	testdb.Require(t, p.Numerator.Equal(dec(num)) && p.Denominator.Equal(dec(den)),
		"%s: want %s/%s, got %s/%s", p.Period, num, den, p.Numerator, p.Denominator)
	if value == "" {
		testdb.Require(t, p.Value == nil, "%s: want nil value, got %v", p.Period, p.Value)
		return
	}
	testdb.Require(t, p.Value != nil && p.Value.String() == value, "%s: want value %s, got %v", p.Period, value, p.Value)
}

func october() metrics.EvalQuery { return metrics.EvalQuery{From: "2026-10-01", To: "2026-10-31"} }

func TestEvaluate_DefaultSavingsRate(t *testing.T) {
	s := setupSavings(t)
	res := s.eval(s.def.ID, october())
	testdb.Require(t, len(res.Ratio) == 1 && res.Ratio[0].Period == "total", "points %+v", res.Ratio)
	wantRatio(t, res.Ratio[0], "26000", "69000", "0.3768")
	testdb.Require(t, res.Definition.ID == s.def.ID, "definition %+v", res.Definition)
}

func TestEvaluate_InsuranceCountedAsSaving(t *testing.T) {
	s := setupSavings(t)
	d := s.def
	d.Name = "儲蓄率（含保險）"
	d.Numerator = append(append([]metrics.Term{}, d.Numerator...),
		metrics.Term{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{s.insurance}}})
	created, err := s.svc.Create(s.ctx, s.uid, d)
	testdb.Require(t, err == nil, "create: %v", err)
	res := s.eval(created.ID, october())
	wantRatio(t, res.Ratio[0], "29000", "69000", "0.4203")
}

func TestEvaluate_RefundReducesConsumption(t *testing.T) {
	s := setupSavings(t)
	s.spend("2026-10-15", s.food, "-2000")
	d, err := s.svc.Create(s.ctx, s.uid, metrics.Definition{Kind: "report", Name: "消費", Items: []metrics.Item{{
		Name: "消費", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{Natures: []string{"consumption"}}}},
	}}})
	testdb.Require(t, err == nil, "create: %v", err)
	res := s.eval(d.ID, october())
	testdb.Require(t, len(res.Items) == 1 && res.Items[0].Amount.Equal(dec("41000")), "items %+v", res.Items)

	food, err := s.svc.Create(s.ctx, s.uid, metrics.Definition{Kind: "report", Name: "伙食", Items: []metrics.Item{{
		Name: "伙食", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{s.food}}}},
	}}})
	testdb.Require(t, err == nil, "create: %v", err)
	res = s.eval(food.ID, october())
	testdb.Require(t, len(res.Items) == 1 && res.Items[0].Amount.Equal(dec("38000")), "items %+v", res.Items)
	// 儲蓄率的分子同時增加 2000。
	res = s.eval(s.def.ID, october())
	wantRatio(t, res.Ratio[0], "28000", "69000", "0.4058")
}

func TestEvaluate_MonthlyPeriods(t *testing.T) {
	s := setupSavings(t)
	s.spend("2026-11-03", s.food, "500")
	res := s.eval(s.def.ID, metrics.EvalQuery{From: "2026-10-01", To: "2026-11-30", Period: "month"})
	testdb.Require(t, len(res.Ratio) == 2 && res.Ratio[0].Period == "2026-10" && res.Ratio[1].Period == "2026-11", "points %+v", res.Ratio)
	wantRatio(t, res.Ratio[0], "26000", "69000", "0.3768")
	wantRatio(t, res.Ratio[1], "-500", "0", "")

	res = s.eval(s.def.ID, metrics.EvalQuery{From: "2026-10-01", To: "2026-11-30", Period: "year"})
	testdb.Require(t, len(res.Ratio) == 1 && res.Ratio[0].Period == "2026", "year points %+v", res.Ratio)
	wantRatio(t, res.Ratio[0], "25500", "69000", "0.3696")

	_, err := s.svc.Evaluate(s.ctx, s.uid, s.def.ID, metrics.EvalQuery{Period: "week"})
	wantApp(t, err, "invalid")
	_, err = s.svc.Evaluate(s.ctx, s.uid, s.def.ID, metrics.EvalQuery{From: "2026-12-01", To: "2026-01-01"})
	wantApp(t, err, "invalid")
}

func TestEvaluate_ExcludesDraftsAndVoided(t *testing.T) {
	s := setupSavings(t)
	s.draftEvent("2026-10-10", incomeJSON(s.salary, "5000"))
	discarded := s.draftEvent("2026-10-11", incomeJSON(s.salary, "999"))
	testdb.Require(t, s.ev.Discard(s.ctx, s.uid, discarded.ID) == nil, "discard")
	voided := s.spend("2026-10-12", s.food, "700")
	err := db.WithUserTx(s.ctx, s.pool, s.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(s.ctx, `UPDATE finance.expense_lines SET voided_at = now() WHERE event_id = $1`, voided.ID)
		return err
	})
	testdb.Require(t, err == nil, "void: %v", err)
	res := s.eval(s.def.ID, october())
	wantRatio(t, res.Ratio[0], "26000", "69000", "0.3768")
	testdb.Require(t, res.Excluded.DraftCount == 1 && res.Excluded.DraftIncomeAmount.String() == "5000" &&
		res.Excluded.DraftExpenseAmount.IsZero(), "excluded %+v", res.Excluded)
}

func TestEvaluate_FollowsMergedCategory(t *testing.T) {
	s := setupSavings(t)
	out := s.category(categories.KindExpense, "外食", nil, nil)
	s.spend("2026-10-09", out, "300")
	d, err := s.svc.Create(s.ctx, s.uid, metrics.Definition{Kind: "report", Name: "外食", Items: []metrics.Item{{
		Name: "外食", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{out}}}},
	}}})
	testdb.Require(t, err == nil, "create: %v", err)
	res := s.eval(d.ID, october())
	testdb.Require(t, res.Items[0].Amount.Equal(dec("300")), "before merge %+v", res.Items)

	_, err = s.cat.Merge(s.ctx, s.uid, out, s.food)
	testdb.Require(t, err == nil, "merge: %v", err)
	res = s.eval(d.ID, october())
	testdb.Require(t, res.Items[0].Amount.Equal(dec("40300")), "after merge %+v", res.Items)
	got, err := s.svc.Get(s.ctx, s.uid, d.ID)
	testdb.Require(t, err == nil && got.Items[0].Terms[0].Filter.CategoryIDs[0] == out, "get: %v %+v", err, got)
}

func TestEvaluate_ArchivedCategoryStillCounts(t *testing.T) {
	s := setupSavings(t)
	d, err := s.svc.Create(s.ctx, s.uid, metrics.Definition{Kind: "report", Name: "保險", Items: []metrics.Item{{
		Name: "保險", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{s.insurance}}}},
	}}})
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = s.cat.Archive(s.ctx, s.uid, s.insurance)
	testdb.Require(t, err == nil, "archive: %v", err)
	res := s.eval(d.ID, october())
	testdb.Require(t, res.Items[0].Amount.Equal(dec("3000")), "items %+v", res.Items)
	// 封存的定義仍可計算。
	_, err = s.svc.Archive(s.ctx, s.uid, d.ID)
	testdb.Require(t, err == nil, "archive def: %v", err)
	res = s.eval(d.ID, october())
	testdb.Require(t, res.Items[0].Amount.Equal(dec("3000")) && res.Definition.Status == "archived", "archived def %+v", res)
}

func TestEvaluate_TransferInUsesTWDSide(t *testing.T) {
	f := setup(t)
	twd := f.account("台幣帳戶", "TWD")
	ft := f.account("Firstrade", "USD")
	usd2 := f.account("美元帳戶", "USD")
	f.confirmEvent("2026-10-01", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"158395","amount_to":"5000","fx_rate":"31.679"}]}`, twd, ft))
	// 兩邊都不是 TWD：以 amount_to 依轉入帳戶幣別當天匯率換算（100 × 31.6）。
	f.rate("2026-10-01", "31.6")
	f.confirmEvent("2026-10-02", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"100","amount_to":"100","fx_rate":"1"}]}`, usd2, ft))
	// 轉入帳戶是 TWD：取 amount_to。
	f.confirmEvent("2026-10-03", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"10","amount_to":"316","fx_rate":"31.6"}]}`, ft, twd))

	d, err := f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "投入", Items: []metrics.Item{
		{Name: "投入券商", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceTransferIn, Filter: metrics.Filter{AccountIDs: []uuid.UUID{ft}}}}},
		{Name: "回台幣", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceTransferIn, Filter: metrics.Filter{AccountIDs: []uuid.UUID{twd}}}}},
	}})
	testdb.Require(t, err == nil, "create: %v", err)
	res := f.eval(d.ID, october())
	testdb.Require(t, len(res.Items) == 2 && res.Items[0].Item == "投入券商" && res.Items[0].Amount.Equal(dec("161555")) &&
		res.Items[1].Amount.Equal(dec("316")), "items %+v", res.Items)

	// transfer_in 不可帶分類篩選。
	_, err = f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "錯", Items: []metrics.Item{
		{Name: "x", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceTransferIn, Filter: metrics.Filter{Natures: []string{"consumption"}}}}}}})
	wantApp(t, err, "invalid")
}

func TestEvaluate_TaxReportByYearWithUnmapped(t *testing.T) {
	f := setup(t)
	salary := f.category(categories.KindIncome, "薪資", nil, nil)
	freelance := f.category(categories.KindIncome, "接案", nil, nil)
	housing := f.category(categories.KindExpense, "居住", nil, nil)
	rent := f.category(categories.KindExpense, "房租", &housing, nil)
	f.earn("2025-12-20", freelance, "7777")
	f.earn("2026-03-01", freelance, "20000")
	f.earn("2026-03-05", salary, "60000")
	f.spend("2026-03-06", rent, "15000")
	y := 2026
	d, err := f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "報稅", Year: &y, Items: []metrics.Item{
		{Name: "執行業務所得", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceIncome, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{freelance}}}}},
		{Name: "租金支出", Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{housing}}}}},
	}})
	testdb.Require(t, err == nil, "create: %v", err)
	res := f.eval(d.ID, metrics.EvalQuery{})
	testdb.Require(t, len(res.Items) == 2, "items %+v", res.Items)
	testdb.Require(t, res.Items[0].Item == "執行業務所得" && res.Items[0].Amount.Equal(dec("20000")), "items %+v", res.Items)
	testdb.Require(t, res.Items[1].Item == "租金支出" && res.Items[1].Amount.Equal(dec("15000")), "items %+v", res.Items)
	testdb.Require(t, len(res.Unmapped) == 1 && res.Unmapped[0].Name == "薪資" && res.Unmapped[0].CategoryID == salary &&
		res.Unmapped[0].Kind == "income" && res.Unmapped[0].Amount.Equal(dec("60000")), "unmapped %+v", res.Unmapped)
	testdb.Require(t, res.Ratio == nil || len(res.Ratio) == 0, "ratio %+v", res.Ratio)
}

// 上層分類 A 合併到 B 後，A 的子類 C 的明細：引用 A 或 B 的定義都計入，且不列為 Unmapped。
func TestEvaluate_ChildOfMergedParent(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "生活", nil, nil)
	c := f.category(categories.KindExpense, "伙食", &a, nil)
	b := f.category(categories.KindExpense, "日常", nil, nil)
	f.spend("2026-10-07", c, "400")
	mk := func(name string, cat uuid.UUID) metrics.Definition {
		d, err := f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: name, Items: []metrics.Item{{
			Name: name, Terms: []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{cat}}}},
		}}})
		testdb.Require(t, err == nil, "create %s: %v", name, err)
		return d
	}
	byA, byB := mk("引用A", a), mk("引用B", b)
	_, err := f.cat.Merge(f.ctx, f.uid, a, b)
	testdb.Require(t, err == nil, "merge: %v", err)
	for _, d := range []metrics.Definition{byA, byB} {
		res := f.eval(d.ID, october())
		testdb.Require(t, res.Items[0].Amount.Equal(dec("400")), "%s items %+v", d.Name, res.Items)
		testdb.Require(t, len(res.Unmapped) == 0, "%s unmapped %+v", d.Name, res.Unmapped)
	}
}

// 上層 business_cost 分類合併到 consumption 分類後，未設性質的子類改跟隨合併目標的性質。
func TestEvaluate_ChildNatureFollowsMergedParent(t *testing.T) {
	s := setupSavings(t)
	biz := categories.NatureBusinessCost
	cloud := s.category(categories.KindExpense, "雲端", nil, &biz)
	server := s.category(categories.KindExpense, "伺服器", &cloud, nil)
	s.spend("2026-10-10", server, "2000")
	// 合併前：子類繼承 business_cost，從分母扣除。
	res := s.eval(s.def.ID, october())
	wantRatio(t, res.Ratio[0], "24000", "67000", "0.3582")

	_, err := s.cat.Merge(s.ctx, s.uid, cloud, s.food)
	testdb.Require(t, err == nil, "merge: %v", err)
	// 合併後：子類跟隨伙食（consumption），改為消費。
	res = s.eval(s.def.ID, october())
	wantRatio(t, res.Ratio[0], "24000", "69000", "0.3478")
}
