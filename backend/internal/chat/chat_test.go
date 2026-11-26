package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/auth/authtest"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func setup(t *testing.T) (*chat.Service, uuid.UUID, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	return &chat.Service{Pool: pool}, testdb.NewUser(t, pool), testdb.NewUser(t, pool)
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s", code, field, ae.Code, ae.Field)
}

func appendMsg(t *testing.T, s *chat.Service, uid, cid uuid.UUID, role, content string) chat.Message {
	t.Helper()
	var m chat.Message
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		m, err = chat.AppendMessage(context.Background(), tx, uid, cid, role, content, nil, nil)
		return err
	})
	testdb.Require(t, err == nil, "append: %v", err)
	return m
}

func TestConversations_CreateListArchive(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	a, err := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create: %v", err)
	b, err := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create: %v", err)
	archived := true
	_, err = s.UpdateConversation(ctx, uid, a.ID, nil, &archived, nil)
	testdb.Require(t, err == nil, "archive: %v", err)
	title := "  早餐花費  "
	c, err := s.UpdateConversation(ctx, uid, b.ID, &title, nil, nil)
	testdb.Require(t, err == nil && c.Title == "早餐花費", "title: %v %+v", err, c)
	long := strings.Repeat("字", 61)
	_, err = s.UpdateConversation(ctx, uid, b.ID, &long, nil, nil)
	wantApp(t, err, "invalid", "title")
	list, err := s.ListConversations(ctx, uid, false)
	testdb.Require(t, err == nil && len(list) == 1 && list[0].ID == b.ID, "default list: %v %+v", err, list)
	list, err = s.ListConversations(ctx, uid, true)
	testdb.Require(t, err == nil && len(list) == 2, "all list: %v %+v", err, list)
	testdb.Require(t, s.SetSummary(ctx, uid, b.ID, "摘要", 10) == nil, "summary")
	g, err := s.GetConversation(ctx, uid, b.ID)
	testdb.Require(t, err == nil && g.Summary == "摘要" && g.SummaryUpto == 10, "get: %v %+v", err, g)
	// 涵蓋範圍只能前進。
	wantApp(t, s.SetSummary(ctx, uid, b.ID, "舊摘要", 10), "conflict", "")
	g, _ = s.GetConversation(ctx, uid, b.ID)
	testdb.Require(t, g.Summary == "摘要" && g.SummaryUpto == 10, "regressed: %+v", g)
	wantApp(t, s.SetSummary(ctx, uid, uuid.New(), "x", 20), "not_found", "")
}

func TestAppendMessage_SeqIncrementsAndTouchesConversation(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	for i := int64(1); i <= 3; i++ {
		m := appendMsg(t, s, uid, c.ID, "user", "hi")
		testdb.Require(t, m.Seq == i, "seq want %d got %d", i, m.Seq)
	}
	g, _ := s.GetConversation(ctx, uid, c.ID)
	testdb.Require(t, g.LastActiveAt.After(c.LastActiveAt), "last_active_at not updated")
	ms, err := s.ListMessages(ctx, uid, c.ID, 0, 2)
	testdb.Require(t, err == nil && len(ms) == 2 && ms[0].Seq == 3 && ms[1].Seq == 2, "list: %v %+v", err, ms)
	ms, err = s.ListMessages(ctx, uid, c.ID, 3, 0)
	testdb.Require(t, err == nil && len(ms) == 2 && ms[0].Seq == 2, "before: %v %+v", err, ms)
}

func TestAppendMessage_ConcurrentSeqUnique(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
	var wg sync.WaitGroup
	seqs := make([]int64, 2)
	for i := range seqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
				m, err := chat.AppendMessage(context.Background(), tx, uid, c.ID, "user", "x", nil, nil)
				seqs[i] = m.Seq
				return err
			})
			if err != nil {
				t.Errorf("append: %v", err)
			}
		}()
	}
	wg.Wait()
	testdb.Require(t, seqs[0] != seqs[1] && seqs[0]+seqs[1] == 3, "seqs %v", seqs)
}

func TestMessages_AreInsertOnly(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
	appendMsg(t, s, uid, c.ID, "user", "hi")
	for _, q := range []string{`UPDATE chat.messages SET content = 'x'`, `DELETE FROM chat.messages`} {
		err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), q)
			return err
		})
		var pe *pgconn.PgError
		testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "%s: want 42501, got %v", q, err)
	}
}

func TestRecentMessages_OldestFirst(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
	for i := 0; i < 5; i++ {
		appendMsg(t, s, uid, c.ID, "user", "m")
	}
	var ms []chat.Message
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		ms, err = chat.RecentMessages(context.Background(), tx, c.ID, 3)
		return err
	})
	testdb.Require(t, err == nil && len(ms) == 3 && ms[0].Seq == 3 && ms[2].Seq == 5, "recent: %v %+v", err, ms)
}

func TestInstructions_CRUDAndValidation(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	_, err := s.CreateInstruction(ctx, uid, "   ")
	wantApp(t, err, "invalid", "text")
	_, err = s.CreateInstruction(ctx, uid, strings.Repeat("字", 501))
	wantApp(t, err, "invalid", "text")
	in, err := s.CreateInstruction(ctx, uid, " 回答簡短 ")
	testdb.Require(t, err == nil && in.Text == "回答簡短" && in.Status == "active", "create: %v %+v", err, in)
	st := "bogus"
	_, err = s.UpdateInstruction(ctx, uid, in.ID, nil, &st)
	wantApp(t, err, "invalid", "status")
	txt := "回答詳細"
	in, err = s.UpdateInstruction(ctx, uid, in.ID, &txt, nil)
	testdb.Require(t, err == nil && in.Text == txt, "update: %v %+v", err, in)
	var act []chat.Instruction
	_ = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		act, err = chat.ActiveInstructions(ctx, tx)
		return err
	})
	testdb.Require(t, len(act) == 1, "active %+v", act)
	st = "archived"
	_, err = s.UpdateInstruction(ctx, uid, in.ID, nil, &st)
	testdb.Require(t, err == nil, "archive: %v", err)
	l, _ := s.ListInstructions(ctx, uid, false)
	testdb.Require(t, len(l) == 0, "default list %+v", l)
	l, _ = s.ListInstructions(ctx, uid, true)
	testdb.Require(t, len(l) == 1, "all list %+v", l)
}

func TestChat_OtherUserNotFound(t *testing.T) {
	s, a, b := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, a, "scripted")
	appendMsg(t, s, a, c.ID, "user", "secret")
	in, _ := s.CreateInstruction(ctx, a, "指示")
	_, err := s.GetConversation(ctx, b, c.ID)
	wantApp(t, err, "not_found", "")
	_, err = s.ListMessages(ctx, b, c.ID, 0, 10)
	wantApp(t, err, "not_found", "")
	x := "x"
	_, err = s.UpdateInstruction(ctx, b, in.ID, &x, nil)
	wantApp(t, err, "not_found", "")
	err = db.WithUserTx(ctx, s.Pool, b, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(ctx, tx, b, c.ID, "user", "x", nil, nil)
		return err
	})
	wantApp(t, err, "not_found", "")
}

// 背景產生的標題只寫入仍為空白的標題，不覆寫使用者設定的標題。
func TestSetTitleIfEmpty(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create: %v", err)
	ok, err := s.SetTitleIfEmpty(ctx, uid, c.ID, "自動標題")
	testdb.Require(t, err == nil && ok, "first set: %v %v", ok, err)
	user := "使用者標題"
	_, err = s.UpdateConversation(ctx, uid, c.ID, &user, nil, nil)
	testdb.Require(t, err == nil, "update: %v", err)
	ok, err = s.SetTitleIfEmpty(ctx, uid, c.ID, "另一個自動標題")
	testdb.Require(t, err == nil && !ok, "second set: %v %v", ok, err)
	got, _ := s.GetConversation(ctx, uid, c.ID)
	testdb.Require(t, got.Title == "使用者標題", "title %q", got.Title)
}

// 啟用中的指示最多 50 條；封存後可再新增。帶入提示的指示最多 50 條，由新到舊。
func TestInstructions_ActiveLimit(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	var first chat.Instruction
	for i := range 50 {
		in, err := s.CreateInstruction(ctx, uid, fmt.Sprintf("指示%02d", i))
		testdb.Require(t, err == nil, "create %d: %v", i, err)
		if i == 0 {
			first = in
		}
	}
	_, err := s.CreateInstruction(ctx, uid, "第 51 條")
	wantApp(t, err, "invalid", "text")
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Message == "啟用中的分析指示最多 50 條", "message %v", err)

	archived := "archived"
	_, err = s.UpdateInstruction(ctx, uid, first.ID, nil, &archived)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = s.CreateInstruction(ctx, uid, "第 51 條")
	testdb.Require(t, err == nil, "create after archive: %v", err)

	// 繞過上限直接新增（例如同時新增）：提示只帶最新的 50 條。
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO chat.user_instructions (user_id, text, created_at) VALUES ($1, '最新', now() + interval '1 hour')`, uid)
		if err != nil {
			return err
		}
		ins, err := chat.ActiveInstructions(ctx, tx)
		if err != nil {
			return err
		}
		testdb.Require(t, len(ins) == 50 && ins[0].Text == "最新", "active %d first %q", len(ins), ins[0].Text)
		return nil
	})
	testdb.Require(t, err == nil, "active: %v", err)
}

// 建立對話時保存模型，重新讀取仍是同一個模型。
func TestCreateConversation_StoresModel(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, uid, "m1")
	testdb.Require(t, err == nil && c.Model == "m1", "create: %v %+v", err, c)
	got, err := s.GetConversation(ctx, uid, c.ID)
	testdb.Require(t, err == nil && got.Model == "m1", "get: %v %+v", err, got)
}

// 更新時帶 model 才改，傳 nil 則維持原值。
func TestUpdateConversation_Model(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "m1")
	m2 := "m2"
	got, err := s.UpdateConversation(ctx, uid, c.ID, nil, nil, &m2)
	testdb.Require(t, err == nil && got.Model == "m2", "set model: %v %+v", err, got)
	title := "標題"
	got, err = s.UpdateConversation(ctx, uid, c.ID, &title, nil, nil)
	testdb.Require(t, err == nil && got.Model == "m2" && got.Title == "標題", "nil keeps: %v %+v", err, got)
}

func modelHandler(t *testing.T) (http.Handler, *chat.Service) {
	t.Helper()
	pool := testdb.New(t)
	svc := &chat.Service{Pool: pool}
	r := server.NewRouter(pool, authtest.Verifier{})
	(&chat.Handler{Svc: svc, ModelNames: func() []string { return []string{"a", "b"} }}).Register(r.Authed)
	return r.Handler(), svc
}

func doReq(h http.Handler, method, path, user, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test:"+user)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// 模型清單與預設模型（第一個）；新對話使用預設模型。
func TestHandler_Models(t *testing.T) {
	h, _ := modelHandler(t)
	rec := doReq(h, "GET", "/v1/models", "alice", "")
	testdb.Require(t, rec.Code == http.StatusOK, "models: %d %s", rec.Code, rec.Body)
	var models struct {
		Items   []string `json:"items"`
		Default string   `json:"default"`
	}
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &models) == nil &&
		len(models.Items) == 2 && models.Items[0] == "a" && models.Items[1] == "b" && models.Default == "a", "body %s", rec.Body)
	rec = doReq(h, "POST", "/v1/conversations", "alice", "{}")
	var c chat.Conversation
	testdb.Require(t, rec.Code == http.StatusCreated && json.Unmarshal(rec.Body.Bytes(), &c) == nil && c.Model == "a",
		"create: %d %s", rec.Code, rec.Body)
}

// PATCH 的 model 必須在清單內，否則回 400 並指出 model 欄位。
func TestHandler_PatchModelRejectsUnknown(t *testing.T) {
	h, _ := modelHandler(t)
	rec := doReq(h, "POST", "/v1/conversations", "alice", "{}")
	var c chat.Conversation
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &c) == nil, "decode: %s", rec.Body)
	path := "/v1/conversations/" + c.ID.String()
	rec = doReq(h, "PATCH", path, "alice", `{"model":"zzz"}`)
	var e struct {
		Error struct {
			Field string `json:"field"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	testdb.Require(t, rec.Code == http.StatusBadRequest && e.Error.Field == "model", "unknown: %d %s", rec.Code, rec.Body)
	rec = doReq(h, "PATCH", path, "alice", `{"model":"b"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"model":"b"`), "valid: %d %s", rec.Code, rec.Body)
}

// 累計用量端點：別人的對話回 404，自己的回 200 並含 by_model。
func TestHandler_ConversationUsage(t *testing.T) {
	h, _ := modelHandler(t)
	rec := doReq(h, "POST", "/v1/conversations", "alice", "{}")
	var c chat.Conversation
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &c) == nil, "decode: %s", rec.Body)
	path := "/v1/conversations/" + c.ID.String() + "/usage"
	rec = doReq(h, "GET", path, "bob", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user: %d %s", rec.Code, rec.Body)
	rec = doReq(h, "GET", path, "alice", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"by_model"`), "own: %d %s", rec.Code, rec.Body)
}

// 模型清單未設定或為空時，Register 在啟動就 panic，而不是等到請求才出錯。
func TestHandler_RegisterRejectsEmptyModels(t *testing.T) {
	noop := func(string, http.Handler) {}
	for name, fn := range map[string]func() []string{
		"nil": nil,
		"空清單": func() []string { return nil },
	} {
		func() {
			defer func() {
				testdb.Require(t, recover() != nil, "%s: 應 panic", name)
			}()
			(&chat.Handler{ModelNames: fn}).Register(noop)
		}()
	}
}
