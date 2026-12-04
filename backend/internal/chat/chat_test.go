package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/auth/authtest"
	"keel/internal/chat"
	"keel/internal/core/events"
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
		m, err = chat.AppendMessage(context.Background(), tx, uid, cid, role, content, nil, nil, "")
		return err
	})
	testdb.Require(t, err == nil, "append: %v", err)
	return m
}

func TestConversations_CreateListUpdate(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	a, err := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create: %v", err)
	b, err := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create: %v", err)
	title := "  早餐花費  "
	c, err := s.UpdateConversation(ctx, uid, b.ID, &title, nil)
	testdb.Require(t, err == nil && c.Title == "早餐花費", "title: %v %+v", err, c)
	long := strings.Repeat("字", 61)
	_, err = s.UpdateConversation(ctx, uid, b.ID, &long, nil)
	wantApp(t, err, "invalid", "title")
	// 列出使用者全部對話，最近活動的在前。
	list, err := s.ListConversations(ctx, uid)
	testdb.Require(t, err == nil && len(list) == 2 && list[0].ID == b.ID && list[1].ID == a.ID, "list: %v %+v", err, list)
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
				m, err := chat.AppendMessage(context.Background(), tx, uid, c.ID, "user", "x", nil, nil, "")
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

// 訊息不可修改；刪除只經由 DeleteConversation。
func TestMessages_NotUpdatable(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
	appendMsg(t, s, uid, c.ID, "user", "hi")
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE chat.messages SET content = 'x'`)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "want 42501, got %v", err)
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
		_, err := chat.AppendMessage(ctx, tx, b, c.ID, "user", "x", nil, nil, "")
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
	_, err = s.UpdateConversation(ctx, uid, c.ID, &user, nil)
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
	got, err := s.UpdateConversation(ctx, uid, c.ID, nil, &m2)
	testdb.Require(t, err == nil && got.Model == "m2", "set model: %v %+v", err, got)
	title := "標題"
	got, err = s.UpdateConversation(ctx, uid, c.ID, &title, nil)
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

// 對話資訊端點：別人的對話回 404，自己的回 200 並含 messages 與 by_model；對話物件沒有 archived。
func TestHandler_ConversationStats(t *testing.T) {
	h, _ := modelHandler(t)
	rec := doReq(h, "POST", "/v1/conversations", "alice", "{}")
	var c chat.Conversation
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &c) == nil, "decode: %s", rec.Body)
	testdb.Require(t, !strings.Contains(rec.Body.String(), "archived"), "對話物件不應有 archived：%s", rec.Body)
	path := "/v1/conversations/" + c.ID.String() + "/stats"
	rec = doReq(h, "GET", path, "bob", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user: %d %s", rec.Code, rec.Body)
	rec = doReq(h, "GET", path, "alice", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"messages":0`) &&
		strings.Contains(rec.Body.String(), `"by_model":[]`), "own: %d %s", rec.Code, rec.Body)
}

// PATCH 不再接受 archived：httpx.DecodeJSON 拒絕未知欄位，回 400。
func TestHandler_PatchRejectsArchived(t *testing.T) {
	h, _ := modelHandler(t)
	rec := doReq(h, "POST", "/v1/conversations", "alice", "{}")
	var c chat.Conversation
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &c) == nil, "decode: %s", rec.Body)
	rec = doReq(h, "PATCH", "/v1/conversations/"+c.ID.String(), "alice", `{"archived":true}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "archived patch: %d %s", rec.Code, rec.Body)
}

// insertEvent 以 keel_app 身分新增一筆事件；sourceRef 非空時 source_type 為 chat。
func insertEvent(t *testing.T, s *chat.Service, uid uuid.UUID, status, sourceRef string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		var srcType, srcRef *string
		if sourceRef != "" {
			st := "chat"
			srcType, srcRef = &st, &sourceRef
		}
		return tx.QueryRow(context.Background(),
			`INSERT INTO core.events (user_id, kind, status, occurred_on, source_type, source_ref, confirmed_at)
			 VALUES ($1, 'general', $2, current_date, $3, $4, CASE WHEN $2 = 'confirmed' THEN now() END) RETURNING id`,
			uid, status, srcType, srcRef).Scan(&id)
	})
	testdb.Require(t, err == nil, "insert event: %v", err)
	return id
}

// setEventStatus 把草稿確認或捨棄。
func appendMsgWithEvents(t *testing.T, s *chat.Service, uid, cid uuid.UUID, eventIDs ...uuid.UUID) chat.Message {
	t.Helper()
	var m chat.Message
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		m, err = chat.AppendMessage(context.Background(), tx, uid, cid, "assistant", "已記錄", nil, eventIDs, "")
		return err
	})
	testdb.Require(t, err == nil, "append: %v", err)
	return m
}

func eventExists(t *testing.T, s *chat.Service, uid, id uuid.UUID, status string) bool {
	t.Helper()
	var n int
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM core.events WHERE id = $1 AND status = $2`, id, status).Scan(&n)
	})
	testdb.Require(t, err == nil, "event exists: %v", err)
	return n == 1
}

func messageCount(t *testing.T, s *chat.Service, uid, cid uuid.UUID) int {
	t.Helper()
	var n int
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM chat.messages WHERE conversation_id = $1`, cid).Scan(&n)
	})
	testdb.Require(t, err == nil, "message count: %v", err)
	return n
}

// 沒有草稿：對話與訊息一併刪除，之後讀取回 not_found。
func TestDeleteConversation_Deletes(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	appendMsg(t, s, uid, c.ID, "assistant", "好的")
	keep, _ := s.CreateConversation(ctx, uid, "scripted")
	appendMsg(t, s, uid, keep.ID, "user", "保留")

	testdb.Require(t, s.DeleteConversation(ctx, uid, c.ID) == nil, "delete")
	_, err := s.GetConversation(ctx, uid, c.ID)
	wantApp(t, err, "not_found", "")
	testdb.Require(t, messageCount(t, s, uid, c.ID) == 0, "訊息應已刪除")
	testdb.Require(t, messageCount(t, s, uid, keep.ID) == 1, "其他對話的訊息應保留")
	wantApp(t, s.DeleteConversation(ctx, uid, c.ID), "not_found", "")
}

// 刪除後用量列保留：今日 token 合計不變，三個 ID 清為 NULL（以 keel_app 身分刪除）。
func TestDeleteConversation_KeepsUsage(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	u := appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	a := appendMsg(t, s, uid, c.ID, "assistant", "好的")
	testdb.Require(t, insertUsage(t, s, uid, c.ID, &u.ID, &a.ID,
		chat.LLMCall{Kind: "reply", Model: "m", PromptTokens: 100, OutputTokens: 10}) == nil, "insert usage")
	testdb.Require(t, insertUsage(t, s, uid, c.ID, nil, nil,
		chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 20, OutputTokens: 2}) == nil, "insert title usage")
	since := time.Now().Add(-time.Hour)
	before := tokensSince(t, s, uid, since)

	testdb.Require(t, s.DeleteConversation(ctx, uid, c.ID) == nil, "delete")
	testdb.Require(t, tokensSince(t, s, uid, since) == before && before == 132, "tokens %d → %d", before, tokensSince(t, s, uid, since))
	var n int
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM chat.llm_usage
			WHERE conversation_id IS NULL AND user_message_id IS NULL AND assistant_message_id IS NULL`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 2, "用量列應保留且 ID 為 NULL: %v %d", err, n)
}

// 已確認與已捨棄的事件不擋刪除，刪除後仍在。
func TestDeleteConversation_KeepsEvents(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	confirmed := insertEvent(t, s, uid, "confirmed", "")
	discarded := insertEvent(t, s, uid, "discarded", "")
	appendMsgWithEvents(t, s, uid, c.ID, confirmed, discarded)

	testdb.Require(t, s.DeleteConversation(ctx, uid, c.ID) == nil, "delete")
	testdb.Require(t, eventExists(t, s, uid, confirmed, "confirmed"), "已確認事件應保留")
	testdb.Require(t, eventExists(t, s, uid, discarded, "discarded"), "已捨棄事件應保留")
}

// 對話還有草稿（以 event_ids 或 source_ref 連結）時照常刪除；草稿保留原狀，仍可確認或捨棄。
func TestDeleteConversation_WithDrafts(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	byIDs := insertEvent(t, s, uid, "draft", "")
	appendMsgWithEvents(t, s, uid, c.ID, byIDs)
	m := appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	byRef := insertEvent(t, s, uid, "draft", m.ID.String())

	testdb.Require(t, s.DeleteConversation(ctx, uid, c.ID) == nil, "有草稿也應可刪除")
	_, err := s.GetConversation(ctx, uid, c.ID)
	wantApp(t, err, "not_found", "")
	testdb.Require(t, messageCount(t, s, uid, c.ID) == 0, "訊息應已刪除")
	testdb.Require(t, eventExists(t, s, uid, byIDs, "draft") && eventExists(t, s, uid, byRef, "draft"), "草稿應保留為 draft")
	var ref string
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT source_ref FROM core.events WHERE id = $1`, byRef).Scan(&ref)
	})
	testdb.Require(t, err == nil && ref == m.ID.String(), "source_ref 應不變: %v %q", err, ref)

	ev := &events.Service{Pool: s.Pool}
	_, err = ev.Confirm(ctx, uid, byIDs)
	testdb.Require(t, err == nil, "刪除後應可確認草稿: %v", err)
	testdb.Require(t, ev.Discard(ctx, uid, byRef) == nil, "刪除後應可捨棄草稿")
}

// 別人的對話回 not_found，對方資料不變。
func TestDeleteConversation_OtherUser(t *testing.T) {
	s, a, b := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, a, "scripted")
	appendMsg(t, s, a, c.ID, "user", "secret")
	wantApp(t, s.DeleteConversation(ctx, b, c.ID), "not_found", "")
	_, err := s.GetConversation(ctx, a, c.ID)
	testdb.Require(t, err == nil, "對方對話應仍在: %v", err)
	testdb.Require(t, messageCount(t, s, a, c.ID) == 1, "對方訊息應仍在")
}

// DELETE 端點：成功 204（有草稿也一樣）、別人的 404；舊的 usage 端點已移除。
func TestHandler_DeleteConversation(t *testing.T) {
	h, svc := modelHandler(t)
	ctx := context.Background()
	var alice uuid.UUID
	err := svc.Pool.QueryRow(ctx, `SELECT core.ensure_user('alice')`).Scan(&alice)
	testdb.Require(t, err == nil, "ensure_user: %v", err)
	create := func() string {
		rec := doReq(h, "POST", "/v1/conversations", "alice", "{}")
		var c chat.Conversation
		testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &c) == nil, "decode: %s", rec.Body)
		return c.ID.String()
	}

	id := create()
	rec := doReq(h, "GET", "/v1/conversations/"+id+"/usage", "alice", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "usage 路由應已移除: %d %s", rec.Code, rec.Body)
	rec = doReq(h, "DELETE", "/v1/conversations/"+id, "bob", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user: %d %s", rec.Code, rec.Body)
	rec = doReq(h, "DELETE", "/v1/conversations/"+id, "alice", "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "delete: %d %s", rec.Code, rec.Body)
	rec = doReq(h, "GET", "/v1/conversations/"+id, "alice", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "deleted: %d %s", rec.Code, rec.Body)

	id = create()
	draft := insertEvent(t, svc, alice, "draft", "")
	appendMsgWithEvents(t, svc, alice, uuid.MustParse(id), draft)
	rec = doReq(h, "DELETE", "/v1/conversations/"+id, "alice", "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "draft: %d %s", rec.Code, rec.Body)
	testdb.Require(t, eventExists(t, svc, alice, draft, "draft"), "草稿應保留")
}

// 對話資訊：訊息數、累計 token 與各模型明細；別人的對話回 not_found。
func TestConversationStats(t *testing.T) {
	s, uid, other := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	u := appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	a := appendMsg(t, s, uid, c.ID, "assistant", "好的")
	testdb.Require(t, insertUsage(t, s, uid, c.ID, &u.ID, &a.ID,
		chat.LLMCall{Kind: "reply", Model: "a", PromptTokens: 100, OutputTokens: 10},
		chat.LLMCall{Kind: "reply", Model: "b", PromptTokens: 500, OutputTokens: 50},
	) == nil, "insert usage")
	st, err := s.ConversationStats(ctx, uid, c.ID)
	want := []chat.ModelUsage{{Model: "b", Calls: 1, Tokens: 550}, {Model: "a", Calls: 1, Tokens: 110}}
	testdb.Require(t, err == nil && st.Messages == 2 && st.Tokens == 660 && reflect.DeepEqual(st.ByModel, want), "stats %v %+v", err, st)
	_, err = s.ConversationStats(ctx, other, c.ID)
	wantApp(t, err, "not_found", "")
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

// tool_context 只在 AI 訊息保存；RecentMessages 讀回，ListMessages 與 JSON 不含。
func TestAppendMessage_ToolContext(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create: %v", err)
	const tc = "search_records {}\n→ {}"
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(ctx, tx, uid, c.ID, "assistant", "答", nil, nil, tc)
		return err
	})
	testdb.Require(t, err == nil, "append: %v", err)

	var recent []chat.Message
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		recent, err = chat.RecentMessages(ctx, tx, c.ID, 10)
		return err
	})
	testdb.Require(t, err == nil && len(recent) == 1, "recent: %v %d", err, len(recent))
	testdb.Require(t, recent[0].ToolContext == tc, "recent tool_context = %q", recent[0].ToolContext)

	listed, err := s.ListMessages(ctx, uid, c.ID, 0, 10)
	testdb.Require(t, err == nil && len(listed) == 1, "list: %v", err)
	testdb.Require(t, listed[0].ToolContext == "", "list tool_context = %q", listed[0].ToolContext)

	b, err := json.Marshal(recent[0])
	testdb.Require(t, err == nil, "marshal: %v", err)
	testdb.Require(t, !strings.Contains(string(b), "tool_context"), "json 含 tool_context：%s", b)

	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(ctx, tx, uid, c.ID, "user", "問", nil, nil, tc)
		return err
	})
	wantApp(t, err, "invalid", "tool_context")
}
