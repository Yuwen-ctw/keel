package agent_test

import (
	"bufio"
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/auth/authtest"
	"keel/internal/chat"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func TestSSE_Heartbeat(t *testing.T) {
	f := setup(t, agenttest.Step{Block: true}) // 模型卡住，只剩心跳
	r := server.NewRouter(f.pool, authtest.Verifier{})
	(&chat.Handler{Svc: f.svc.Chat, ModelNames: func() []string { return []string{"scripted"} }}).Register(r.Authed)
	(&agent.Handler{Svc: f.svc, HeartbeatInterval: 10 * time.Millisecond}).Register(r.Authed)
	srv := httptest.NewServer(r.Handler())
	defer srv.Close()
	conv := createConv(t, r.Handler())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/conversations/"+conv+"/messages", strings.NewReader(`{"text":"午餐"}`))
	req.Header.Set("Authorization", "Bearer test:alice")
	resp, err := http.DefaultClient.Do(req)
	testdb.Require(t, err == nil, "do: %v", err)
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	pings := 0
	for sc.Scan() && pings < 2 {
		if sc.Text() == ": ping" {
			pings++
		}
	}
	testdb.Require(t, pings == 2, "只收到 %d 個心跳 (err=%v)", pings, sc.Err())
	cancel()
}

// gatedLLM 先送出一段文字，等測試放行後才送下一段，用來證明串流是逐段送出的。
type gatedLLM struct{ release chan struct{} }

func (gatedLLM) Name() string { return "gated" }

func (g gatedLLM) GenerateContent(ctx context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		part := func(s string, partial bool) *model.LLMResponse {
			return &model.LLMResponse{Content: genai.NewContentFromText(s, genai.RoleModel), Partial: partial}
		}
		if !yield(part("第一段", true), nil) {
			return
		}
		select {
		case <-g.release:
		case <-ctx.Done():
			return
		}
		if !yield(part("第二段", true), nil) {
			return
		}
		yield(part("第一段第二段", false), nil)
	}
}

// 經過 Site → 速率限制 → 日誌 → 驗證 → handler 全鏈後，SSE 仍逐段送出（Flusher 沒被包裝層吃掉）。
func TestSSE_StreamsIncrementallyThroughFullChain(t *testing.T) {
	f := setup(t)
	g := gatedLLM{release: make(chan struct{})}
	f.svc.Models = agent.NewModels(g)
	api := server.New(f.pool, authtest.Verifier{}, server.WithAgent(f.svc))
	srv := httptest.NewServer(server.Site(api, ""))
	defer srv.Close()

	do := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		resp, err := http.DefaultClient.Do(req)
		testdb.Require(t, err == nil, "do: %v", err)
		return resp
	}
	cr := do("POST", "/api/v1/conversations", "")
	var conv struct{ ID string }
	testdb.Require(t, json.NewDecoder(cr.Body).Decode(&conv) == nil && conv.ID != "", "conv %v", conv)

	resp := do("POST", "/api/v1/conversations/"+conv.ID+"/messages", `{"text":"午餐"}`)
	defer resp.Body.Close()
	testdb.Require(t, resp.StatusCode == 200, "status %d", resp.StatusCode)
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitFor := func(want string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				testdb.Require(t, ok, "串流提早結束，沒等到 %q", want)
				if strings.Contains(l, want) {
					return
				}
			case <-deadline:
				t.Fatalf("逾時：模型尚未放行就應收到 %q（串流被緩衝了）", want)
			}
		}
	}
	waitFor("第一段") // 模型還卡在閘門，第一段必須已經送達
	close(g.release)
	waitFor("event: done")
}

// 串流結束、handler 回傳後，不得再有任何寫入（心跳 goroutine 已停止）。
func TestSSE_NoPingAfterStreamEnds(t *testing.T) {
	f := setup(t, agenttest.Step{Text: "好"})
	r := server.NewRouter(f.pool, authtest.Verifier{})
	(&chat.Handler{Svc: f.svc.Chat, ModelNames: func() []string { return []string{"scripted"} }}).Register(r.Authed)
	(&agent.Handler{Svc: f.svc, HeartbeatInterval: 2 * time.Millisecond}).Register(r.Authed)
	h := r.Handler()
	conv := createConv(t, h)
	rec := post(h, conv, "test:alice", `{"text":"午餐"}`)
	testdb.Require(t, rec.Code == 200, "status %d", rec.Code)
	before := rec.Body.String()
	time.Sleep(60 * time.Millisecond) // 約 30 個心跳週期
	testdb.Require(t, rec.Body.String() == before, "串流結束後仍有寫入: %q -> %q", before, rec.Body.String())
}
