package agent_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/auth"
	"keel/internal/auth/authtest"
	"keel/internal/chat"
	"keel/internal/finance/categories"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

type sseEvent struct {
	Name string
	Data map[string]any
}

func (f *fixture) handler() http.Handler {
	r := server.NewRouter(f.pool, authtest.Verifier{})
	(&chat.Handler{Svc: f.svc.Chat, ModelNames: func() []string { return []string{"scripted"} }}).Register(r.Authed)
	(&agent.Handler{Svc: f.svc}).Register(r.Authed)
	r.Authed("GET /v1/ping", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p, _ := auth.FromContext(req.Context())
		_ = json.NewEncoder(w).Encode(map[string]string{"user_id": p.UserID.String()})
	}))
	return r.Handler()
}

func post(h http.Handler, convID any, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/conversations/"+toString(convID)+"/messages", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func toString(v any) string {
	if s, ok := v.(interface{ String() string }); ok {
		return s.String()
	}
	return v.(string)
}

func parseSSE(t *testing.T, body string) []sseEvent {
	t.Helper()
	var out []sseEvent
	sc := bufio.NewScanner(strings.NewReader(body))
	var cur sseEvent
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			cur = sseEvent{Name: strings.TrimPrefix(line, "event: ")}
		case strings.HasPrefix(line, "data: "):
			testdb.Require(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.Data) == nil, "bad data line %q", line)
		case line == "":
			if cur.Name != "" {
				out = append(out, cur)
				cur = sseEvent{}
			}
		}
	}
	return out
}

// devFixture 建立 fixture 與 handler；請求用 test:alice 登入，對話由 createConv 在 handler 上建立。
func devFixture(t *testing.T, steps ...agenttest.Step) (*fixture, http.Handler) {
	f := setup(t, steps...)
	return f, f.handler()
}

func TestSSE_StreamsUserDeltaDone(t *testing.T) {
	_, h := devFixture(t, agenttest.Step{Text: "已建立草稿，請確認"})
	conv := createConv(t, h)
	rec := post(h, conv, "test:alice", `{"text":"午餐"}`)
	testdb.Require(t, rec.Code == 200, "status %d %s", rec.Code, rec.Body)
	testdb.Require(t, rec.Header().Get("Content-Type") == "text/event-stream", "content-type %q", rec.Header().Get("Content-Type"))
	testdb.Require(t, rec.Header().Get("Cache-Control") == "no-cache" && rec.Header().Get("X-Accel-Buffering") == "no", "headers %v", rec.Header())
	testdb.Require(t, rec.Flushed, "沒有 flush")
	evs := parseSSE(t, rec.Body.String())
	testdb.Require(t, len(evs) >= 3, "events %v", evs)
	testdb.Require(t, evs[0].Name == "user", "first %s", evs[0].Name)
	um := evs[0].Data["message"].(map[string]any)
	testdb.Require(t, um["role"] == "user" && um["content"] == "午餐", "user message %v", um)
	var text strings.Builder
	for _, e := range evs[1 : len(evs)-1] {
		testdb.Require(t, e.Name == "delta", "middle event %s", e.Name)
		text.WriteString(e.Data["text"].(string))
	}
	last := evs[len(evs)-1]
	testdb.Require(t, last.Name == "done", "last %s", last.Name)
	am := last.Data["message"].(map[string]any)
	testdb.Require(t, am["role"] == "assistant" && am["content"] == text.String() && text.String() == "已建立草稿，請確認", "assistant %v text %q", am, text.String())
	_, ok := last.Data["event_ids"].([]any)
	testdb.Require(t, ok, "event_ids %v", last.Data["event_ids"])
}

func TestSSE_ModelErrorEmitsErrorEvent(t *testing.T) {
	f, h := devFixture(t, agenttest.Step{Err: errors.New("secret upstream boom")})
	conv := createConv(t, h)
	rec := post(h, conv, "test:alice", `{"text":"午餐"}`)
	testdb.Require(t, rec.Code == 200, "status %d", rec.Code)
	evs := parseSSE(t, rec.Body.String())
	testdb.Require(t, len(evs) == 2 && evs[0].Name == "user" && evs[1].Name == "error", "events %v", evs)
	e := evs[1].Data["error"].(map[string]any)
	testdb.Require(t, e["code"] == "internal" && e["message"] == "AI 服務暫時無法回應，請稍後再試", "error %v", e)
	testdb.Require(t, !strings.Contains(rec.Body.String(), "secret"), "洩漏內部錯誤: %s", rec.Body)
	id, _ := uuid.Parse(conv)
	ms, err := f.svc.Chat.ListMessages(f.ctx, userID(t, f, h), id, 0, 50)
	testdb.Require(t, err == nil && len(ms) == 1 && ms[0].Role == "user", "messages %v %v", ms, err)
}

func TestSSE_ValidationErrorIsPlainJSON(t *testing.T) {
	_, h := devFixture(t, agenttest.Step{Text: "x"})
	rec := post(h, uuid.New(), "test:alice", `{"text":"hi"}`)
	testdb.Require(t, rec.Code == 404, "status %d %s", rec.Code, rec.Body)
	testdb.Require(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json"), "content-type %q", rec.Header().Get("Content-Type"))
	testdb.Require(t, strings.Contains(rec.Body.String(), `"not_found"`), "body %s", rec.Body)
	conv := createConv(t, h)
	rec = post(h, conv, "test:alice", `{"text":"  "}`)
	testdb.Require(t, rec.Code == 400 && strings.Contains(rec.Body.String(), `"invalid"`), "empty text %d %s", rec.Code, rec.Body)
}

func TestSSE_ModelNotConfigured(t *testing.T) {
	f, _ := devFixture(t)
	f.svc.Models = nil
	h := f.handler()
	conv := createConv(t, h)
	rec := post(h, conv, "test:alice", `{"text":"hi"}`)
	testdb.Require(t, rec.Code == 500 && strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json"), "status %d %s", rec.Code, rec.Body)
	testdb.Require(t, strings.Contains(rec.Body.String(), `"internal"`) && strings.Contains(rec.Body.String(), "AI 服務未設定"), "body %s", rec.Body)
}

func TestSSE_RequiresAuth(t *testing.T) {
	_, h := devFixture(t)
	rec := post(h, uuid.New(), "", `{"text":"hi"}`)
	testdb.Require(t, rec.Code == 401, "status %d", rec.Code)
}

func createConv(t *testing.T, h http.Handler) string {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/conversations", nil)
	req.Header.Set("Authorization", "Bearer test:alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var c struct{ ID string }
	testdb.Require(t, rec.Code == 201 && json.Unmarshal(rec.Body.Bytes(), &c) == nil, "create conv %d %s", rec.Code, rec.Body)
	return c.ID
}

func userID(t *testing.T, f *fixture, h http.Handler) uuid.UUID {
	t.Helper()
	req := httptest.NewRequest("GET", "/v1/ping", nil)
	req.Header.Set("Authorization", "Bearer test:alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var p struct {
		UserID string `json:"user_id"`
	}
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &p) == nil, "ping %s", rec.Body)
	id, _ := uuid.Parse(p.UserID)
	return id
}

// 回覆中途失敗：error 事件帶已建立的草稿 ID 與保存的 assistant 訊息。
func TestSSE_ErrorEventCarriesEventIDs(t *testing.T) {
	f, h := devFixture(t)
	conv := createConv(t, h)
	uid := userID(t, f, h)
	food, err := (&categories.Service{Pool: f.pool}).Create(f.ctx, uid, categories.CreateInput{Kind: categories.KindExpense, Name: "伙食"})
	testdb.Require(t, err == nil, "category: %v", err)
	f.model.Steps = []agenttest.Step{call("create_draft", lunchArgs(f.codeFor(uid, uuid.MustParse(conv), food.ID), "2026-11-19")), {Err: errors.New("model down")}}
	rec := post(h, conv, "test:alice", `{"text":"記午餐"}`)
	evs := parseSSE(t, rec.Body.String())
	last := evs[len(evs)-1]
	testdb.Require(t, last.Name == "error", "last %v", last)
	ids, ok := last.Data["event_ids"].([]any)
	testdb.Require(t, ok && len(ids) == 1, "event_ids %v", last.Data)
	shownIDs, ok := last.Data["shown_event_ids"].([]any)
	testdb.Require(t, ok && len(shownIDs) == 1 && shownIDs[0] == ids[0], "shown_event_ids %v", last.Data)
	m, ok := last.Data["message"].(map[string]any)
	testdb.Require(t, ok && m["role"] == "assistant" && m["content"] == "回覆中斷，已建立或修改的草稿如下，請到草稿頁確認。", "message %v", last.Data["message"])
}

// 模型拒絕請求（4xx）時用不同的固定訊息；沒有草稿時 event_ids 為空陣列、沒有 message。
func TestSSE_ModelRejectsRequest(t *testing.T) {
	_, h := devFixture(t, agenttest.Step{Err: genai.APIError{Code: 400, Message: "secret detail"}})
	conv := createConv(t, h)
	rec := post(h, conv, "test:alice", `{"text":"午餐"}`)
	evs := parseSSE(t, rec.Body.String())
	last := evs[len(evs)-1]
	testdb.Require(t, last.Name == "error", "last %v", last)
	e := last.Data["error"].(map[string]any)
	testdb.Require(t, e["message"] == "AI 無法處理這則訊息（可能是圖片太大或格式不支援）", "error %v", e)
	ids, ok := last.Data["event_ids"].([]any)
	testdb.Require(t, ok && len(ids) == 0, "event_ids %v", last.Data)
	shownIDs, ok := last.Data["shown_event_ids"].([]any)
	testdb.Require(t, ok && len(shownIDs) == 0, "shown_event_ids %v", last.Data)
	_, has := last.Data["message"]
	testdb.Require(t, !has && !strings.Contains(rec.Body.String(), "secret"), "body %s", rec.Body)
}

// 模型回 404（名稱錯誤或該區域沒有此模型）：error 事件提示改選其他模型，帶實際使用的模型名稱。
func TestSSE_ModelNotFound(t *testing.T) {
	f, h := devFixture(t)
	_, b := f.twoModels()
	b.Steps = []agenttest.Step{{Err: genai.APIError{Code: 404, Message: "secret detail"}}}
	conv, err := f.svc.Chat.CreateConversation(f.ctx, userID(t, f, h), "b")
	testdb.Require(t, err == nil, "create conversation: %v", err)
	rec := post(h, conv.ID, "test:alice", `{"text":"午餐"}`)
	evs := parseSSE(t, rec.Body.String())
	last := evs[len(evs)-1]
	testdb.Require(t, last.Name == "error", "last %v", last)
	e := last.Data["error"].(map[string]any)
	testdb.Require(t, e["code"] == "internal" && e["message"] == "模型 b 目前無法使用，請改選其他模型", "error %v", e)
	testdb.Require(t, !strings.Contains(rec.Body.String(), "secret"), "body %s", rec.Body)
}

// 每日用量已達上限：一般 JSON 429 rate_limited，Retry-After 為到台北隔日 00:00 的秒數，不開始串流。
func TestSSE_DailyTokenLimit(t *testing.T) {
	f, h := devFixture(t, agenttest.Step{Text: "x"})
	f.svc.DailyTokenLimit = limit(10)
	conv := createConv(t, h)
	uid := userID(t, f, h)
	id, _ := uuid.Parse(conv)
	f.seedUsage(uid, id, 10)
	rec := post(h, conv, "test:alice", `{"text":"午餐"}`)
	testdb.Require(t, rec.Code == 429, "status %d %s", rec.Code, rec.Body)
	testdb.Require(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json"), "content-type %q", rec.Header().Get("Content-Type"))
	testdb.Require(t, rec.Header().Get("Retry-After") == "54000", "retry-after %q", rec.Header().Get("Retry-After"))
	testdb.Require(t, strings.Contains(rec.Body.String(), `"rate_limited"`) && strings.Contains(rec.Body.String(), "今日 AI 用量已達上限，明天 00:00 重置"), "body %s", rec.Body)
}

// 先經 HTTP 建立草稿，回傳對話與草稿 ID。
// draftViaHTTP 經 HTTP 建立一筆草稿，回傳對話、草稿 ID（UUID）與分類在該對話的代號。
func draftViaHTTP(t *testing.T, f *fixture, h http.Handler) (conv, id, food string) {
	t.Helper()
	conv = createConv(t, h)
	// 先設標題：否則第一次回覆後會在背景產生標題，可能晚於下一輪才呼叫假模型、吃掉測試排好的步驟。
	title := "記帳"
	_, err := f.svc.Chat.UpdateConversation(f.ctx, userID(t, f, h), uuid.MustParse(conv), &title, nil)
	testdb.Require(t, err == nil, "set title: %v", err)
	food = f.codeFor(userID(t, f, h), uuid.MustParse(conv), f.userCategory(t, h))
	f.model.Steps = []agenttest.Step{call("create_draft", lunchArgs(food, "2026-11-19")), {Text: "已建立草稿"}}
	evs := parseSSE(t, post(h, conv, "test:alice", `{"text":"記午餐"}`).Body.String())
	done := evs[len(evs)-1]
	testdb.Require(t, done.Name == "done", "last %v", done)
	ids := done.Data["event_ids"].([]any)
	testdb.Require(t, len(ids) == 1, "event_ids %v", ids)
	return conv, ids[0].(string), food
}

// done 的 event_ids 含捨棄的草稿，message.event_ids 不含。
func TestStream_DoneCarriesAffected(t *testing.T) {
	f, h := devFixture(t)
	conv, id, _ := draftViaHTTP(t, f, h)
	f.model.Steps = []agenttest.Step{call("discard_draft", map[string]any{"id": f.codeFor(userID(t, f, h), uuid.MustParse(conv), uuid.MustParse(id))}), {Text: "已捨棄"}}
	evs := parseSSE(t, post(h, conv, "test:alice", `{"text":"不要了"}`).Body.String())
	last := evs[len(evs)-1]
	testdb.Require(t, last.Name == "done", "last %v", last)
	ids, ok := last.Data["event_ids"].([]any)
	testdb.Require(t, ok && len(ids) == 1 && ids[0] == id, "event_ids %v", last.Data["event_ids"])
	msgIDs, _ := last.Data["message"].(map[string]any)["event_ids"].([]any)
	testdb.Require(t, len(msgIDs) == 0, "message.event_ids %v", msgIDs)
}

// error 事件同時帶 shown_event_ids 與 event_ids；沒有事件時兩者皆為空陣列（見 TestSSE_ModelRejectsRequest）。
func TestStream_ErrorCarriesShownAndAffected(t *testing.T) {
	f, h := devFixture(t)
	conv, id, food := draftViaHTTP(t, f, h)
	f.model.Steps = []agenttest.Step{
		call("discard_draft", map[string]any{"id": f.codeFor(userID(t, f, h), uuid.MustParse(conv), uuid.MustParse(id))}),
		call("create_draft", lunchArgs(food, "2026-11-20")),
		{Err: errors.New("model down")},
	}
	evs := parseSSE(t, post(h, conv, "test:alice", `{"text":"改記"}`).Body.String())
	last := evs[len(evs)-1]
	testdb.Require(t, last.Name == "error", "last %v", last)
	shown, _ := last.Data["shown_event_ids"].([]any)
	affected, _ := last.Data["event_ids"].([]any)
	testdb.Require(t, len(shown) == 1 && shown[0] != id, "shown %v", shown)
	testdb.Require(t, len(affected) == 2 && affected[0] == id && affected[1] == shown[0], "affected %v", affected)
}

// 在 handler 登入的使用者（test:alice）名下建立「伙食」分類。
func (f *fixture) userCategory(t *testing.T, h http.Handler) uuid.UUID {
	t.Helper()
	c, err := (&categories.Service{Pool: f.pool}).Create(f.ctx, userID(t, f, h), categories.CreateInput{Kind: categories.KindExpense, Name: "伙食"})
	testdb.Require(t, err == nil, "category: %v", err)
	return c.ID
}

func TestHandler_TodayUsage(t *testing.T) {
	f, h := devFixture(t)
	f.svc.DailyTokenLimit = limit(1000)
	conv := createConv(t, h)
	uid := userID(t, f, h)
	id, _ := uuid.Parse(conv)
	f.seedUsage(uid, id, 300)

	req := httptest.NewRequest("GET", "/v1/ai/usage/today", nil)
	req.Header.Set("Authorization", "Bearer test:alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testdb.Require(t, rec.Code == 200 && strings.TrimSpace(rec.Body.String()) == `{"used":300,"limit":1000}`, "status %d %s", rec.Code, rec.Body)

	req = httptest.NewRequest("GET", "/v1/ai/usage/today", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testdb.Require(t, rec.Code == 401, "unauthenticated status %d", rec.Code)
}
