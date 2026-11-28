//go:build live

// 冒煙評估：用真的 Gemini 模型跑一組固定案例，量出各組的工具選擇通過率與 token 用量，
// 用來比較調整提示詞或新增工具前後的差異。案例在 testdata/live_cases.json。
//
// 與 live_test.go 同屬真模型測試，一般的 go test ./... 不會編譯；未設 GOOGLE_CLOUD_PROJECT 時略過。
// 會呼叫付費的模型 API，只在調整 AI 相關功能、經過同意後才手動執行。使用測試資料庫，不碰真實使用者資料。
//
// 執行（在 backend/ 下，先載入 ../.env）：
//
//	set -a && . ../.env && set +a
//	KEEL_EVAL_GROUPS=finance go test -tags=live ./internal/agent/ -run TestLiveEval -v -count=1 -timeout 30m
//
// 環境變數：
//   - KEEL_EVAL_GROUPS：要跑的組別，逗號分隔（finance、diet、mixed），預設 finance。
//   - KEEL_EVAL_RUNS：每題重複次數，預設 2。
//   - KEEL_EVAL_MODEL：指定模型，未設時用預設模型。
package agent_test

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"google.golang.org/adk/v2/model"

	"keel/internal/agent"
	"keel/internal/agent/tools"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/investments"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

//go:embed testdata/live_cases.json
var liveCasesJSON []byte

type liveCase struct {
	Name    string   `json:"name"`
	Text    string   `json:"text"`
	Group   string   `json:"group"`
	Require []string `json:"require"`
	Forbid  []string `json:"forbid"`

	SeedFoods     []string       `json:"seed_foods,omitempty"`     // 回覆前為使用者建立的料理食品名稱
	MaxCalls      map[string]int `json:"max_calls,omitempty"`      // 工具呼叫次數上限
	RefFood       string         `json:"ref_food,omitempty"`       // 飲食草稿至少一筆以此名稱食品的 food_id 引用
	NoRef         bool           `json:"no_ref,omitempty"`         // 飲食草稿沒有任何紀錄帶 food_id
	NoSave        bool           `json:"no_save,omitempty"`        // 飲食草稿的 new_foods 全部 save=false
	Components    bool           `json:"components,omitempty"`     // 飲食草稿至少一筆紀錄帶 components 拆解明細
	ReplyContains string         `json:"reply_contains,omitempty"` // 回覆文字包含此字串
}

// toolRecorder 包住真模型，記錄一次回覆中模型呼叫過的工具名稱（依呼叫順序）。
type toolRecorder struct {
	inner model.LLM
	mu    sync.Mutex
	calls []string
	// failures 記錄工具回傳錯誤的詳細內容（錯誤訊息與模型送出的參數），供診斷。
	failures []string
	lastArgs map[string]string
}

// noteFailures 檢查送回模型的工具結果，若是錯誤就記下訊息；create_meal_draft 另附模型送出的參數（截斷）。
func (r *toolRecorder) noteFailures(req *model.LLMRequest) {
	if req == nil || len(req.Contents) == 0 {
		return
	}
	last := req.Contents[len(req.Contents)-1]
	for _, p := range last.Parts {
		fr := p.FunctionResponse
		if fr == nil {
			continue
		}
		b, _ := json.Marshal(fr.Response)
		if !strings.Contains(string(b), "rror") {
			continue
		}
		r.mu.Lock()
		msg := fmt.Sprintf("工具 %s 失敗：%s", fr.Name, b)
		if fr.Name == "create_meal_draft" || fr.Name == "replace_draft" {
			a := r.lastArgs[fr.Name]
			if len(a) > 1500 {
				a = a[:1500] + "…"
			}
			msg += "\n  參數：" + a
		}
		r.failures = append(r.failures, msg)
		r.mu.Unlock()
	}
}

func (r *toolRecorder) takeFailures() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.failures
	r.failures = nil
	return out
}

func (r *toolRecorder) Name() string { return r.inner.Name() }

func (r *toolRecorder) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		r.noteFailures(req)
		for resp, err := range r.inner.GenerateContent(ctx, req, stream) {
			if resp != nil && resp.Content != nil && !resp.Partial {
				for _, p := range resp.Content.Parts {
					if p.FunctionCall != nil {
						r.mu.Lock()
						r.calls = append(r.calls, p.FunctionCall.Name)
						if r.lastArgs == nil {
							r.lastArgs = map[string]string{}
						}
						b, _ := json.Marshal(p.FunctionCall.Args)
						r.lastArgs[p.FunctionCall.Name] = string(b)
						r.mu.Unlock()
					}
				}
			}
			if !yield(resp, err) {
				return
			}
		}
	}
}

func (r *toolRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

// seedEvalUser 建立一位有分類、帳戶、預算、標的與已入帳紀錄的測試使用者，讓各案例有東西可以查或改。
func seedEvalUser(ctx context.Context, t *testing.T, pool *pgxpool.Pool, ev *events.Service, now time.Time) uuid.UUID {
	t.Helper()
	uid := testdb.NewUser(t, pool)
	cs := &categories.Service{Pool: pool}
	mk := func(kind categories.Kind, name string, currency *string) uuid.UUID {
		c, err := cs.Create(ctx, uid, categories.CreateInput{Kind: kind, Name: name, Currency: currency})
		testdb.Require(t, err == nil, "分類 %s：%v", name, err)
		return c.ID
	}
	usd := "USD"
	food := mk(categories.KindExpense, "伙食", nil)
	mk(categories.KindExpense, "交通", nil)
	mk(categories.KindExpense, "日用品", nil)
	mk(categories.KindExpense, "訂閱", nil)
	salary := mk(categories.KindIncome, "薪資", nil)
	budget := mk(categories.KindBudget, "生活費", nil)
	mk(categories.KindBudget, "美元預算", &usd)
	_, err := (&budgetrules.Service{Pool: pool}).Create(ctx, uid, food, budget, "2020-01-01")
	testdb.Require(t, err == nil, "預算規則：%v", err)

	as := &accounts.Service{Pool: pool}
	holdings := accounts.BasketHoldings
	for _, a := range []accounts.Account{
		{Name: "現金", Type: accounts.TypeCash, Currency: "TWD"},
		{Name: "美元帳戶", Type: accounts.TypeCash, Currency: "USD"},
		{Name: "證券帳戶", Type: accounts.TypeBrokerage, Currency: "TWD", BasketMode: &holdings},
	} {
		_, err := as.Create(ctx, uid, a)
		testdb.Require(t, err == nil, "帳戶 %s：%v", a.Name, err)
	}
	_, err = (&investments.Service{Pool: pool}).Create(ctx, uid, investments.Instrument{
		Symbol: "0050", Market: "TW", Currency: "TWD", AssetClass: "equity", Name: "元大台灣50"})
	testdb.Require(t, err == nil, "標的：%v", err)

	record := func(on time.Time, lines string) {
		d, err := ev.CreateDraft(ctx, uid, events.CreateInput{Kind: "general", OccurredOn: on.Format("2006-01-02"),
			Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)}})
		testdb.Require(t, err == nil, "建立紀錄：%v", err)
		_, err = ev.Confirm(ctx, uid, d.ID)
		testdb.Require(t, err == nil, "確認紀錄：%v", err)
	}
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	record(month, fmt.Sprintf(`{"incomes":[{"amount":"60000","category_id":"%s"}],"budget_entries":[{"budget_id":"%s","amount":"20000","kind":"allocation"}]}`, salary, budget))
	record(now.AddDate(0, 0, -1), fmt.Sprintf(`{"expenses":[{"amount":"350","merchant":"全聯","category_id":"%s","tag_ids":[]}]}`, food))
	return uid
}

// evalRun 是一次回覆的結果。
type evalRun struct {
	tools  []string
	tokens int
	ok     bool
	err    error
}

func TestLiveEval(t *testing.T) {
	if os.Getenv("GOOGLE_CLOUD_PROJECT") == "" {
		t.Skip("GOOGLE_CLOUD_PROJECT 未設定，略過真模型評估")
	}
	var cases []liveCase
	if err := json.Unmarshal(liveCasesJSON, &cases); err != nil {
		t.Fatalf("解析 live_cases.json：%v", err)
	}
	groups := os.Getenv("KEEL_EVAL_GROUPS")
	if groups == "" {
		groups = "finance"
	}
	want := map[string]bool{}
	for _, g := range strings.Split(groups, ",") {
		want[strings.TrimSpace(g)] = true
	}
	runs := 2
	if s := os.Getenv("KEEL_EVAL_RUNS"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			t.Fatalf("KEEL_EVAL_RUNS 必須是正整數：%q", s)
		}
		runs = n
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	all, err := agent.NewModelsFromEnv(ctx, agent.ModelNamesFromEnv(os.Getenv))
	testdb.Require(t, err == nil, "model: %v", err)
	modelName := os.Getenv("KEEL_EVAL_MODEL")
	if modelName == "" {
		modelName = all.Default()
	}
	inner, ok := all.Get(modelName)
	testdb.Require(t, ok, "找不到模型 %s", modelName)
	rec := &toolRecorder{inner: inner}
	models := agent.NewModels(rec)

	pool := testdb.New(t)
	// 與正式環境相同的事件模組（含飲食），營養查詢同樣經過 rec 記錄的預設模型。
	ev := &events.Service{Pool: pool, Modules: server.EventModules(pool)}
	svc := &agent.Service{
		Pool: pool, Models: models,
		Chat:        &chat.Service{Pool: pool},
		Attachments: &chat.AttachmentService{Pool: pool, Blob: blob.Local{Dir: t.TempDir()}},
		Now:         time.Now,
	}
	lookup := &agent.SearchLookup{Models: models, Svc: svc}
	svc.NewToolbox = func(uid, messageID uuid.UUID) *tools.Toolbox {
		tb := tools.New(pool, ev, uid, messageID)
		tb.Lookup = lookup
		return tb
	}

	results := map[string][]evalRun{}
	var order []liveCase
	for _, c := range cases {
		if !want[c.Group] {
			continue
		}
		order = append(order, c)
		for i := 0; i < runs; i++ {
			uid := seedEvalUser(ctx, t, pool, ev, time.Now())
			seedFoods(ctx, t, pool, uid, c.SeedFoods)
			conv, err := svc.Chat.CreateConversation(ctx, uid, models.Default())
			testdb.Require(t, err == nil, "conversation: %v", err)
			rec.take()
			rec.takeFailures()
			res, err := svc.Reply(ctx, uid, conv.ID, c.Text, nil, func(agent.Delta) {})
			r := evalRun{tools: rec.take(), err: err}
			for _, f := range rec.takeFailures() {
				t.Logf("[%s #%d] %s", c.Name, i+1, f)
			}
			if err == nil {
				r.tokens = sumTokens(ctx, t, pool, uid, conv.ID)
				t.Logf("[%s #%d] 工具=%v token=%d 回覆=%s", c.Name, i+1, r.tools, r.tokens,
					strings.ReplaceAll(strings.TrimSpace(res.AssistantMessage.Content), "\n", " "))
			} else {
				t.Logf("[%s #%d] 回覆失敗：%v 工具=%v", c.Name, i+1, err, r.tools)
			}
			r.ok = err == nil && passes(c, r.tools)
			if err == nil {
				for _, why := range checkCase(ctx, t, ev, uid, c, r.tools, res) {
					t.Logf("[%s #%d] 未通過：%s", c.Name, i+1, why)
					r.ok = false
				}
			}
			results[c.Name] = append(results[c.Name], r)
		}
	}
	reportEval(t, modelName, runs, order, results)
}

// passes 判斷 require 全部出現且 forbid 都沒出現。
func passes(c liveCase, called []string) bool {
	for _, n := range c.Require {
		if !slices.Contains(called, n) {
			return false
		}
	}
	for _, n := range c.Forbid {
		if slices.Contains(called, n) {
			return false
		}
	}
	return true
}

// sumTokens 加總對話的用量：輸入 + 輸出 - 快取。
func sumTokens(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uid, convID uuid.UUID) int {
	t.Helper()
	var n int64
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT COALESCE(SUM(prompt_tokens + output_tokens - cached_tokens), 0) FROM chat.llm_usage WHERE conversation_id = $1`,
			convID).Scan(&n)
	})
	testdb.Require(t, err == nil, "用量：%v", err)
	return int(n)
}

// reportEval 印出每題結果、每組通過率與平均 token。
func reportEval(t *testing.T, modelName string, runs int, order []liveCase, results map[string][]evalRun) {
	var b strings.Builder
	fmt.Fprintf(&b, "\n模型 %s，每題 %d 次，日期 %s\n", modelName, runs, time.Now().Format("2006-01-02"))
	type agg struct{ pass, total, tokens int }
	groups := map[string]*agg{}
	var groupOrder []string
	for _, c := range order {
		a := groups[c.Group]
		if a == nil {
			a = &agg{}
			groups[c.Group] = a
			groupOrder = append(groupOrder, c.Group)
		}
		rs := results[c.Name]
		pass, tok := 0, 0
		var seen []string
		for _, r := range rs {
			if r.ok {
				pass++
			}
			tok += r.tokens
			seen = append(seen, "["+strings.Join(r.tools, ",")+"]")
		}
		a.pass += pass
		a.total += len(rs)
		a.tokens += tok
		fmt.Fprintf(&b, "%-4s %-14s 通過 %d/%d  平均 token %d  工具 %s\n", c.Group, c.Name, pass, len(rs), tok/max(len(rs), 1), strings.Join(seen, " "))
	}
	for _, g := range groupOrder {
		a := groups[g]
		fmt.Fprintf(&b, "組 %-8s 通過率 %d/%d (%.0f%%)  平均 token %d\n", g, a.pass, a.total, 100*float64(a.pass)/float64(max(a.total, 1)), a.tokens/max(a.total, 1))
	}
	t.Log(b.String())
}

// seedFoods 為使用者建立料理食品（基準 1 碗、熱量 500），供引用案例使用。
func seedFoods(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uid uuid.UUID, names []string) {
	t.Helper()
	fs := &diet.FoodService{Pool: pool}
	for _, n := range names {
		_, err := fs.Create(ctx, uid, diet.FoodInput{Kind: "food", Name: n, BaseAmount: decimal.NewFromInt(1), BaseUnit: "碗",
			Nutrients: diet.Nutrients{Energy: decimal.NewFromInt(500)}, Source: "estimate",
			Units: []diet.Unit{{Name: "包", Amount: decimal.NewFromInt(1)}, {Name: "份", Amount: decimal.NewFromInt(1)}}})
		testdb.Require(t, err == nil, "食品 %s：%v", n, err)
	}
}

// checkCase 檢查 require／forbid 以外的條件，回傳未通過的原因。
func checkCase(ctx context.Context, t *testing.T, ev *events.Service, uid uuid.UUID, c liveCase, called []string, res agent.ReplyResult) []string {
	t.Helper()
	var why []string
	for name, max := range c.MaxCalls {
		n := 0
		for _, x := range called {
			if x == name {
				n++
			}
		}
		if n > max {
			why = append(why, fmt.Sprintf("%s 呼叫 %d 次，上限 %d", name, n, max))
		}
	}
	if c.ReplyContains != "" && !strings.Contains(res.AssistantMessage.Content, c.ReplyContains) {
		why = append(why, "回覆沒有提到 "+c.ReplyContains)
	}
	if c.RefFood == "" && !c.NoRef && !c.NoSave && !c.Components {
		return why
	}
	type meal struct {
		Entries []struct {
			FoodID     *string `json:"food_id"`
			FoodName   *string `json:"food_name"`
			Components []struct {
				Name string `json:"name"`
			} `json:"components"`
		} `json:"entries"`
		NewFoods []struct {
			Save bool `json:"save"`
		} `json:"new_foods"`
	}
	var meals []meal
	for _, id := range res.AssistantMessage.EventIDs {
		e, err := ev.Get(ctx, uid, id)
		testdb.Require(t, err == nil, "讀取草稿：%v", err)
		if e.Kind != diet.KindMeal {
			continue
		}
		var m meal
		testdb.Require(t, json.Unmarshal(e.Payload[diet.ModuleName], &m) == nil, "解析飲食草稿")
		meals = append(meals, m)
	}
	if len(meals) == 0 {
		return append(why, "沒有飲食草稿")
	}
	refFound, anyRef, anySave, anyComponents := false, false, false, false
	for _, m := range meals {
		for _, e := range m.Entries {
			anyComponents = anyComponents || len(e.Components) > 0
			if e.FoodID != nil {
				anyRef = true
				refFound = refFound || (e.FoodName != nil && *e.FoodName == c.RefFood)
			}
		}
		for _, f := range m.NewFoods {
			anySave = anySave || f.Save
		}
	}
	if c.RefFood != "" && !refFound {
		why = append(why, "沒有引用 "+c.RefFood)
	}
	if c.Components && !anyComponents {
		why = append(why, "飲食草稿沒有 components")
	}
	if c.NoRef && anyRef {
		why = append(why, "不該引用食品資料庫")
	}
	if c.NoSave && anySave {
		why = append(why, "new_foods 不該 save")
	}
	return why
}
