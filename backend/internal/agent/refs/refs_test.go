package refs_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/agent/refs"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type fixture struct {
	pool *pgxpool.Pool
	uid  uuid.UUID
	conv uuid.UUID
}

func setup(t *testing.T) fixture {
	t.Helper()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	return fixture{pool: pool, uid: uid, conv: newConv(t, pool, uid)}
}

func newConv(t *testing.T, pool *pgxpool.Pool, uid uuid.UUID) uuid.UUID {
	t.Helper()
	c, err := (&chat.Service{Pool: pool}).CreateConversation(context.Background(), uid, "test-model")
	testdb.Require(t, err == nil, "create conversation: %v", err)
	return c.ID
}

// tx 在使用者身分的交易中執行 fn，失敗即中止測試。
func (f fixture) tx(t *testing.T, fn func(tx pgx.Tx) error) {
	t.Helper()
	err := db.WithUserTx(context.Background(), f.pool, f.uid, fn)
	testdb.Require(t, err == nil, "tx: %v", err)
}

func (f fixture) category(t *testing.T, name, status string) (uuid.UUID, int) {
	t.Helper()
	var id uuid.UUID
	var no int
	f.tx(t, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`INSERT INTO finance.categories (user_id, kind, name, status) VALUES ($1, 'expense', $2, $3) RETURNING id, ref_no`,
			f.uid, name, status).Scan(&id, &no)
	})
	return id, no
}

func (f fixture) encode(t *testing.T, r *refs.Registry, v any) any {
	t.Helper()
	var out any
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		out, err = r.Encode(context.Background(), tx, v)
		return err
	})
	return out
}

func (f fixture) resolve(r *refs.Registry, code string, want refs.Kind) (uuid.UUID, error) {
	var id uuid.UUID
	err := db.WithUserTx(context.Background(), f.pool, f.uid, func(tx pgx.Tx) error {
		var err error
		id, err = r.Resolve(context.Background(), tx, code, want)
		return err
	})
	return id, err
}

func requireInvalid(t *testing.T, err error, msg string) {
	t.Helper()
	ae, ok := errors.AsType[*apperr.Error](err)
	testdb.Require(t, ok && ae.Code == "invalid" && ae.Message == msg, "want invalid %q, got %v", msg, err)
}

func TestEncodeReplacesOnlyWholeUUIDStrings(t *testing.T) {
	f := setup(t)
	id := uuid.New()
	r := refs.New(f.conv, f.uid)
	out := f.encode(t, r, map[string]any{"id": id.String(), "note": "see " + id.String() + " here"})
	m := out.(map[string]any)
	testdb.Require(t, m["id"] == "r1", "id = %v", m["id"])
	testdb.Require(t, m["note"] == "see "+id.String()+" here", "note changed: %v", m["note"])
}

func TestEncodeKeysAndNilUUID(t *testing.T) {
	f := setup(t)
	id := uuid.New()
	r := refs.New(f.conv, f.uid)
	// 以 UUID 為鍵的物件：鍵換成代號（規則同值）；nil UUID 不是記錄 ID，原樣保留。
	out := f.encode(t, r, map[string]any{
		"by_id": map[uuid.UUID]int{id: 3},
		"nil":   uuid.Nil.String(),
		"ref":   id.String(),
	}).(map[string]any)
	byID := out["by_id"].(map[string]any)
	testdb.Require(t, len(byID) == 1 && fmt.Sprint(byID["r1"]) == "3", "by_id = %v", byID)
	testdb.Require(t, out["ref"] == "r1", "ref = %v", out["ref"])
	testdb.Require(t, out["nil"] == uuid.Nil.String(), "nil = %v", out["nil"])
}

func TestEncodeReusesCode(t *testing.T) {
	f := setup(t)
	id := uuid.New()
	r := refs.New(f.conv, f.uid)
	type row struct {
		ID uuid.UUID `json:"id"`
	}
	a := f.encode(t, r, row{ID: id}).(map[string]any)["id"]
	b := f.encode(t, r, []any{map[string]any{"x": id.String()}}).([]any)[0].(map[string]any)["x"]
	testdb.Require(t, a == "r1" && b == "r1", "codes %v %v", a, b)
	// 另一個 Registry（同對話之後的訊息）沿用同一個代號。
	c := f.encode(t, refs.New(f.conv, f.uid), id.String())
	testdb.Require(t, c == "r1", "later message code %v", c)
}

func TestUserLevelCodesStable(t *testing.T) {
	f := setup(t)
	f.category(t, "甲", "active")
	id, no := f.category(t, "乙", "active")
	want := fmt.Sprintf("c%d", no)
	got1 := f.encode(t, refs.New(f.conv, f.uid), id.String())
	conv2 := newConv(t, f.pool, f.uid)
	got2 := f.encode(t, refs.New(conv2, f.uid), id.String())
	testdb.Require(t, got1 == want && got2 == want, "codes %v %v, want %s", got1, got2, want)
	// 使用者層級代號不佔用對話層級流水號：之後的 r 代號仍從 1 起。
	got3 := f.encode(t, refs.New(f.conv, f.uid), uuid.NewString())
	testdb.Require(t, got3 == "r1", "conversation-level code %v", got3)
}

func TestClassifyKinds(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cat, cno := f.category(t, "甲", "active")
	var acc, inst, ev, line, att uuid.UUID
	var ano, ino int
	f.tx(t, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO finance.accounts (user_id, name, type, currency) VALUES ($1, '現金', 'cash', 'TWD') RETURNING id, ref_no`, f.uid).Scan(&acc, &ano); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO finance.instruments (user_id, symbol, market, currency, asset_class) VALUES ($1, '0050', 'TW', 'TWD', 'equity') RETURNING id, ref_no`, f.uid).Scan(&inst, &ino); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on) VALUES ($1, 'general', 'draft', '2026-12-01') RETURNING id`, f.uid).Scan(&ev); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO finance.balance_snapshots (user_id, event_id, account_id, amount) VALUES ($1, $2, $3, 1) RETURNING id`, f.uid, ev, acc).Scan(&line); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO chat.attachments (user_id, content_type, size_bytes, sha256, storage_key) VALUES ($1, 'image/png', 1, 'x', $2) RETURNING id`, f.uid, uuid.NewString()).Scan(&att)
	})
	unknown := uuid.New()
	r := refs.New(f.conv, f.uid)
	out := f.encode(t, r, []uuid.UUID{cat, acc, inst, ev, line, att, unknown}).([]any)
	want := []any{fmt.Sprintf("c%d", cno), fmt.Sprintf("a%d", ano), fmt.Sprintf("i%d", ino), "e1", "x1", "p1", "r1"}
	testdb.Require(t, fmt.Sprint(out) == fmt.Sprint(want), "got %v, want %v", out, want)
	for i, k := range []refs.Kind{refs.Category, refs.Account, refs.Instrument, refs.Event, refs.Line, refs.Attachment, refs.Record} {
		id, err := f.resolve(r, want[i].(string), k)
		ids := []uuid.UUID{cat, acc, inst, ev, line, att, unknown}
		testdb.Require(t, err == nil && id == ids[i], "resolve %v: %v %v", want[i], id, err)
	}
}

func TestEncodeTextKeepsUnknownUUID(t *testing.T) {
	f := setup(t)
	cat, no := f.category(t, "甲", "active")
	unknown := uuid.New()
	r := refs.New(f.conv, f.uid)
	var got string
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		got, err = r.EncodeText(context.Background(), tx, "分類 "+cat.String()+"，其他 "+unknown.String())
		return err
	})
	want := fmt.Sprintf("分類 c%d，其他 %s", no, unknown)
	testdb.Require(t, got == want, "got %q, want %q", got, want)
}

// EncodeTexts 依文字順序配發，同一 UUID 在不同段落用同一個代號；沒有 UUID 時不鎖對話列也不寫入。
func TestEncodeTextsOrderAndReuse(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var a, b uuid.UUID
	f.tx(t, func(tx pgx.Tx) error {
		for _, id := range []*uuid.UUID{&a, &b} {
			if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on) VALUES ($1, 'general', 'draft', '2026-12-01') RETURNING id`, f.uid).Scan(id); err != nil {
				return err
			}
		}
		return nil
	})
	r := refs.New(f.conv, f.uid)
	var got []string
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		got, err = r.EncodeTexts(ctx, tx, []string{"沒有", b.String() + " " + a.String(), "再提 " + b.String()})
		return err
	})
	testdb.Require(t, fmt.Sprint(got) == fmt.Sprint([]string{"沒有", "e1 e2", "再提 e1"}), "got %q", got)

	// 對話不存在也不出錯：沒有 UUID 時不鎖對話列、不查資料庫。
	other := refs.New(uuid.New(), f.uid)
	f.tx(t, func(tx pgx.Tx) error {
		out, err := other.EncodeTexts(ctx, tx, []string{"e1 與 x3"})
		testdb.Require(t, err == nil && out[0] == "e1 與 x3", "got %q %v", out, err)
		return nil
	})
}

// UserCodes 只回使用者層級代號，不寫入對話代號表（未經 PreShow 的代號仍尚未查看）。
func TestUserCodes(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cat, cno := f.category(t, "甲", "active")
	var ev uuid.UUID
	var codes map[uuid.UUID]string
	f.tx(t, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on) VALUES ($1, 'general', 'draft', '2026-12-01') RETURNING id`, f.uid).Scan(&ev); err != nil {
			return err
		}
		var err error
		codes, err = refs.UserCodes(ctx, tx, []uuid.UUID{cat, ev, uuid.New()})
		return err
	})
	testdb.Require(t, len(codes) == 1 && codes[cat] == fmt.Sprintf("c%d", cno), "codes %v", codes)
	r := refs.New(f.conv, f.uid)
	_, err := f.resolve(r, codes[cat], refs.Category)
	requireInvalid(t, err, "這些代號尚未查看")
	r.PreShow(codes[cat])
	id, err := f.resolve(r, codes[cat], refs.Category)
	testdb.Require(t, err == nil && id == cat, "resolve after PreShow: %v %v", id, err)
}

func TestResolveErrors(t *testing.T) {
	f := setup(t)
	r := refs.New(f.conv, f.uid)
	id := uuid.New()
	code := f.encode(t, r, id.String()).(string)

	_, err := f.resolve(r, id.String(), refs.Record)
	requireInvalid(t, err, "請使用代號")
	_, err = f.resolve(r, "r99", refs.Record)
	requireInvalid(t, err, "代號不存在")
	_, err = f.resolve(r, "zz", refs.Record)
	requireInvalid(t, err, "代號不存在")
	_, err = f.resolve(r, code, refs.Category)
	requireInvalid(t, err, "代號種類不符，應為分類")

	// 已配發但尚未輸出（清單未讀的頁）。
	var info refs.ListInfo
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		info, err = r.NewList(context.Background(), tx, refs.Record, nil, []uuid.UUID{uuid.New()})
		return err
	})
	testdb.Require(t, info.Code == "L1" && info.Total == 1 && info.Pages == 1, "list %+v", info)
	_, err = f.resolve(r, "r2", refs.Record)
	requireInvalid(t, err, "這些代號尚未查看")
	// 使用者層級代號也要擋：沒輸出過的分類流水號。
	_, no := f.category(t, "封存", "archived")
	_, err = f.resolve(r, fmt.Sprintf("c%d", no), refs.Category)
	requireInvalid(t, err, "這些代號尚未查看")

	// 任何種類：不檢查種類，其他檢查照常。
	got, err := f.resolve(r, code, refs.AnyKind)
	testdb.Require(t, err == nil && got == id, "any kind: %v %v", got, err)
	_, err = f.resolve(r, "r2", refs.AnyKind)
	requireInvalid(t, err, "這些代號尚未查看")
	_, err = f.resolve(r, id.String(), refs.AnyKind)
	requireInvalid(t, err, "請使用代號")

	// 前後空白一律先去除。
	got, err = f.resolve(r, " "+code+" ", refs.Record)
	testdb.Require(t, err == nil && got == id, "trimmed: %v %v", got, err)

	// 清單代號不是記錄代號：記錄欄位收到 L 回 invalid；want 為 List 是呼叫端誤用。
	_, err = f.resolve(r, info.Code, refs.AnyKind)
	requireInvalid(t, err, "清單代號不是記錄代號，只能用於清單參數")
	_, err = f.resolve(r, info.Code, refs.Event)
	requireInvalid(t, err, "代號種類不符，應為事件")
	_, err = f.resolve(r, info.Code, refs.List)
	_, isApp := errors.AsType[*apperr.Error](err)
	testdb.Require(t, err != nil && !isApp, "want List should be a programming error, got %v", err)
}

func TestPreShownCategoriesResolvable(t *testing.T) {
	f := setup(t)
	active, ano := f.category(t, "使用中", "active")
	archived, rno := f.category(t, "已封存", "archived")
	r := refs.New(f.conv, f.uid)
	r.PreShow(fmt.Sprintf("c%d", ano)) // 系統提示列出的分類

	got, err := f.resolve(r, fmt.Sprintf("c%d", ano), refs.Category)
	testdb.Require(t, err == nil && got == active, "pre-shown: %v %v", got, err)
	archCode := fmt.Sprintf("c%d", rno)
	_, err = f.resolve(r, archCode, refs.Category)
	requireInvalid(t, err, "這些代號尚未查看")

	testdb.Require(t, f.encode(t, r, archived.String()) == archCode, "archived encode")
	got, err = f.resolve(refs.New(f.conv, f.uid), archCode, refs.Category)
	testdb.Require(t, err == nil && got == archived, "archived after output: %v %v", got, err)
}

func TestListContiguousAndPages(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	r := refs.New(f.conv, f.uid)
	pre := f.encode(t, r, uuid.NewString()) // 先佔用 r1，清單成員從 r2 起
	testdb.Require(t, pre == "r1", "pre %v", pre)
	ids := make([]uuid.UUID, 1000)
	for i := range ids {
		ids[i] = uuid.New()
	}
	var info refs.ListInfo
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		info, err = r.NewList(ctx, tx, refs.Record, map[string]any{"q": "x"}, ids)
		return err
	})
	testdb.Require(t, info.Code == "L1" && info.Total == 1000 && info.Pages == 4, "info %+v", info)

	page := func(n int) ([]string, []uuid.UUID) {
		var codes []string
		var got []uuid.UUID
		f.tx(t, func(tx pgx.Tx) error {
			var err error
			codes, got, err = r.ListPage(ctx, tx, info.Code, n)
			return err
		})
		return codes, got
	}
	codes, got := page(1)
	testdb.Require(t, len(codes) == 300 && codes[0] == "r2" && codes[299] == "r301" && got[0] == ids[0] && got[299] == ids[299], "page 1: %d %v %v", len(codes), codes[0], codes[len(codes)-1])

	expand := func(sel, mode string) ([]uuid.UUID, error) {
		var out []uuid.UUID
		err := db.WithUserTx(ctx, f.pool, f.uid, func(tx pgx.Tx) error {
			var err error
			out, err = r.ExpandSelection(ctx, tx, info.Code, sel, mode)
			return err
		})
		return out, err
	}
	_, err := expand("r2-r10", "include")
	requireInvalid(t, err, "清單還有第 2 頁尚未查看")
	// 第 4 頁讀了但第 2、3 頁沒讀：回最小未讀頁。
	codes, _ = page(4)
	testdb.Require(t, len(codes) == 100 && codes[99] == "r1001", "page 4: %d", len(codes))
	_, err = expand("", "exclude")
	requireInvalid(t, err, "清單還有第 2 頁尚未查看")
	page(2)
	page(3)

	sel, err := expand("r2-r4, r10", "include")
	testdb.Require(t, err == nil && len(sel) == 4 && sel[0] == ids[0] && sel[2] == ids[2] && sel[3] == ids[8], "include: %v %v", len(sel), err)
	all, err := expand("", "exclude")
	testdb.Require(t, err == nil && len(all) == 1000, "exclude all: %d %v", len(all), err)
	rest, err := expand("r2-r1000", "exclude")
	testdb.Require(t, err == nil && len(rest) == 1 && rest[0] == ids[999], "exclude: %d %v", len(rest), err)
	_, err = expand("r1", "include")
	requireInvalid(t, err, "「r1」不屬於清單 L1")
	_, err = expand("r5-r3", "include")
	requireInvalid(t, err, "「r5-r3」範圍格式錯誤")
	_, err = expand("", "include")
	requireInvalid(t, err, "選取結果為 0 筆")
	// 給 UUID（單一或範圍端點）回「請使用代號」，不是範圍格式錯誤。
	_, err = expand(ids[0].String(), "include")
	requireInvalid(t, err, "請使用代號")
	_, err = expand("r2-"+ids[3].String(), "include")
	requireInvalid(t, err, "請使用代號")

	// 同一個 UUID 在第二份清單有不同代號，對到同一筆。
	var info2 refs.ListInfo
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		info2, err = r.NewList(ctx, tx, refs.Record, nil, ids[:1])
		return err
	})
	testdb.Require(t, info2.Code == "L2", "second list %+v", info2)
	var c2 []string
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		c2, _, err = r.ListPage(ctx, tx, info2.Code, 1)
		return err
	})
	testdb.Require(t, len(c2) == 1 && c2[0] == "r1002", "second list codes %v", c2)
	got2, err := f.resolve(r, "r1002", refs.Record)
	testdb.Require(t, err == nil && got2 == ids[0], "second list member %v %v", got2, err)

	// 超過上限不建立清單。
	err = db.WithUserTx(ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := r.NewList(ctx, tx, refs.Record, nil, make([]uuid.UUID, 1001))
		return err
	})
	requireInvalid(t, err, "符合 1,001 筆，超過清單上限 1,000 筆，請縮小條件")
}

func TestConcurrentSameUUID(t *testing.T) {
	f := setup(t)
	id := uuid.NewString()
	const workers = 8
	codes := make([]any, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			errs[w] = db.WithUserTx(context.Background(), f.pool, f.uid, func(tx pgx.Tx) error {
				var err error
				codes[w], err = refs.New(f.conv, f.uid).Encode(context.Background(), tx, id)
				return err
			})
		})
	}
	wg.Wait()
	for w := range workers {
		testdb.Require(t, errs[w] == nil && codes[w] == "r1", "worker %d: %v %v", w, codes[w], errs[w])
	}
	var n int
	f.tx(t, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM chat.ref_codes WHERE conversation_id = $1 AND target = $2`, f.conv, id).Scan(&n)
	})
	testdb.Require(t, n == 1, "ref_codes rows = %d", n)
}

func TestConcurrentAllocation(t *testing.T) {
	f := setup(t)
	const workers, per = 8, 5
	results := make([][]any, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			ids := make([]string, per)
			for i := range ids {
				ids[i] = uuid.NewString()
			}
			errs[w] = db.WithUserTx(context.Background(), f.pool, f.uid, func(tx pgx.Tx) error {
				out, err := refs.New(f.conv, f.uid).Encode(context.Background(), tx, ids)
				if err == nil {
					results[w] = out.([]any)
				}
				return err
			})
		})
	}
	wg.Wait()
	seen := map[any]bool{}
	for w := range workers {
		testdb.Require(t, errs[w] == nil, "worker %d: %v", w, errs[w])
		for _, c := range results[w] {
			testdb.Require(t, !seen[c], "duplicate code %v", c)
			seen[c] = true
		}
	}
	testdb.Require(t, len(seen) == workers*per, "got %d codes", len(seen))
}

// 選取語法接受全形逗號與空白，重複與重疊的段落去重；SelectMembers 回傳全部成員與勾選狀態。
func TestSelectionFullWidthComma(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	r := refs.New(f.conv, f.uid)
	ids := make([]uuid.UUID, 6)
	for i := range ids {
		ids[i] = uuid.New()
	}
	var codes []string
	f.tx(t, func(tx pgx.Tx) error {
		info, err := r.NewList(ctx, tx, refs.Line, nil, ids)
		if err != nil {
			return err
		}
		codes, _, err = r.ListPage(ctx, tx, info.Code, 1)
		return err
	})
	var members []refs.Member
	var selected []bool
	f.tx(t, func(tx pgx.Tx) error {
		var err error
		members, selected, err = r.SelectMembers(ctx, tx, "L1", fmt.Sprintf(" %s-%s，%s ， %s-%s,%s", codes[0], codes[2], codes[1], codes[4], codes[5], codes[5]), "")
		return err
	})
	testdb.Require(t, len(members) == 6 && members[3].Code == codes[3] && members[3].ID == ids[3], "members %v", members)
	want := []bool{true, true, true, false, true, true}
	testdb.Require(t, fmt.Sprint(selected) == fmt.Sprint(want), "selected %v", selected)
	info, err := func() (info refs.ListInfo, err error) {
		err = db.WithUserTx(ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
			info, err = r.LookupList(ctx, tx, "L1")
			return err
		})
		return
	}()
	testdb.Require(t, err == nil && info.Code == "L1" && info.Total == 6 && info.Pages == 1 && info.Kind == refs.Line, "lookup %+v %v", info, err)
}

// 物件鍵換成代號後與同一物件的其他鍵相同時回程式錯誤，不靜默覆蓋其中一個值。
func TestEncodeKeyCollision(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	encodeErr := func(v any) error {
		var err error
		_ = db.WithUserTx(ctx, f.pool, f.uid, func(tx pgx.Tx) error {
			_, err = refs.New(f.conv, f.uid).Encode(ctx, tx, v)
			return err
		})
		return err
	}
	// 大小寫不同的同一 UUID
	id := uuid.New()
	err := encodeErr(map[string]any{id.String(): 1, strings.ToUpper(id.String()): 2})
	_, isApp := errors.AsType[*apperr.Error](err)
	testdb.Require(t, err != nil && !isApp, "case collision: want programming error, got %v", err)

	// UUID 換成的代號 x1 與既有的字面鍵 x1 相同
	var line uuid.UUID
	f.tx(t, func(tx pgx.Tx) error {
		var acc, ev uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO finance.accounts (user_id, name, type, currency) VALUES ($1, '現金', 'cash', 'TWD') RETURNING id`, f.uid).Scan(&acc); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on) VALUES ($1, 'general', 'draft', '2026-12-01') RETURNING id`, f.uid).Scan(&ev); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO finance.balance_snapshots (user_id, event_id, account_id, amount) VALUES ($1, $2, $3, 1) RETURNING id`, f.uid, ev, acc).Scan(&line)
	})
	err = encodeErr(map[string]any{"x1": "literal", line.String(): "record"})
	_, isApp = errors.AsType[*apperr.Error](err)
	testdb.Require(t, err != nil && !isApp, "literal collision: want programming error, got %v", err)

	// 不重複時照常換成代號
	out := f.encode(t, refs.New(f.conv, f.uid), map[string]any{"y1": "literal", line.String(): "record"}).(map[string]any)
	testdb.Require(t, len(out) == 2 && out["y1"] == "literal" && out["x1"] == "record", "out = %v", out)
}
