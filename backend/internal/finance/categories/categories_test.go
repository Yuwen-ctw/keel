package categories_test

import (
	"context"
	"errors"
	"testing"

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
