package reports_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/platform/testdb"
)

func expenseLine(f *fixture, merchant, item, amount string) string {
	return fmt.Sprintf(`{"expenses":[{"amount":"%s","merchant":"%s","item":"%s","category_id":"%s","tag_ids":[]}]}`,
		amount, merchant, item, f.food)
}

func (f *fixture) search(q reports.SearchQuery) []reports.SearchHit {
	f.t.Helper()
	hits, err := f.rep.Search(f.ctx, f.uid, q)
	testdb.Require(f.t, err == nil, "search: %v", err)
	return hits
}

// 全聯 350、7-11 120：關鍵字只比對到全聯；金額下限 200 只回 350；結果依日期由新到舊。
func TestSearch_MatchesKeywordAmountAndDate(t *testing.T) {
	f := setup(t)
	f.confirmLines("general", "2026-03-01", expenseLine(f, "全聯", "衛生紙", "350"))
	f.confirmLines("general", "2026-03-05", expenseLine(f, "7-11", "咖啡", "120"))
	f.confirmLines("general", "2025-12-31", expenseLine(f, "全聯", "早期", "999"))

	hits := f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", Keyword: "全聯"})
	testdb.Require(t, len(hits) == 1, "keyword hits %+v", hits)
	h := hits[0]
	testdb.Require(t, h.Type == "expense" && h.Status == "confirmed" && h.OccurredOn == "2026-03-01" &&
		h.Amount.Equal(decimal.RequireFromString("350")) && h.Currency == "TWD" &&
		h.Merchant == "全聯" && h.Item == "衛生紙" && h.CategoryName == "伙食", "hit %+v", h)

	min := decimal.RequireFromString("200")
	hits = f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", MinAmount: &min})
	testdb.Require(t, len(hits) == 1 && hits[0].Merchant == "全聯", "min amount hits %+v", hits)

	max := decimal.RequireFromString("200")
	hits = f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", MaxAmount: &max})
	testdb.Require(t, len(hits) == 1 && hits[0].Merchant == "7-11", "max amount hits %+v", hits)

	hits = f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31"})
	testdb.Require(t, len(hits) == 2 && hits[0].OccurredOn == "2026-03-05" && hits[1].OccurredOn == "2026-03-01", "order %+v", hits)

	// 萬用字元視為一般字元。
	hits = f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", Keyword: "%"})
	testdb.Require(t, len(hits) == 0, "wildcard hits %+v", hits)
}

func TestSearch_IncomeAndTransferTypes(t *testing.T) {
	f := setup(t)
	cash := f.account("錢包", accounts.TypeCash)
	bank := f.account("銀行", accounts.TypeCash)
	inc := f.category("income", "獎金", nil)
	f.confirmLines("general", "2026-04-01", fmt.Sprintf(`{"incomes":[{"amount":"5000","category_id":"%s","account_id":"%s","note":"年終"}]}`, inc, bank))
	f.confirmLines("general", "2026-04-02", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"300","amount_to":"300","note":"提款"}]}`, bank, cash))
	f.confirmLines("general", "2026-04-03", expenseLine(f, "全聯", "米", "200"))

	hits := f.search(reports.SearchQuery{From: "2026-04-01", To: "2026-04-30", Types: []string{"income", "transfer"}})
	testdb.Require(t, len(hits) == 2, "hits %+v", hits)
	tr, in := hits[0], hits[1]
	testdb.Require(t, tr.Type == "transfer" && tr.Amount.Equal(decimal.RequireFromString("300")) && tr.Currency == "TWD" &&
		tr.AccountName == "銀行 → 錢包" && tr.Note == "提款", "transfer %+v", tr)
	testdb.Require(t, in.Type == "income" && in.CategoryName == "獎金" && in.AccountName == "銀行" && in.Note == "年終", "income %+v", in)

	hits = f.search(reports.SearchQuery{From: "2026-04-01", To: "2026-04-30", Keyword: "年終"})
	testdb.Require(t, len(hits) == 1 && hits[0].Type == "income", "note keyword %+v", hits)

	_, err := f.rep.Search(f.ctx, f.uid, reports.SearchQuery{From: "2026-04-01", To: "2026-04-30", Types: []string{"budget"}})
	wantInvalid(t, err, "types")
}

func TestSearch_DraftsOnlyWhenRequested(t *testing.T) {
	f := setup(t)
	f.confirmLines("general", "2026-03-01", expenseLine(f, "全聯", "衛生紙", "350"))
	f.draftLines("2026-03-02", expenseLine(f, "全聯", "牙膏", "80"))

	hits := f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", Keyword: "全聯"})
	testdb.Require(t, len(hits) == 1 && hits[0].Status == "confirmed", "without drafts %+v", hits)

	hits = f.search(reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", Keyword: "全聯", IncludeDrafts: true})
	testdb.Require(t, len(hits) == 2 && hits[0].Status == "draft" && hits[0].Item == "牙膏" && hits[1].Status == "confirmed", "with drafts %+v", hits)

	// 其他使用者看不到。
	other := testdb.NewUser(t, f.pool)
	got, err := f.rep.Search(f.ctx, other, reports.SearchQuery{From: "2026-03-01", To: "2026-03-31", IncludeDrafts: true})
	testdb.Require(t, err == nil && len(got) == 0, "other user %+v %v", got, err)
}

func TestSearch_RangeAndLimitValidation(t *testing.T) {
	f := setup(t)
	_, err := f.rep.Search(f.ctx, f.uid, reports.SearchQuery{From: "2025-01-01", To: "2026-01-02"})
	wantInvalid(t, err, "to")
	_, err = f.rep.Search(f.ctx, f.uid, reports.SearchQuery{From: "2026-02-01", To: "2026-01-01"})
	wantInvalid(t, err, "from")
	_, err = f.rep.Search(f.ctx, f.uid, reports.SearchQuery{From: "2026/01/01", To: "2026-01-31"})
	wantInvalid(t, err, "from")
	_, err = f.rep.Search(f.ctx, f.uid, reports.SearchQuery{From: "2026-01-01", To: "2026-01-31", Keyword: strings.Repeat("字", 51)})
	wantInvalid(t, err, "keyword")
	_, err = f.rep.Search(f.ctx, f.uid, reports.SearchQuery{From: "2026-01-01", To: "2026-01-31", Limit: 101})
	wantInvalid(t, err, "limit")
	// 含頭尾剛好 366 天可以（閏年整年、跨年 366 天）。
	f.search(reports.SearchQuery{From: "2024-01-01", To: "2024-12-31"})
	f.search(reports.SearchQuery{From: "2025-01-01", To: "2026-01-01"})

	for i := 0; i < 3; i++ {
		f.confirmLines("general", fmt.Sprintf("2026-05-0%d", i+1), expenseLine(f, "店", "品項", "10"))
	}
	hits := f.search(reports.SearchQuery{From: "2026-05-01", To: "2026-05-31", Limit: 2})
	testdb.Require(t, len(hits) == 2 && hits[0].OccurredOn == "2026-05-03", "limit hits %+v", hits)
}

// 支出與收入帶各自的幣別；金額範圍以原幣比對，不換算。
func TestSearch_ReturnsCurrency(t *testing.T) {
	f := setup(t)
	usd := f.acct("美元帳戶", "USD", accounts.TypeCash)
	inc := f.category("income", "利息", nil)
	f.confirmLines("general", "2026-06-01", fmt.Sprintf(`{"expenses":[{"amount":"50","merchant":"Amazon","category_id":"%s","currency":"USD"}]}`, f.food))
	f.confirmLines("general", "2026-06-02", fmt.Sprintf(`{"incomes":[{"amount":"30","category_id":"%s","account_id":"%s"}]}`, inc, usd))
	f.confirmLines("general", "2026-06-03", expenseLine(f, "全聯", "米", "200"))

	hits := f.search(reports.SearchQuery{From: "2026-06-01", To: "2026-06-30"})
	testdb.Require(t, len(hits) == 3, "hits %+v", hits)
	testdb.Require(t, hits[0].Currency == "TWD" && hits[1].Type == "income" && hits[1].Currency == "USD" &&
		hits[2].Type == "expense" && hits[2].Currency == "USD", "currencies %+v", hits)

	max := decimal.RequireFromString("100")
	hits = f.search(reports.SearchQuery{From: "2026-06-01", To: "2026-06-30", MaxAmount: &max, Types: []string{"expense"}})
	testdb.Require(t, len(hits) == 1 && hits[0].Merchant == "Amazon", "max amount hits %+v", hits)
}

// 合計涵蓋所有符合條件的明細，不受 Limit 影響；依類型、狀態、幣別分組，草稿只在要求時列入。
func TestSearchTotals_CoverAllMatchesBeyondLimit(t *testing.T) {
	f := setup(t)
	f.confirmLines("general", "2026-07-01", expenseLine(f, "", "點心", "41"))
	f.confirmLines("general", "2026-07-02", expenseLine(f, "", "點心", "55.5"))
	f.confirmLines("general", "2026-07-03", expenseLine(f, "", "點心", "-6"))
	f.confirmLines("general", "2026-07-04", fmt.Sprintf(`{"expenses":[{"amount":"3","item":"點心","category_id":"%s","currency":"USD"}]}`, f.food))
	f.confirmLines("general", "2026-07-05", expenseLine(f, "", "午餐", "120"))
	f.draftLines("2026-07-06", expenseLine(f, "", "點心", "30"))

	q := reports.SearchQuery{From: "2026-07-01", To: "2026-07-31", Keyword: "點心", Limit: 1}
	totals, err := f.rep.SearchTotals(f.ctx, f.uid, q)
	testdb.Require(t, err == nil, "totals: %v", err)
	testdb.Require(t, len(totals) == 2, "totals %+v", totals)
	twd, usd := totals[0], totals[1]
	testdb.Require(t, twd.Type == "expense" && twd.Status == "confirmed" && twd.Currency == "TWD" &&
		twd.Count == 3 && twd.Amount.Equal(decimal.RequireFromString("90.5")), "twd %+v", twd)
	testdb.Require(t, usd.Currency == "USD" && usd.Count == 1 && usd.Amount.Equal(decimal.RequireFromString("3")), "usd %+v", usd)

	q.IncludeDrafts = true
	totals, err = f.rep.SearchTotals(f.ctx, f.uid, q)
	testdb.Require(t, err == nil && len(totals) == 3, "with drafts %+v %v", totals, err)
	d := totals[2]
	testdb.Require(t, d.Status == "draft" && d.Count == 1 && d.Amount.Equal(decimal.RequireFromString("30")), "draft %+v", d)

	_, err = f.rep.SearchTotals(f.ctx, f.uid, reports.SearchQuery{From: "2026-07-31", To: "2026-07-01"})
	wantInvalid(t, err, "from")
}
