package tools_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"keel/internal/agent/tools"
	"keel/internal/finance/categories"
	"keel/internal/platform/testdb"
)

func TestToolContext_Empty(t *testing.T) {
	testdb.Require(t, (&tools.Toolbox{}).ToolContext() == "", "沒有紀錄應回空字串")
}

func TestToolContext_Format(t *testing.T) {
	tb := &tools.Toolbox{}
	tb.RecordQuery("search_records", map[string]any{"keyword": "紫陽"}, map[string]any{"rows": []any{}})
	want := "search_records {\"keyword\":\"紫陽\"}\n→ {\"rows\":[]}"
	testdb.Require(t, tb.ToolContext() == want, "單筆：%q", tb.ToolContext())

	tb.RecordQuery("fx_rate", map[string]any{"currency": "USD"}, map[string]any{"rate": "32.1"})
	want += "\n\nfx_rate {\"currency\":\"USD\"}\n→ {\"rate\":\"32.1\"}"
	testdb.Require(t, tb.ToolContext() == want, "兩筆：%q", tb.ToolContext())
}

func TestToolContext_NoHTMLEscape(t *testing.T) {
	tb := &tools.Toolbox{}
	tb.RecordQuery("search_records", map[string]any{"keyword": "H&M <a>"}, map[string]any{"note": "H&M > 1"})
	got := tb.ToolContext()
	testdb.Require(t, strings.Contains(got, "H&M") && !strings.Contains(got, "u0026") && !strings.Contains(got, "u003c") && !strings.Contains(got, "u003e"), "不應跳脫 HTML 字元：%q", got)
	testdb.Require(t, !strings.HasSuffix(got, "\n") && strings.Count(got, "\n") == 1, "不應有多餘換行：%q", got)
}

func bigResult(n int) map[string]any {
	// JSON 為 {"s":"…"}，加上 8 個字元的外殼。
	return map[string]any{"s": strings.Repeat("字", n-8)}
}

func TestToolContext_OmitsOverLimit(t *testing.T) {
	tb := &tools.Toolbox{}
	args := map[string]any{"keyword": "a"}
	tb.RecordQuery("search_records", args, bigResult(17500))
	tb.RecordQuery("search_records", args, bigResult(3200))
	got := tb.ToolContext()
	parts := strings.Split(got, "\n\n")
	testdb.Require(t, len(parts) == 2, "應有兩段：%d", len(parts))
	testdb.Require(t, strings.Contains(parts[0], "\n→ {\"s\":\"") && utf8.RuneCountInString(parts[0]) > 17500, "第一筆應完整")
	testdb.Require(t, parts[1] == "search_records {\"keyword\":\"a\"} → （結果過長已省略）", "第二筆：%q", parts[1])
	testdb.Require(t, utf8.RuneCountInString(got) <= tools.ToolContextMaxRunes, "總長 %d", utf8.RuneCountInString(got))
}

func TestToolContext_SingleHugeResult(t *testing.T) {
	tb := &tools.Toolbox{}
	tb.RecordQuery("search_records", map[string]any{"keyword": "a"}, bigResult(20500))
	got := tb.ToolContext()
	testdb.Require(t, got == "search_records {\"keyword\":\"a\"} → （結果過長已省略）", "got %q", got)
	testdb.Require(t, strings.HasPrefix(got, "search_records "), "開頭")
}

func TestToolContext_StopsWhenOmitLineDoesNotFit(t *testing.T) {
	tb := &tools.Toolbox{}
	tb.RecordQuery("search_records", map[string]any{"k": "a"}, bigResult(tools.ToolContextMaxRunes-60))
	tb.RecordQuery("search_records", map[string]any{"k": strings.Repeat("x", 200)}, bigResult(100))
	got := tb.ToolContext()
	testdb.Require(t, !strings.Contains(got, "\n\n") && utf8.RuneCountInString(got) <= tools.ToolContextMaxRunes, "放不下省略行時停止：%d", utf8.RuneCountInString(got))
}

func TestToolContext_Concurrent(t *testing.T) {
	tb := &tools.Toolbox{}
	done := make(chan struct{})
	for i := 0; i < 20; i++ {
		go func() {
			tb.RecordQuery("fx_rate", map[string]any{}, map[string]any{})
			done <- struct{}{}
		}()
	}
	for i := 0; i < 20; i++ {
		<-done
	}
	testdb.Require(t, strings.Count(tb.ToolContext(), "fx_rate") == 20, "應記錄 20 筆")
}

func TestADKTools_RecordsOnlySuccessfulQueries(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	run := func(name string, args map[string]any) error {
		for _, tl := range ts {
			if tl.Name() == name {
				_, err := tl.(runner).Run(fakeCtx{}, args)
				return err
			}
		}
		t.Fatalf("no tool %s", name)
		return nil
	}

	testdb.Require(t, run("search_records", map[string]any{"from": "2026-03-01", "to": "2026-03-31"}) == nil, "成功的查詢")
	ctx := f.tb.ToolContext()
	testdb.Require(t, strings.HasPrefix(ctx, "search_records {") && strings.Contains(ctx, "\n→ {\"columns\":"), "成功的查詢應被記錄：%q", ctx)
	before := ctx

	testdb.Require(t, run("search_records", map[string]any{"from": "2026-03-01", "to": "2026-03-31", "min_amount": "abc"}) != nil, "參數錯誤應失敗")
	testdb.Require(t, f.tb.ToolContext() == before, "失敗的查詢不記錄")

	food := f.category(f.uid, categories.KindExpense, "伙食")
	testdb.Require(t, run("create_draft", map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": expenseLines(food, "350")}) == nil, "create_draft 應成功")
	_ = run("list_categories", map[string]any{})
	testdb.Require(t, f.tb.ToolContext() == before, "寫入與非查詢工具不記錄")
}
