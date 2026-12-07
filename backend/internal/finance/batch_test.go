package finance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/categories"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// batchPayload 組出批次修改草稿的 finance 內容；lines 全部勾選。
func batchPayload(changes string, lines ...uuid.UUID) string {
	cands := make([]string, len(lines))
	for i, id := range lines {
		cands[i] = fmt.Sprintf(`{"line_id":"%s","selected":true}`, id)
	}
	return fmt.Sprintf(`{"target":"expense_line","changes":%s,"candidates":[%s]}`, changes, strings.Join(cands, ","))
}

func (f *fixture) batchDraft(payload string) (events.Event, error) {
	return f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "batch_edit", OccurredOn: "2026-12-01", Source: events.Source{Type: "chat", Ref: "conv-1"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(payload)},
	})
}

func (f *fixture) mustBatchDraft(payload string) events.Event {
	f.t.Helper()
	ev, err := f.batchDraft(payload)
	testdb.Require(f.t, err == nil, "batch draft: %v", err)
	return ev
}

// batchRows 讀回批次修改草稿的每一列。
func (f *fixture) batchRows(id uuid.UUID) []finance.BatchRowView {
	f.t.Helper()
	ev, err := f.ev.Get(context.Background(), f.uid, id)
	testdb.Require(f.t, err == nil, "get batch: %v", err)
	var v struct {
		Rows []finance.BatchRowView `json:"rows"`
	}
	err = json.Unmarshal(ev.Payload["finance"], &v)
	testdb.Require(f.t, err == nil, "decode batch %s: %v", ev.Payload["finance"], err)
	return v.Rows
}

// expense 確認一筆支出事件並回傳其明細 id。
func (f *fixture) expense(on string, amount string, cat uuid.UUID, extra string, tags ...uuid.UUID) uuid.UUID {
	f.t.Helper()
	ts := make([]string, len(tags))
	for i, t := range tags {
		ts[i] = `"` + t.String() + `"`
	}
	ev := f.confirmed(on, fmt.Sprintf(`{"expenses":[{"amount":"%s","category_id":"%s","tag_ids":[%s]%s}]}`,
		amount, cat, strings.Join(ts, ","), extra))
	return f.lineID("expense_lines", ev.ID, "")
}

// lineState 回傳支出目前的分類與未作廢的標籤（依順序）。
func (f *fixture) lineState(id uuid.UUID) (uuid.UUID, []uuid.UUID) {
	f.t.Helper()
	var cat uuid.UUID
	var tags []uuid.UUID
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(context.Background(), `SELECT category_id FROM finance.expense_lines WHERE id=$1`, id).Scan(&cat); err != nil {
			return err
		}
		rows, err := tx.Query(context.Background(), `SELECT tag_id FROM finance.expense_line_tags
			WHERE expense_line_id=$1 AND voided_at IS NULL ORDER BY position, tag_id`, id)
		if err != nil {
			return err
		}
		tags, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	})
	testdb.Require(f.t, err == nil, "line state: %v", err)
	return cat, tags
}

func sameSet(a, b []uuid.UUID) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	cmp := func(p, q uuid.UUID) int { return strings.Compare(p.String(), q.String()) }
	slices.SortFunc(x, cmp)
	slices.SortFunc(y, cmp)
	return slices.Equal(x, y)
}

func (f *fixture) voidLine(id uuid.UUID) {
	f.t.Helper()
	am := f.mustAmendDraft("2026-12-02", one("expense_line", id, "void", ""))
	_, err := f.ev.Confirm(context.Background(), f.uid, am.ID)
	testdb.Require(f.t, err == nil, "void: %v", err)
}

func (f *fixture) eventStatus(id uuid.UUID) string {
	f.t.Helper()
	ev, err := f.ev.Get(context.Background(), f.uid, id)
	testdb.Require(f.t, err == nil, "get: %v", err)
	return ev.Status
}

func TestBatchApplyCategoryAndTags(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	life := f.category(categories.KindExpense, "生活")
	keep := f.category(categories.KindTag, "保留")
	eatOut := f.category(categories.KindTag, "外食")
	late := f.category(categories.KindTag, "宵夜")
	a := f.expense("2026-11-01", "100", f.food, "", keep, late)
	b := f.expense("2026-11-02", "200", f.food, "", late)

	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s","add_tag_ids":["%s"],"remove_tag_ids":["%s"]}`, life, eatOut, late), a, b))
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	cat, tags := f.lineState(a)
	testdb.Require(t, cat == life && sameSet(tags, []uuid.UUID{keep, eatOut}), "a: cat %s tags %v", cat, tags)
	cat, tags = f.lineState(b)
	testdb.Require(t, cat == life && sameSet(tags, []uuid.UUID{eatOut}), "b: cat %s tags %v", cat, tags)
	cs := f.changes(ev.ID)
	testdb.Require(t, len(cs) == 2, "want 2 record_changes, got %d", len(cs))
	for _, c := range cs {
		testdb.Require(t, c.table == "finance.expense_lines" && c.before["category_id"] == f.food.String() && c.after["category_id"] == life.String(),
			"change %+v", c)
	}
}

func TestBatchNoopRowsNoChanges(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	life := f.category(categories.KindExpense, "生活")
	eatOut := f.category(categories.KindTag, "外食")
	already := f.expense("2026-11-01", "100", life, "", eatOut)
	other := f.expense("2026-11-02", "200", f.food, "")

	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s","add_tag_ids":["%s"]}`, life, eatOut), already, other))
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	cs := f.changes(ev.ID)
	testdb.Require(t, len(cs) == 1 && cs[0].target == other, "want only the changed line recorded, got %+v", cs)
	cat, tags := f.lineState(already)
	testdb.Require(t, cat == life && sameSet(tags, []uuid.UUID{eatOut}), "noop row changed: %s %v", cat, tags)
}

func TestBatchVoidedRowNotApplicable(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	a := f.expense("2026-11-01", "100", f.food, "")
	b := f.expense("2026-11-02", "200", f.food, "")
	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a, b))

	f.voidLine(a)
	rows := f.batchRows(ev.ID)
	testdb.Require(t, len(rows) == 2 && rows[0].LineID == a && rows[1].LineID == b, "rows %+v", rows)
	testdb.Require(t, !rows[0].Applicable && rows[0].Reason == "已作廢" && !rows[0].Selected, "voided row %+v", rows[0])
	testdb.Require(t, rows[1].Applicable && rows[1].Reason == "" && rows[1].Selected, "live row %+v", rows[1])
	testdb.Require(t, rows[1].Amount == "200" && rows[1].Currency == "TWD" && rows[1].OccurredOn == "2026-11-02" && rows[1].CategoryID != nil && *rows[1].CategoryID == f.food,
		"row content %+v", rows[1])
}

func TestBatchBudgetCurrencyMismatch(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	twd := f.budgetIn("台幣預算", "TWD")
	f.rule(life, twd, "2026-01-01")
	usd := f.expense("2026-11-01", "10", f.food, `,"currency":"USD"`)
	tw := f.expense("2026-11-02", "300", f.food, "")

	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), usd, tw))
	rows := f.batchRows(ev.ID)
	testdb.Require(t, len(rows) == 2, "rows %+v", rows)
	testdb.Require(t, !rows[0].Applicable && !rows[0].Selected && strings.Contains(rows[0].Reason, "台幣預算"), "usd row %+v", rows[0])
	testdb.Require(t, rows[1].Applicable && rows[1].Selected, "twd row %+v", rows[1])

	// 草稿階段已取消勾選，確認只套用台幣那列。
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	cat, _ := f.lineState(usd)
	testdb.Require(t, cat == f.food, "usd line changed to %s", cat)
	cat, _ = f.lineState(tw)
	testdb.Require(t, cat == life, "twd line not changed: %s", cat)
}

func TestBatchConfirmAllOrNothing(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	a := f.expense("2026-11-01", "100", f.food, "")
	b := f.expense("2026-11-02", "200", f.food, "")
	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a, b))

	f.voidLine(b)
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "candidates[1]")
	cat, _ := f.lineState(a)
	testdb.Require(t, cat == f.food, "row a applied despite failure: %s", cat)
	testdb.Require(t, len(f.changes(ev.ID)) == 0, "record_changes written")
	testdb.Require(t, f.eventStatus(ev.ID) == "draft", "batch no longer draft")
}

func TestBatchArchivedTarget(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	a := f.expense("2026-11-01", "100", f.food, "")
	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a))

	f.archive(life)
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "changes.category_id")
	testdb.Require(t, f.eventStatus(ev.ID) == "draft", "batch no longer draft")
	cat, _ := f.lineState(a)
	testdb.Require(t, cat == f.food, "row applied: %s", cat)

	// 標籤封存同樣整批不套用。
	tag := f.category(categories.KindTag, "外食")
	ev2 := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"add_tag_ids":["%s"]}`, tag), a))
	f.archive(tag)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev2.ID)
	wantApp(t, err, "invalid", "changes.add_tag_ids[0]")
}

// budgetState 回傳支出所有自動扣款（含已作廢）的可比較內容，依建立順序。
func (f *fixture) budgetState(line uuid.UUID) []string {
	f.t.Helper()
	var out []string
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			`SELECT b.budget_id::text, b.amount::text, coalesce(b.rule_id::text, ''), b.voided_at IS NULL, b.position, b.event_id = l.event_id
			 FROM finance.budget_entries b JOIN finance.expense_lines l ON l.id = b.expense_line_id
			 WHERE b.expense_line_id=$1 ORDER BY b.created_at, b.voided_at IS NULL, b.id`, line)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var budget, amount, rule string
			var live, sameEvent bool
			var pos int
			if err := rows.Scan(&budget, &amount, &rule, &live, &pos, &sameEvent); err != nil {
				return err
			}
			out = append(out, fmt.Sprintf("%s %s rule=%s live=%v pos=%d same_event=%v", budget, amount, rule, live, pos, sameEvent))
		}
		return rows.Err()
	})
	testdb.Require(f.t, err == nil, "budget state: %v", err)
	return out
}

func TestBatchBudgetMatchesAmendment(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	life := f.category(categories.KindExpense, "生活")
	eat := f.child(categories.KindExpense, "吃", life)
	fundA := f.budgetIn("餐飲預算", "TWD")
	fundB := f.budgetIn("生活預算", "TWD")
	fundC := f.budgetIn("新生活預算", "TWD")
	override := f.budgetIn("指定預算", "TWD")
	f.rule(f.food, fundA, "2026-01-01")
	f.rule(life, fundB, "2026-01-01") // 子分類「吃」沒有規則，沿用上層
	f.rule(life, fundC, "2026-10-01")
	type spec struct{ on, amount, extra string }
	specs := []spec{
		{"2026-09-01", "100", ""},
		{"2026-10-15", "250", ""},
		{"2026-11-01", "-30", ""},
		{"2026-11-02", "80", fmt.Sprintf(`,"budget_override_id":"%s"`, override)},
	}
	var batch, amend []uuid.UUID
	for _, s := range specs {
		batch = append(batch, f.expense(s.on, s.amount, f.food, s.extra))
		amend = append(amend, f.expense(s.on, s.amount, f.food, s.extra))
	}

	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, eat), batch...))
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm batch: %v", err)

	items := make([]string, len(amend))
	for i, id := range amend {
		items[i] = fmt.Sprintf(`{"target":"expense_line","target_id":"%s","action":"update","set":{"category_id":"%s"}}`, id, eat)
	}
	am := f.mustAmendDraft("2026-12-01", "["+strings.Join(items, ",")+"]")
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm amendment: %v", err)

	for i := range specs {
		got, want := f.budgetState(batch[i]), f.budgetState(amend[i])
		testdb.Require(t, reflect.DeepEqual(got, want), "line %d: batch %v, amendment %v", i, got, want)
	}
	// 確認兩邊確實重算過扣款（舊扣款作廢、新扣款落在新預算）。
	testdb.Require(t, len(f.budgetState(batch[1])) == 2 && strings.HasPrefix(f.budgetState(batch[1])[1], fundC.String()),
		"batch[1] %v", f.budgetState(batch[1]))
	testdb.Require(t, strings.HasPrefix(f.budgetState(batch[0])[1], fundB.String()), "batch[0] %v", f.budgetState(batch[0]))
	bc, ac := f.changes(ev.ID), f.changes(am.ID)
	testdb.Require(t, len(bc) == len(ac) && len(bc) == len(specs), "record_changes batch %d amendment %d", len(bc), len(ac))
}

// otherUser 以同一個資料庫建立另一位使用者的 fixture。
func (f *fixture) otherUser() *fixture {
	g := *f
	g.uid = testdb.NewUser(f.t, f.ev.Pool)
	g.food = g.category(categories.KindExpense, "餐飲")
	g.pay = g.category(categories.KindIncome, "薪資")
	g.fund = g.category(categories.KindBudget, "生活費")
	g.tag = g.category(categories.KindTag, "旅行")
	return &g
}

func TestBatchWriteDraftRejects(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	change := fmt.Sprintf(`{"category_id":"%s"}`, life)
	mine := f.expense("2026-11-01", "100", f.food, "")

	g := f.otherUser()
	theirs := g.expense("2026-11-01", "100", g.food, "")
	draft := f.draftOn("general", "2026-11-01", fmt.Sprintf(`{"expenses":[{"amount":"5","category_id":"%s"}]}`, f.food))
	draftLine := f.lineID("expense_lines", draft.ID, "")
	inc := f.confirmed("2026-11-01", fmt.Sprintf(`{"incomes":[{"amount":"500","category_id":"%s"}]}`, f.pay))
	incLine := f.lineID("income_lines", inc.ID, "")
	many := make([]uuid.UUID, 1001)
	for i := range many {
		many[i] = uuid.New()
	}

	cases := []struct {
		name, payload, field string
	}{
		{"他人明細", batchPayload(change, mine, theirs), "candidates[1].line_id"},
		{"草稿明細", batchPayload(change, draftLine), "candidates[0].line_id"},
		{"收入明細", batchPayload(change, incLine), "candidates[0].line_id"},
		{"超過上限", batchPayload(change, many...), "candidates"},
		{"重複明細", batchPayload(change, mine, mine), "candidates[1].line_id"},
		{"沒有變更", batchPayload(`{}`, mine), "changes"},
		{"同時加與移除", batchPayload(fmt.Sprintf(`{"add_tag_ids":["%s"],"remove_tag_ids":["%s"]}`, f.tag, f.tag), mine), "changes.remove_tag_ids[0]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := f.batchDraft(c.payload)
			wantApp(t, err, "invalid", c.field)
			if c.name == "超過上限" && !strings.Contains(err.Error(), "1,000") {
				t.Errorf("上限訊息應帶出 1,000：%v", err)
			}
		})
	}
}

func TestBatch1000LinesConfirm(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	life := f.category(categories.KindExpense, "生活")
	eatOut := f.category(categories.KindTag, "外食")
	f.rule(f.food, f.fund, "2026-01-01")
	f.rule(life, f.budgetIn("生活預算", "TWD"), "2026-01-01")
	var ids []uuid.UUID
	for e := 0; e < 5; e++ {
		parts := make([]string, finance.MaxLinesPerEvent)
		for i := range parts {
			parts[i] = fmt.Sprintf(`{"amount":"%d","category_id":"%s","tag_ids":["%s"]}`, i+1, f.food, f.tag)
		}
		ev := f.confirmed(fmt.Sprintf("2026-%02d-01", e+1), `{"expenses":[`+strings.Join(parts, ",")+`]}`)
		err := db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT id FROM finance.expense_lines WHERE event_id=$1 ORDER BY position`, ev.ID)
			if err != nil {
				return err
			}
			got, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			ids = append(ids, got...)
			return err
		})
		testdb.Require(t, err == nil, "ids: %v", err)
	}
	testdb.Require(t, len(ids) == 1000, "want 1000 lines, got %d", len(ids))

	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s","add_tag_ids":["%s"]}`, life, eatOut), ids...))
	start := time.Now()
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	elapsed := time.Since(start)
	testdb.Require(t, err == nil, "confirm: %v", err)
	t.Logf("1,000 列確認耗時 %s", elapsed)
	testdb.Require(t, elapsed < 5*time.Second, "confirm took %s", elapsed)
	testdb.Require(t, len(f.changes(ev.ID)) == 1000, "record_changes %d", len(f.changes(ev.ID)))
	cat, tags := f.lineState(ids[999])
	testdb.Require(t, cat == life && sameSet(tags, []uuid.UUID{f.tag, eatOut}), "last line %s %v", cat, tags)
	testdb.Require(t, len(f.liveDeductions(ids[999])) == 1, "deduction %+v", f.liveDeductions(ids[999]))
}

func TestBatchConfirmedShowsBeforeAfter(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	changed := f.expense("2026-11-01", "100", f.food, "")
	same := f.expense("2026-11-02", "200", life, "")
	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), changed, same))
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	rows := f.batchRows(ev.ID)
	testdb.Require(t, len(rows) == 2, "rows %+v", rows)
	c := rows[0]
	testdb.Require(t, c.Before["category_id"] == f.food.String() && c.After["category_id"] == life.String(), "changed row %+v", c)
	s := rows[1]
	testdb.Require(t, s.Before != nil && reflect.DeepEqual(s.Before, s.After), "unchanged row before %v after %v", s.Before, s.After)
}

// 批次修改草稿改成一般事件時，批次內容一併清掉；一般事件不接受批次內容。
func TestBatchReplaceKindSwitch(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	a := f.expense("2026-11-01", "100", f.food, "")
	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a))

	err := f.replace(ev.ID, fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, f.food))
	testdb.Require(t, err == nil, "replace: %v", err)
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Kind == "general" && len(readLines(t, got).Expenses) == 1, "after switch %+v %v", got, err)

	_, err = f.draft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a))
	wantApp(t, err, "invalid", "payload.finance.target")
}

// 確認因某列不能套用而失敗後，重新讀取即把該列存為不勾選；不改勾選再確認，其餘列成功套用。
func TestBatchReloadAfterFailedConfirm(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	life := f.category(categories.KindExpense, "生活")
	a := f.expense("2026-11-01", "100", f.food, "")
	b := f.expense("2026-11-02", "200", f.food, "")
	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a, b))

	f.voidLine(b)
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	wantApp(t, err, "invalid", "candidates[1]")

	rows := f.batchRows(ev.ID)
	testdb.Require(t, rows[0].Selected && !rows[1].Selected && rows[1].Reason == "已作廢", "rows %+v", rows)
	_, err = f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "second confirm: %v", err)
	cat, _ := f.lineState(a)
	testdb.Require(t, cat == life, "row a not applied: %s", cat)
	testdb.Require(t, len(f.changes(ev.ID)) == 1, "record_changes %d", len(f.changes(ev.ID)))
}

// tagPositions 回傳支出未作廢標籤的 tag → position。
func (f *fixture) tagPositions(line uuid.UUID) map[uuid.UUID]int {
	f.t.Helper()
	out := map[uuid.UUID]int{}
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			`SELECT tag_id, position FROM finance.expense_line_tags WHERE expense_line_id=$1 AND voided_at IS NULL`, line)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var pos int
			if err := rows.Scan(&id, &pos); err != nil {
				return err
			}
			out[id] = pos
		}
		return rows.Err()
	})
	testdb.Require(f.t, err == nil, "tag positions: %v", err)
	return out
}

// 批次只加上、移除指定的標籤：其他標籤的順序不變，新標籤排在最後。
func TestBatchTagsKeepOthersInPlace(t *testing.T) {
	f := setup(t)
	keep := f.category(categories.KindTag, "保留")
	late := f.category(categories.KindTag, "宵夜")
	eatOut := f.category(categories.KindTag, "外食")
	a := f.expense("2026-11-01", "100", f.food, "", keep, late, f.tag)

	ev := f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"add_tag_ids":["%s"],"remove_tag_ids":["%s"]}`, eatOut, late), a))
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got := f.tagPositions(a)
	want := map[uuid.UUID]int{keep: 0, f.tag: 2, eatOut: 3}
	testdb.Require(t, reflect.DeepEqual(got, want), "positions %v, want %v", got, want)
}

// 草稿中以 JSON 保存的分類引用（批次修改的變更、修改提案的修改欄位）也擋下刪除分類。
func TestDeleteCategoryReferencedByDraftContent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.expense("2026-11-01", "100", f.food, "")

	life := f.category(categories.KindExpense, "生活")
	f.mustBatchDraft(batchPayload(fmt.Sprintf(`{"category_id":"%s"}`, life), a))
	err := f.cat.Delete(ctx, f.uid, life)
	wantApp(t, err, "conflict", "")

	tag := f.category(categories.KindTag, "外食")
	f.mustAmendDraft("2026-12-01", one("expense_line", a, "update", fmt.Sprintf(`{"tag_ids":["%s"]}`, tag)))
	err = f.cat.Delete(ctx, f.uid, tag)
	wantApp(t, err, "conflict", "")

	unused := f.category(categories.KindTag, "未使用")
	testdb.Require(t, f.cat.Delete(ctx, f.uid, unused) == nil, "unused category should be deletable")
}
