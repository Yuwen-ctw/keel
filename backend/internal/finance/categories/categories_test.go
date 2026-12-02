package categories_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func setup(t *testing.T) (*categories.Service, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	return &categories.Service{Pool: pool}, testdb.NewUser(t, pool)
}

func mk(t *testing.T, s *categories.Service, uid uuid.UUID, kind categories.Kind, name string, parent *uuid.UUID, n *categories.Nature) categories.Category {
	t.Helper()
	c, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: kind, Name: name, ParentID: parent, Nature: n})
	testdb.Require(t, err == nil, "create %s: %v", name, err)
	return c
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s", code, field, ae.Code, ae.Field)
}

func resolve(t *testing.T, s *categories.Service, uid, id uuid.UUID) uuid.UUID {
	t.Helper()
	var out uuid.UUID
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT finance.resolve_category($1)`, id).Scan(&out)
	})
	testdb.Require(t, err == nil, "resolve: %v", err)
	return out
}

func TestCreate_TwoLevelsOnly(t *testing.T) {
	s, uid := setup(t)
	life := mk(t, s, uid, categories.KindExpense, "生活", nil, nil)
	med := mk(t, s, uid, categories.KindExpense, "醫療", &life.ID, nil)
	_, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindExpense, Name: "PRP", ParentID: &med.ID})
	wantApp(t, err, "invalid", "parent_id")
}

func TestCreate_TagCannotHaveParent(t *testing.T) {
	s, uid := setup(t)
	p := mk(t, s, uid, categories.KindTag, "旅遊", nil, nil)
	_, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindTag, Name: "日本", ParentID: &p.ID})
	wantApp(t, err, "invalid", "parent_id")
}

func TestCreate_NatureOnlyForExpense(t *testing.T) {
	s, uid := setup(t)
	n := categories.NatureBusinessCost
	_, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindIncome, Name: "薪資", Nature: &n})
	wantApp(t, err, "invalid", "nature")
}

func TestCreate_DuplicateNameSameParentIsConflict(t *testing.T) {
	s, uid := setup(t)
	mk(t, s, uid, categories.KindExpense, "生活", nil, nil)
	_, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindExpense, Name: "生活"})
	wantApp(t, err, "conflict", "")
}

func TestCreate_DefaultNatureAndNameValidation(t *testing.T) {
	s, uid := setup(t)
	c := mk(t, s, uid, categories.KindExpense, "  生活  ", nil, nil)
	testdb.Require(t, c.Name == "生活", "name not trimmed: %q", c.Name)
	testdb.Require(t, c.Nature != nil && *c.Nature == categories.NatureConsumption, "default nature: %v", c.Nature)
	_, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindExpense, Name: "   "})
	wantApp(t, err, "invalid", "name")
}

func TestRename_KeepsIDAndLogsChange(t *testing.T) {
	s, uid := setup(t)
	c := mk(t, s, uid, categories.KindExpense, "額外(緊急)", nil, nil)
	r, err := s.Rename(context.Background(), uid, c.ID, "緊急備用金")
	testdb.Require(t, err == nil, "rename: %v", err)
	testdb.Require(t, r.ID == c.ID && r.Name == "緊急備用金", "got %+v", r)
	var n int
	var before string
	err = db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT count(*), coalesce(max(before->>'name'), '') FROM finance.category_changes WHERE category_id=$1 AND action='rename'`, c.ID).Scan(&n, &before)
	})
	testdb.Require(t, err == nil && n == 1 && before == "額外(緊急)", "changes: %v n=%d before=%q", err, n, before)
}

func TestEffectiveNature_InheritsFromParent(t *testing.T) {
	s, uid := setup(t)
	bc := categories.NatureBusinessCost
	p := mk(t, s, uid, categories.KindExpense, "接案", nil, &bc)
	c := mk(t, s, uid, categories.KindExpense, "雲端", &p.ID, nil)
	var got string
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT finance.effective_nature($1)`, c.ID).Scan(&got)
	})
	testdb.Require(t, err == nil && got == "business_cost", "got %q err %v", got, err)
}

func TestMerge_ResolveFollowsChain(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	c := mk(t, s, uid, categories.KindExpense, "C", nil, nil)
	_, err := s.Merge(context.Background(), uid, a.ID, b.ID)
	testdb.Require(t, err == nil, "merge a->b: %v", err)
	_, err = s.Merge(context.Background(), uid, b.ID, c.ID)
	testdb.Require(t, err == nil, "merge b->c: %v", err)
	testdb.Require(t, resolve(t, s, uid, a.ID) == c.ID, "resolve(A) != C")
}

func TestMerge_RejectsCycle(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	_, err := s.Merge(context.Background(), uid, a.ID, b.ID)
	testdb.Require(t, err == nil, "merge: %v", err)
	_, err = s.Merge(context.Background(), uid, b.ID, a.ID)
	wantApp(t, err, "invalid", "into")
}

func TestMerge_RejectsDifferentKind(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindIncome, "B", nil, nil)
	_, err := s.Merge(context.Background(), uid, a.ID, b.ID)
	wantApp(t, err, "invalid", "into")
}

func TestMerge_RejectsArchivedTargetAndSelf(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	_, err := s.Archive(context.Background(), uid, b.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = s.Merge(context.Background(), uid, a.ID, b.ID)
	wantApp(t, err, "invalid", "into")
	_, err = s.Merge(context.Background(), uid, a.ID, a.ID)
	wantApp(t, err, "invalid", "into")
}

func TestUnmerge_RestoresResolution(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	_, err := s.Merge(context.Background(), uid, a.ID, b.ID)
	testdb.Require(t, err == nil, "merge: %v", err)
	_, err = s.Unmerge(context.Background(), uid, a.ID)
	testdb.Require(t, err == nil, "unmerge: %v", err)
	testdb.Require(t, resolve(t, s, uid, a.ID) == a.ID, "resolve(A) != A")
}

func TestCategories_OtherUserNotFound(t *testing.T) {
	pool := testdb.New(t)
	s := &categories.Service{Pool: pool}
	ua, ub := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	c := mk(t, s, ua, categories.KindExpense, "A", nil, nil)
	_, err := s.Rename(context.Background(), ub, c.ID, "X")
	wantApp(t, err, "not_found", "")
}

func TestCategoryChanges_UpdateDenied(t *testing.T) {
	s, uid := setup(t)
	mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE finance.category_changes SET action='rename'`)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "want 42501, got %v", err)
}

func changeActions(t *testing.T, s *categories.Service, uid, id uuid.UUID) map[string]int {
	t.Helper()
	out := map[string]int{}
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(), `SELECT action FROM finance.category_changes WHERE category_id=$1`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				return err
			}
			out[a]++
		}
		return rows.Err()
	})
	testdb.Require(t, err == nil, "changes: %v", err)
	return out
}

func TestAudit_AllActionsLogged(t *testing.T) {
	ctx := context.Background()
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	n := categories.NatureBusinessCost
	_, err := s.SetNature(ctx, uid, a.ID, &n)
	testdb.Require(t, err == nil, "set_nature: %v", err)
	_, err = s.Merge(ctx, uid, a.ID, b.ID)
	testdb.Require(t, err == nil, "merge: %v", err)
	_, err = s.Unmerge(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "unmerge: %v", err)
	_, err = s.Archive(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = s.Unarchive(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "unarchive: %v", err)
	got := changeActions(t, s, uid, a.ID)
	for _, act := range []string{"create", "set_nature", "merge", "unmerge", "archive", "unarchive"} {
		testdb.Require(t, got[act] == 1, "action %s count=%d, all=%v", act, got[act], got)
	}
}

func TestCategoryChanges_OtherUserCannotRead(t *testing.T) {
	pool := testdb.New(t)
	s := &categories.Service{Pool: pool}
	ua, ub := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	c := mk(t, s, ua, categories.KindExpense, "A", nil, nil)
	testdb.Require(t, len(changeActions(t, s, ua, c.ID)) == 1, "owner should see rows")
	testdb.Require(t, len(changeActions(t, s, ub, c.ID)) == 0, "other user must see 0 rows")
}

func TestCategoryChanges_DeleteDenied(t *testing.T) {
	s, uid := setup(t)
	mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `DELETE FROM finance.category_changes`)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "want 42501, got %v", err)
}

func TestMerge_ChainDepthLimit(t *testing.T) {
	ctx := context.Background()
	s, uid := setup(t)
	ids := make([]uuid.UUID, 12)
	for i := range ids {
		ids[i] = mk(t, s, uid, categories.KindExpense, "N"+string(rune('a'+i)), nil, nil).ID
	}
	// ids[0]->ids[1]->...->ids[10]：10 個連結，剛好在上限。
	for i := 0; i < 10; i++ {
		_, err := s.Merge(ctx, uid, ids[i], ids[i+1])
		testdb.Require(t, err == nil, "merge %d: %v", i, err)
	}
	testdb.Require(t, resolve(t, s, uid, ids[0]) == ids[10], "limit chain should resolve")
	// 在尾端再接一層（11 個連結）必須被拒絕。
	_, err := s.Merge(ctx, uid, ids[10], ids[11])
	wantApp(t, err, "invalid", "into")
	// 在頭端再接一層同樣被拒絕。
	_, err = s.Merge(ctx, uid, ids[11], ids[0])
	wantApp(t, err, "invalid", "into")
}

func TestMerge_ConcurrentOppositeMergesOneWins(t *testing.T) {
	ctx := context.Background()
	s, uid := setup(t)
	// 先建立兩條連線，讓兩個合併真正同時進行（否則第二個交易常要等新連線建立，幾乎不會交錯）。
	c1, err := s.Pool.Acquire(ctx)
	testdb.Require(t, err == nil, "acquire: %v", err)
	c2, err := s.Pool.Acquire(ctx)
	testdb.Require(t, err == nil, "acquire: %v", err)
	c1.Release()
	c2.Release()
	// 反覆多輪：相反方向的並行合併不可死結（40P01），只能一個成功、另一個回 invalid。
	for i := range 20 {
		a := mk(t, s, uid, categories.KindExpense, fmt.Sprintf("A%d", i), nil, nil)
		b := mk(t, s, uid, categories.KindExpense, fmt.Sprintf("B%d", i), nil, nil)
		errs := make(chan error, 2)
		start := make(chan struct{})
		go func() { <-start; _, err := s.Merge(ctx, uid, a.ID, b.ID); errs <- err }()
		go func() { <-start; _, err := s.Merge(ctx, uid, b.ID, a.ID); errs <- err }()
		close(start)
		e1, e2 := <-errs, <-errs
		ok := 0
		for _, e := range []error{e1, e2} {
			if e == nil {
				ok++
			} else {
				wantApp(t, e, "invalid", "into")
			}
		}
		testdb.Require(t, ok == 1, "round %d: want exactly one success, got %d (%v, %v)", i, ok, e1, e2)
		ra, rb := resolve(t, s, uid, a.ID), resolve(t, s, uid, b.ID)
		testdb.Require(t, ra == rb, "both should resolve to same terminal")
		testdb.Require(t, ra == a.ID || ra == b.ID, "terminal must be A or B")
	}
}

var errTxRollback = errors.New("rollback for test")

// 交易內版本隨呼叫端交易回滾：回滾後資料庫沒有任何變更。
func TestCategoriesTx_RollsBackWithCaller(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	c := mk(t, s, uid, categories.KindExpense, "C", nil, nil)
	d := mk(t, s, uid, categories.KindExpense, "D", nil, nil)

	var createdID uuid.UUID
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		n, err := s.CreateTx(ctx, tx, uid, categories.CreateInput{Kind: categories.KindExpense, Name: "新的"})
		if err != nil {
			return err
		}
		createdID = n.ID
		if _, err := s.RenameTx(ctx, tx, uid, a.ID, "A2"); err != nil {
			return err
		}
		if _, err := s.ArchiveTx(ctx, tx, uid, b.ID); err != nil {
			return err
		}
		if err := categories.LockMerges(ctx, tx, uid); err != nil {
			return err
		}
		if _, err := s.MergeTx(ctx, tx, uid, c.ID, d.ID); err != nil {
			return err
		}
		return errTxRollback
	})
	testdb.Require(t, errors.Is(err, errTxRollback), "want rollback error, got %v", err)

	_, err = s.Get(ctx, uid, createdID)
	wantApp(t, err, "not_found", "")
	got, err := s.Get(ctx, uid, a.ID)
	testdb.Require(t, err == nil && got.Name == "A", "rename should roll back: %v %+v", err, got)
	got, err = s.Get(ctx, uid, b.ID)
	testdb.Require(t, err == nil && got.Status == "active", "archive should roll back: %v %+v", err, got)
	got, err = s.Get(ctx, uid, c.ID)
	testdb.Require(t, err == nil && got.MergedInto == nil, "merge should roll back: %v %+v", err, got)
}

func mkBudget(t *testing.T, s *categories.Service, uid uuid.UUID, name string, parent *uuid.UUID, cur *string) (categories.Category, error) {
	t.Helper()
	return s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindBudget, Name: name, ParentID: parent, Currency: cur})
}

func strp(s string) *string { return &s }

func TestCreate_BudgetDefaultsTWD(t *testing.T) {
	s, uid := setup(t)
	c, err := mkBudget(t, s, uid, "生活", nil, nil)
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, c.Currency != nil && *c.Currency == "TWD", "currency: %v", c.Currency)
}

func TestCreate_ChildBudgetInheritsCurrency(t *testing.T) {
	s, uid := setup(t)
	p, err := mkBudget(t, s, uid, "旅遊", nil, strp("USD"))
	testdb.Require(t, err == nil, "create parent: %v", err)
	c, err := mkBudget(t, s, uid, "機票", &p.ID, nil)
	testdb.Require(t, err == nil, "create child: %v", err)
	testdb.Require(t, c.Currency != nil && *c.Currency == "USD", "currency: %v", c.Currency)
	_, err = mkBudget(t, s, uid, "住宿", &p.ID, strp("TWD"))
	wantApp(t, err, "invalid", "currency")
}

func TestCreate_NonBudgetWithCurrency(t *testing.T) {
	s, uid := setup(t)
	_, err := s.Create(context.Background(), uid, categories.CreateInput{Kind: categories.KindExpense, Name: "餐飲", Currency: strp("TWD")})
	wantApp(t, err, "invalid", "currency")
}

func TestCreate_InvalidCurrency(t *testing.T) {
	s, uid := setup(t)
	_, err := mkBudget(t, s, uid, "生活", nil, strp("JPY"))
	wantApp(t, err, "invalid", "currency")
}

func TestMerge_BudgetCurrencyMismatch(t *testing.T) {
	s, uid := setup(t)
	a, _ := mkBudget(t, s, uid, "美金", nil, strp("USD"))
	b, _ := mkBudget(t, s, uid, "台幣", nil, strp("TWD"))
	_, err := s.Merge(context.Background(), uid, a.ID, b.ID)
	wantApp(t, err, "invalid", "into")
	var ae *apperr.Error
	errors.As(err, &ae)
	testdb.Require(t, strings.Contains(ae.Message, "幣別不同"), "message: %s", ae.Message)
}

func TestUnarchive_RestoresAndLogs(t *testing.T) {
	ctx := context.Background()
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindBudget, "預算A", nil, nil)
	_, err := s.Archive(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	got, err := s.Unarchive(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "unarchive: %v", err)
	testdb.Require(t, got.ID == a.ID && got.Status == "active", "got %+v", got)
	testdb.Require(t, changeActions(t, s, uid, a.ID)["unarchive"] == 1, "unarchive 應記錄一次")
	_, err = s.Create(ctx, uid, categories.CreateInput{Kind: categories.KindBudget, Name: "預算A"})
	wantApp(t, err, "conflict", "")
}

func TestUnarchive_ActiveIsInvalid(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	_, err := s.Unarchive(context.Background(), uid, a.ID)
	wantApp(t, err, "invalid", "status")
	var ae *apperr.Error
	errors.As(err, &ae)
	testdb.Require(t, ae.Message == "此分類未封存", "message = %q", ae.Message)
	testdb.Require(t, changeActions(t, s, uid, a.ID)["unarchive"] == 0, "不應記錄 unarchive")
}

func TestUnarchive_ChildUnderArchivedParent(t *testing.T) {
	ctx := context.Background()
	s, uid := setup(t)
	p := mk(t, s, uid, categories.KindExpense, "P", nil, nil)
	c := mk(t, s, uid, categories.KindExpense, "C", &p.ID, nil)
	for _, id := range []uuid.UUID{c.ID, p.ID} {
		_, err := s.Archive(ctx, uid, id)
		testdb.Require(t, err == nil, "archive: %v", err)
	}
	got, err := s.Unarchive(ctx, uid, c.ID)
	testdb.Require(t, err == nil && got.Status == "active", "unarchive child: %v %+v", err, got)
}

func TestUnarchive_OtherUserNotFound(t *testing.T) {
	ctx := context.Background()
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	_, err := s.Archive(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = s.Unarchive(ctx, testdb.NewUser(t, s.Pool), a.ID)
	wantApp(t, err, "not_found", "")
}

// sortOrder 直接讀分類的 sort_order。
func sortOrder(t *testing.T, s *categories.Service, uid, id uuid.UUID) int {
	t.Helper()
	var n int
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT sort_order FROM finance.categories WHERE id = $1`, id).Scan(&n)
	})
	testdb.Require(t, err == nil, "sort_order: %v", err)
	return n
}

func listNames(t *testing.T, s *categories.Service, uid uuid.UUID, kind categories.Kind) string {
	t.Helper()
	cs, err := s.List(context.Background(), uid, kind)
	testdb.Require(t, err == nil, "list: %v", err)
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = c.Name
	}
	return strings.Join(names, ",")
}

// 新增的分類排在同層最後。
func TestCreate_AppendsToSiblings(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	a1 := mk(t, s, uid, categories.KindExpense, "a1", &a.ID, nil)
	a2 := mk(t, s, uid, categories.KindExpense, "a2", &a.ID, nil)
	tag := mk(t, s, uid, categories.KindTag, "T", nil, nil)
	got := []int{sortOrder(t, s, uid, a.ID), sortOrder(t, s, uid, b.ID), sortOrder(t, s, uid, a1.ID), sortOrder(t, s, uid, a2.ID), sortOrder(t, s, uid, tag.ID)}
	testdb.Require(t, fmt.Sprint(got) == "[1 2 1 2 1]", "sort_order %v", got)
}

// 列表為樹狀順序：頂層後面緊接其子分類。
func TestList_TreeOrder(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	mk(t, s, uid, categories.KindExpense, "a1", &a.ID, nil)
	mk(t, s, uid, categories.KindExpense, "b1", &b.ID, nil)
	mk(t, s, uid, categories.KindExpense, "a2", &a.ID, nil)
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "A,a1,a2,B,b1", "list %s", got)
}

// sort_order 相同時依建立時間排序。
func TestList_TieBreaksByCreatedAt(t *testing.T) {
	s, uid := setup(t)
	mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE finance.categories SET sort_order = 1 WHERE id = $1`, b.ID)
		return err
	})
	testdb.Require(t, err == nil, "update: %v", err)
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "A,B", "list %s", got)
}

// 上層不在列表中的子分類仍會列出（當作頂層）。
func TestList_OrphanChildKept(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	inc := mk(t, s, uid, categories.KindIncome, "薪資", nil, nil)
	mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	a1 := mk(t, s, uid, categories.KindExpense, "a1", &a.ID, nil)
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE finance.categories SET parent_id = $1 WHERE id = $2`, inc.ID, a1.ID)
		return err
	})
	testdb.Require(t, err == nil, "update: %v", err)
	got := listNames(t, s, uid, categories.KindExpense)
	// a1 的上層不在支出列表中，以頂層身分依自己的 sort_order（1）排列，與 A 同順序時依建立時間
	testdb.Require(t, got == "A,a1,B", "list %s", got)
}

func reorder(s *categories.Service, uid uuid.UUID, kind categories.Kind, parent *uuid.UUID, ids ...uuid.UUID) error {
	return s.Reorder(context.Background(), uid, kind, parent, ids)
}

func TestReorder_RewritesOrder(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	c := mk(t, s, uid, categories.KindExpense, "C", nil, nil)
	testdb.Require(t, reorder(s, uid, categories.KindExpense, nil, c.ID, a.ID, b.ID) == nil, "reorder")
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "C,A,B", "list %s", got)
}

func TestReorder_ChildrenWithinParent(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	a1 := mk(t, s, uid, categories.KindExpense, "a1", &a.ID, nil)
	a2 := mk(t, s, uid, categories.KindExpense, "a2", &a.ID, nil)
	testdb.Require(t, reorder(s, uid, categories.KindExpense, &a.ID, a2.ID, a1.ID) == nil, "reorder")
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "A,a2,a1,B", "list %s", got)
}

// 已封存、已合併的分類也屬於同層，必須列入。
func TestReorder_IncludesArchivedAndMerged(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	c := mk(t, s, uid, categories.KindExpense, "C", nil, nil)
	_, err := s.Archive(ctx, uid, b.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = s.Merge(ctx, uid, c.ID, a.ID)
	testdb.Require(t, err == nil, "merge: %v", err)
	wantApp(t, reorder(s, uid, categories.KindExpense, nil, a.ID), "conflict", "")
	testdb.Require(t, reorder(s, uid, categories.KindExpense, nil, c.ID, b.ID, a.ID) == nil, "reorder all")
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "C,B,A", "list %s", got)
}

func TestReorder_RejectsDuplicatesAndForeign(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	other := testdb.NewUser(t, s.Pool)
	x := mk(t, s, other, categories.KindExpense, "X", nil, nil)
	wantApp(t, reorder(s, uid, categories.KindExpense, nil, a.ID, a.ID), "conflict", "")
	wantApp(t, reorder(s, uid, categories.KindExpense, nil, b.ID, a.ID, x.ID), "conflict", "")
	wantApp(t, reorder(s, uid, categories.KindExpense, nil, b.ID), "conflict", "")
	wantApp(t, reorder(s, uid, "bogus", nil, b.ID, a.ID), "invalid", "kind")
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "A,B", "list %s", got)
}

func TestReorder_UnmergeKeepsPosition(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	c := mk(t, s, uid, categories.KindExpense, "C", nil, nil)
	_, err := s.Merge(ctx, uid, b.ID, c.ID)
	testdb.Require(t, err == nil, "merge: %v", err)
	_, err = s.Unmerge(ctx, uid, b.ID)
	testdb.Require(t, err == nil, "unmerge: %v", err)
	got := listNames(t, s, uid, categories.KindExpense)
	testdb.Require(t, got == "A,B,C", "list %s", got)
}

// 新增支出時的外鍵檢查會對分類取 KEY SHARE；重新排序不能被它擋住（也不能擋住它），避免與合併等操作死結。
func TestReorder_NotBlockedByKeyShare(t *testing.T) {
	s, uid := setup(t)
	a := mk(t, s, uid, categories.KindExpense, "A", nil, nil)
	b := mk(t, s, uid, categories.KindExpense, "B", nil, nil)
	locked, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
			if _, err := tx.Exec(context.Background(), `SELECT 1 FROM finance.categories WHERE id = $1 FOR KEY SHARE`, a.ID); err != nil {
				close(locked)
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := s.Reorder(ctx, uid, categories.KindExpense, nil, []uuid.UUID{b.ID, a.ID})
	close(release)
	testdb.Require(t, <-done == nil, "key share tx")
	testdb.Require(t, err == nil, "reorder blocked: %v", err)
}
