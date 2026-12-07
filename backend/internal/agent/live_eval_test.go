//go:build live

// 冒煙評估：用真的 Gemini 模型跑一組固定案例，量出各組的工具選擇通過率與 token 用量，
// 用來比較調整提示詞或新增工具前後的差異。案例在 testdata/live_cases.json。
//
// 屬於真模型測試（live build tag），一般的 go test ./... 不會編譯；未設 GOOGLE_CLOUD_PROJECT 時略過。
// 每一輪回覆都要帶回用量（呼叫次數與 token），缺少時該輪不通過。
// 會呼叫付費的模型 API，只在調整 AI 相關功能、經過同意後才手動執行。使用測試資料庫，不碰真實使用者資料。
//
// 執行（在 backend/ 下，先載入 ../.env）：
//
//	set -a && . ../.env && set +a
//	KEEL_EVAL_GROUPS=finance go test -tags=live ./internal/agent/ -run TestLiveEval -v -count=1 -timeout 30m
//
// 環境變數：
//   - KEEL_EVAL_GROUPS：要跑的組別，逗號分隔（finance、diet、mixed、image），預設 finance。
//   - KEEL_EVAL_CASES：只跑這些案例（名稱，逗號分隔），仍須屬於 KEEL_EVAL_GROUPS 的組別；未設定時跑組內全部。
//   - KEEL_EVAL_RUNS：每題重複次數，預設 2。
//   - KEEL_EVAL_MODEL：指定模型，可寫成「模型:等級」（例如 gemini-3.5-flash-lite:medium）；未設定時用 KEEL_GEMINI_MODELS 的第一項。
package agent_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"regexp"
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

	SeedFoods     []seedFood     `json:"seed_foods,omitempty"`     // 回覆前為使用者建立的食品（字串＝料理，或 {name, brand, base_amount, base_unit}）
	SeedExpenses  []seedExpense  `json:"seed_expenses,omitempty"`  // 回覆前為使用者建立的已入帳支出（分類「日用品」）
	MaxCalls      map[string]int `json:"max_calls,omitempty"`      // 工具呼叫次數上限
	RefFood       string         `json:"ref_food,omitempty"`       // 飲食草稿至少一筆以此名稱食品的 food_id 引用
	NoRef         bool           `json:"no_ref,omitempty"`         // 飲食草稿沒有任何紀錄帶 food_id
	NoSave        bool           `json:"no_save,omitempty"`        // 飲食草稿的 new_foods 全部 save=false
	Components    bool           `json:"components,omitempty"`     // 飲食草稿至少一筆紀錄帶 components 拆解明細
	ReplyContains string         `json:"reply_contains,omitempty"` // 回覆文字包含此字串
	MinEntries    int            `json:"min_entries,omitempty"`    // 飲食草稿的紀錄合計至少幾筆

	NoTools          bool     `json:"no_tools,omitempty"`           // 不得呼叫任何工具
	ReplyNotContains []string `json:"reply_not_contains,omitempty"` // 回覆文字不得包含任一字串

	Images             []string   `json:"images,omitempty"`                // testdata 內的圖片檔名，上傳後隨第一則送出
	Turns              []liveTurn `json:"turns,omitempty"`                 // 第一則之後的後續輪次
	FirstStep          []string   `json:"first_step,omitempty"`            // 第一則回覆的第一步必須呼叫的工具
	FirstReplyContains []string   `json:"first_reply_contains,omitempty"`  // 第一則回覆文字包含每個字串（有後續輪次時也只看第一則）
	DescriptionAny     [][]string `json:"description_any,omitempty"`       // 附件描述：每組關鍵字至少出現一個
	DescriptionNone    []string   `json:"description_none,omitempty"`      // 附件描述不得出現的字
	ComponentRefFood   string     `json:"component_ref_food,omitempty"`    // 飲食草稿至少一筆 component 以此名稱引用食品
	NoComponentRef     string     `json:"no_component_ref_food,omitempty"` // 任何明細或 component 都不得引用此名稱

	Instructions []string             `json:"instructions,omitempty"`  // 回覆前為使用者建立的自訂分析指示
	ComponentQty map[string][]float64 `json:"component_qty,omitempty"` // 名稱（或引用食品名）含此鍵、帶用量的 component（或沒有拆解的紀錄）至少一筆用量（g）在 [min, max] 內；都沒有用量時略過並記錄
	ProteinRange []float64            `json:"protein_range,omitempty"` // 飲食草稿的蛋白質合計（g）在 [min, max] 內

	ArgsContain    map[string][]string `json:"args_contain,omitempty"`     // 工具 → 至少一次呼叫的參數（JSON）包含每個字串
	ArgsNotContain map[string][]string `json:"args_not_contain,omitempty"` // 工具 → 任何一次呼叫的參數都不得包含這些字串
}

// liveTurn 是同一個對話中，第一則之後的一輪訊息。
type liveTurn struct {
	Name       string   `json:"name"`
	Text       string   `json:"text"`
	Require    []string `json:"require"`
	RequireAny []string `json:"require_any,omitempty"` // 至少呼叫其中一個工具
	Forbid     []string `json:"forbid"`

	DiscardBefore  discardSpec         `json:"discard_before,omitempty"`   // 送出前以使用者身分捨棄上一輪建立的草稿
	EnergyDecrease bool                `json:"energy_decrease,omitempty"`  // 這一輪結束後，仍是草稿的飲食草稿熱量合計要比送出前少
	ArgsContain    map[string][]string `json:"args_contain,omitempty"`     // 同案例層級，只檢查這一輪
	ArgsNotContain map[string][]string `json:"args_not_contain,omitempty"` // 同案例層級，只檢查這一輪
}

// discardSpec 是 discard_before 的設定：true 捨棄上一輪建立的全部草稿；字串只捨棄內容含這個字的草稿。
type discardSpec struct {
	All   bool
	Match string
}

func (d *discardSpec) UnmarshalJSON(b []byte) error {
	var all bool
	if json.Unmarshal(b, &all) == nil {
		*d = discardSpec{All: all}
		return nil
	}
	var match string
	if err := json.Unmarshal(b, &match); err != nil {
		return fmt.Errorf("discard_before 必須是布林或字串：%s", b)
	}
	if match == "" {
		return errors.New("discard_before 字串不能是空的")
	}
	*d = discardSpec{Match: match}
	return nil
}

func (d discardSpec) active() bool { return d.All || d.Match != "" }

// discardDrafts 以使用者身分（等同在卡片上按捨棄）捨棄 ids 中仍是草稿、且符合 spec 的事件，回傳捨棄的 ID。
// 字串比對的是草稿的內容（payload JSON）。
func discardDrafts(ctx context.Context, ev *events.Service, uid uuid.UUID, ids []uuid.UUID, spec discardSpec) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, id := range ids {
		e, err := ev.Get(ctx, uid, id)
		if err != nil {
			return out, err
		}
		if e.Status != "draft" {
			continue
		}
		if !spec.All {
			b, err := json.Marshal(e.Payload)
			if err != nil {
				return out, err
			}
			if !strings.Contains(string(b), spec.Match) {
				continue
			}
		}
		if err := ev.Discard(ctx, uid, id); err != nil {
			return out, err
		}
		out = append(out, id)
	}
	return out, nil
}

// seedFood 是回覆前建立的食品；JSON 可寫成名稱字串（1 碗、500 kcal、單位 包／份）或完整物件（熱量 350）。
type seedFood struct {
	Name       string `json:"name"`
	Brand      string `json:"brand"`
	BaseAmount string `json:"base_amount"`
	BaseUnit   string `json:"base_unit"`
	object     bool
}

func (f *seedFood) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*f = seedFood{Name: name}
		return nil
	}
	type plain seedFood
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*f = seedFood(p)
	f.object = true
	return nil
}

// seedExpense 是回覆前建立的已入帳支出：DaysAgo 天前（不早於今年 1 月 1 日）、金額、商家與品項。
type seedExpense struct {
	DaysAgo  int    `json:"days_ago"`
	Amount   string `json:"amount"`
	Merchant string `json:"merchant"`
	Item     string `json:"item"`
}

// toolContextHeader 是歷史中系統附加查詢資料區塊的標頭前綴；模型不得在回覆中照抄。
const toolContextHeader = "［本則回覆查過的資料"

// toolRecorder 包住真模型，記錄一次回覆中模型呼叫過的工具名稱（依呼叫順序）。
type toolRecorder struct {
	inner model.LLM
	mu    sync.Mutex
	calls []string
	// steps 記錄每次 GenerateContent 的工具呼叫（含沒有工具呼叫的步驟）。
	steps [][]string
	// failures 記錄工具回傳錯誤的詳細內容（錯誤訊息與模型送出的參數），供診斷。
	failures []string
	// errs 記錄工具回傳的錯誤（工具名稱與錯誤內容，不含參數），供報表彙整。
	errs []toolErr
	// replaceOK 依呼叫順序記錄 replace_draft 每次是否成功。
	replaceOK []bool
	lastArgs  map[string]string
	// args 記錄這次回覆每次函式呼叫的參數（JSON），依工具名稱分組。
	args map[string][]string
}

// toolErr 是一次工具錯誤：工具名稱與回傳的錯誤內容。
type toolErr struct{ tool, msg string }

// noteFailures 檢查送回模型的工具結果，若是錯誤就記下訊息；create_meal_draft 另附模型送出的參數（截斷）。
// replace_draft 的每次結果另記成功與否。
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
		// ADK 把工具錯誤放在回應的 error 鍵；不比對整份內容，免得成功結果中的品名或備註被誤判。
		_, failed := fr.Response["error"]
		r.mu.Lock()
		if fr.Name == "replace_draft" {
			r.replaceOK = append(r.replaceOK, !failed)
		}
		if !failed {
			r.mu.Unlock()
			continue
		}
		r.errs = append(r.errs, toolErr{tool: fr.Name, msg: string(b)})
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

// reset 在送出下一則訊息前清空所有紀錄。
func (r *toolRecorder) reset() {
	r.take()
	r.takeSteps()
	r.takeFailures()
	r.takeOutcomes()
	r.takeArgs()
}

// takeOutcomes 取出並清空這次回覆的工具錯誤與 replace_draft 每次的結果。
func (r *toolRecorder) takeOutcomes() ([]toolErr, []bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	errs, ok := r.errs, r.replaceOK
	r.errs, r.replaceOK = nil, nil
	return errs, ok
}

func (r *toolRecorder) Name() string { return r.inner.Name() }

func (r *toolRecorder) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		r.noteFailures(req)
		r.mu.Lock()
		stepIdx := len(r.steps)
		r.steps = append(r.steps, nil)
		r.mu.Unlock()
		for resp, err := range r.inner.GenerateContent(ctx, req, stream) {
			if resp != nil && resp.Content != nil && !resp.Partial {
				for _, p := range resp.Content.Parts {
					if p.FunctionCall != nil {
						r.mu.Lock()
						r.calls = append(r.calls, p.FunctionCall.Name)
						if stepIdx < len(r.steps) {
							r.steps[stepIdx] = append(r.steps[stepIdx], p.FunctionCall.Name)
						}
						if r.lastArgs == nil {
							r.lastArgs = map[string]string{}
						}
						b, _ := json.Marshal(p.FunctionCall.Args)
						r.lastArgs[p.FunctionCall.Name] = string(b)
						if r.args == nil {
							r.args = map[string][]string{}
						}
						r.args[p.FunctionCall.Name] = append(r.args[p.FunctionCall.Name], string(b))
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

// takeArgs 取出並清空各工具呼叫的參數。
func (r *toolRecorder) takeArgs() map[string][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.args
	r.args = nil
	return out
}

// takeSteps 取出並清空每步的工具呼叫。
func (r *toolRecorder) takeSteps() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.steps
	r.steps = nil
	return out
}

// releaseCaches 在測試結束時刪除 models 建立的顯式快取。測試內的 context 此時多半已取消，另給一段期限。
func releaseCaches(models *agent.Models) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	models.Release(ctx)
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

// seedExpenses 以已入帳支出（分類「日用品」）為使用者建立紀錄，每筆一份紀錄。
func seedExpenses(ctx context.Context, t *testing.T, pool *pgxpool.Pool, ev *events.Service, uid uuid.UUID, now time.Time, list []seedExpense) {
	t.Helper()
	if len(list) == 0 {
		return
	}
	cats, err := (&categories.Service{Pool: pool}).List(ctx, uid, categories.KindExpense)
	testdb.Require(t, err == nil, "列出分類：%v", err)
	var cat uuid.UUID
	for _, c := range cats {
		if c.Name == "日用品" {
			cat = c.ID
			break
		}
	}
	testdb.Require(t, cat != uuid.Nil, "找不到分類 日用品")
	jan1 := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	for _, e := range list {
		on := now.AddDate(0, 0, -e.DaysAgo)
		if on.Before(jan1) {
			on = jan1
		}
		lines, err := json.Marshal(map[string]any{"expenses": []map[string]any{{
			"amount": e.Amount, "merchant": e.Merchant, "item": e.Item, "category_id": cat.String(), "tag_ids": []string{}}}})
		testdb.Require(t, err == nil, "支出 JSON：%v", err)
		d, err := ev.CreateDraft(ctx, uid, events.CreateInput{Kind: "general", OccurredOn: on.Format("2006-01-02"),
			Payload: map[string]json.RawMessage{"finance": lines}})
		testdb.Require(t, err == nil, "建立支出：%v", err)
		_, err = ev.Confirm(ctx, uid, d.ID)
		testdb.Require(t, err == nil, "確認支出：%v", err)
	}
}

// evalRun 是一次回覆的結果。
type evalRun struct {
	tools  []string
	tokens int
	output int // 輸出加思考 token
	ok     bool
	err    error

	errs      []toolErr // 這一輪工具回傳的錯誤
	replaceOK []bool    // 這一輪 replace_draft 每次是否成功（依呼叫順序）

	// 以下只在有圖片的第一則回覆填入。
	image      bool
	firstNote  bool // 第一步就呼叫 note_images
	hasDesc    bool // 事後附件有描述
	backfilled bool // 有描述但該輪沒呼叫 note_images（由背景補上）
}

func TestLiveEval(t *testing.T) {
	if os.Getenv("GOOGLE_CLOUD_PROJECT") == "" {
		t.Skip("GOOGLE_CLOUD_PROJECT 未設定，略過真模型評估")
	}
	var cases []liveCase
	if err := json.Unmarshal(liveCasesJSON, &cases); err != nil {
		t.Fatalf("解析 live_cases.json：%v", err)
	}
	for _, c := range cases {
		if err := validateRanges(c); err != nil {
			t.Fatalf("案例 %s：%v", c.Name, err)
		}
	}
	groups := os.Getenv("KEEL_EVAL_GROUPS")
	if groups == "" {
		groups = "finance"
	}
	want := map[string]bool{}
	for _, g := range strings.Split(groups, ",") {
		want[strings.TrimSpace(g)] = true
	}
	onlyCases := map[string]bool{}
	if s := os.Getenv("KEEL_EVAL_CASES"); s != "" {
		known := map[string]bool{}
		for _, c := range cases {
			known[c.Name] = true
		}
		for _, n := range strings.Split(s, ",") {
			n = strings.TrimSpace(n)
			if !known[n] {
				t.Fatalf("KEEL_EVAL_CASES：找不到案例 %q", n)
			}
			onlyCases[n] = true
		}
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
	// KEEL_EVAL_MODEL 與 KEEL_GEMINI_MODELS 的單項格式相同（模型或模型:等級）；未設定時用預設清單的第一項。
	var spec agent.ModelSpec
	if v := os.Getenv("KEEL_EVAL_MODEL"); v != "" {
		s, err := agent.ParseModelSpec(v)
		if err != nil {
			t.Fatalf("KEEL_EVAL_MODEL：%v", err)
		}
		spec = s
	} else {
		specs, err := agent.ModelSpecsFromEnv(os.Getenv)
		testdb.Require(t, err == nil, "KEEL_GEMINI_MODELS: %v", err)
		spec = specs[0]
	}
	level := spec.LevelLabel()
	t.Logf("模型：%s，思考等級：%s", spec.Name, level)
	all, err := agent.NewModelsFromEnv(ctx, []agent.ModelSpec{spec}, agent.EnvTest)
	testdb.Require(t, err == nil, "model: %v", err)
	t.Cleanup(func() { releaseCaches(all) }) // 中途失敗時也刪除已建立的快取
	inner, ok := all.Get(spec.Name)
	testdb.Require(t, ok, "找不到模型 %s", spec.Name)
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
	var uids []uuid.UUID
	for _, c := range cases {
		if !want[c.Group] || (len(onlyCases) > 0 && !onlyCases[c.Name]) {
			continue
		}
		order = append(order, c)
		for _, tn := range c.Turns {
			order = append(order, liveCase{Name: c.Name + "/" + tn.Name, Group: c.Group})
		}
		for i := 0; i < runs; i++ {
			uid := seedEvalUser(ctx, t, pool, ev, time.Now())
			uids = append(uids, uid)
			seedFoods(ctx, t, pool, uid, c.SeedFoods)
			for _, text := range c.Instructions {
				_, err := (&chat.Service{Pool: pool}).CreateInstruction(ctx, uid, text)
				testdb.Require(t, err == nil, "建立自訂指示：%v", err)
			}
			seedExpenses(ctx, t, pool, ev, uid, time.Now(), c.SeedExpenses)
			conv, err := svc.Chat.CreateConversation(ctx, uid, models.Default())
			testdb.Require(t, err == nil, "conversation: %v", err)
			var attIDs []uuid.UUID
			for _, img := range c.Images {
				data, err := os.ReadFile(filepath.Join("testdata", img))
				testdb.Require(t, err == nil, "讀取圖片 %s：%v", img, err)
				att, err := svc.Attachments.Upload(ctx, uid, bytes.NewReader(data))
				testdb.Require(t, err == nil, "上傳圖片 %s：%v", img, err)
				attIDs = append(attIDs, att.ID)
			}
			h := &harness{t: t, pool: pool, uid: uid, convo: conv.ID}
			rec.reset()
			res, err := svc.Reply(ctx, uid, conv.ID, c.Text, attIDs, func(agent.Delta) {})
			steps := rec.takeSteps()
			args := rec.takeArgs()
			r := evalRun{tools: rec.take(), err: err}
			r.errs, r.replaceOK = rec.takeOutcomes()
			for _, f := range rec.takeFailures() {
				t.Logf("[%s #%d] %s", c.Name, i+1, f)
			}
			if err == nil {
				r.tokens = sumTokens(ctx, t, pool, uid, conv.ID)
				r.output = sumOutputTokens(ctx, t, pool, uid, conv.ID)
				t.Logf("[%s #%d] 工具=%v token=%d 輸出token=%d 回覆=%s", c.Name, i+1, r.tools, r.tokens, r.output,
					strings.ReplaceAll(strings.TrimSpace(res.AssistantMessage.Content), "\n", " "))
			} else {
				t.Logf("[%s #%d] 回覆失敗：%v 工具=%v", c.Name, i+1, err, r.tools)
			}
			r.ok = err == nil && passes(c, r.tools)
			if err == nil {
				if why := usageProblem(res); why != "" {
					t.Logf("[%s #%d] 未通過：%s", c.Name, i+1, why)
					r.ok = false
				}
				if why := echoedToolContext(res); why != "" {
					t.Logf("[%s #%d] 未通過：%s", c.Name, i+1, why)
					r.ok = false
				}
			}
			// 有後續輪次時，案例層級的斷言改檢查最後一輪。
			if err == nil && len(c.Turns) == 0 {
				for _, why := range append(checkCase(ctx, t, ev, uid, c, r.tools, res), checkArgs(c, h.withUUIDs(args))...) {
					t.Logf("[%s #%d] 未通過：%s", c.Name, i+1, why)
					r.ok = false
				}
			}
			// min_entries 檢查第一則建立的草稿：後續輪次可能合併或刪減紀錄，筆數不代表第一次的辨識結果。
			if err == nil && len(c.Turns) > 0 && c.MinEntries > 0 {
				for _, why := range checkCase(ctx, t, ev, uid, liveCase{MinEntries: c.MinEntries}, r.tools, res) {
					t.Logf("[%s #%d] 未通過：%s", c.Name, i+1, why)
					r.ok = false
				}
			}
			if err == nil {
				for _, s := range c.FirstReplyContains {
					if !strings.Contains(res.AssistantMessage.Content, s) {
						t.Logf("[%s #%d] 未通過：第一則回覆沒有提到 %s", c.Name, i+1, s)
						r.ok = false
					}
				}
			}
			if len(attIDs) > 0 {
				r.image = true
				first := firstOf(steps)
				r.firstNote = slices.Contains(first, "note_images")
				for _, n := range c.FirstStep {
					if !slices.Contains(first, n) {
						t.Logf("[%s #%d] 未通過：第一步沒有呼叫 %s（第一步=%v）", c.Name, i+1, n, first)
						r.ok = false
					}
				}
				svc.WaitIdle()
				descs := attachmentDescriptions(ctx, t, pool, uid, attIDs)
				r.hasDesc = len(descs) > 0
				r.backfilled = r.hasDesc && !slices.Contains(r.tools, "note_images")
				t.Logf("[%s #%d] 圖片描述=%s", c.Name, i+1, strings.ReplaceAll(strings.Join(descs, " | "), "\n", " "))
				for _, why := range checkDescriptions(c, descs) {
					t.Logf("[%s #%d] 未通過：%s", c.Name, i+1, why)
					r.ok = false
				}
			}
			svc.WaitIdle() // 背景補圖片描述的用量也要算進來
			if err == nil {
				r.tokens = sumTokens(ctx, t, pool, uid, conv.ID)
				r.output = sumOutputTokens(ctx, t, pool, uid, conv.ID)
			}
			prev, prevOut := r.tokens, r.output
			results[c.Name] = append(results[c.Name], r)
			lastIDs := res.AssistantMessage.EventIDs
			for ti, tn := range c.Turns {
				if err != nil { // 第一則失敗，對話已不可靠，後續輪次直接記為失敗
					results[c.Name+"/"+tn.Name] = append(results[c.Name+"/"+tn.Name], evalRun{err: err})
					continue
				}
				tc := liveCase{Name: c.Name + "/" + tn.Name, Group: c.Group, Require: tn.Require, Forbid: tn.Forbid,
					ArgsContain: tn.ArgsContain, ArgsNotContain: tn.ArgsNotContain}
				if tn.DiscardBefore.active() {
					gone, derr := discardDrafts(ctx, ev, uid, lastIDs, tn.DiscardBefore)
					testdb.Require(t, derr == nil, "[%s #%d] 捨棄草稿：%v", tc.Name, i+1, derr)
					t.Logf("[%s #%d] 送出前捨棄 %d 份草稿", tc.Name, i+1, len(gone))
				}
				var energyBefore decimal.Decimal
				if tn.EnergyDecrease {
					energyBefore = draftMealEnergy(ctx, t, ev, uid)
				}
				rec.reset()
				tres, err := svc.Reply(ctx, uid, conv.ID, tn.Text, nil, func(agent.Delta) {})
				tr := evalRun{tools: rec.take(), err: err}
				tr.errs, tr.replaceOK = rec.takeOutcomes()
				targs := rec.takeArgs()
				if err == nil {
					lastIDs = tres.AssistantMessage.EventIDs
				}
				rec.takeSteps()
				for _, f := range rec.takeFailures() {
					t.Logf("[%s #%d] %s", tc.Name, i+1, f)
				}
				if err == nil {
					total := sumTokens(ctx, t, pool, uid, conv.ID)
					totalOut := sumOutputTokens(ctx, t, pool, uid, conv.ID)
					tr.tokens, prev = total-prev, total
					tr.output, prevOut = totalOut-prevOut, totalOut
					t.Logf("[%s #%d] 工具=%v token=%d 輸出token=%d 回覆=%s", tc.Name, i+1, tr.tools, tr.tokens, tr.output,
						strings.ReplaceAll(strings.TrimSpace(tres.AssistantMessage.Content), "\n", " "))
				} else {
					t.Logf("[%s #%d] 回覆失敗：%v 工具=%v", tc.Name, i+1, err, tr.tools)
				}
				tr.ok = err == nil && passes(tc, tr.tools) && passesAny(tn.RequireAny, tr.tools)
				if !tr.ok && err == nil {
					t.Logf("[%s #%d] 未通過：工具=%v require=%v require_any=%v forbid=%v", tc.Name, i+1, tr.tools, tn.Require, tn.RequireAny, tn.Forbid)
				}
				if err == nil {
					why := checkArgs(tc, h.withUUIDs(targs))
					if u := usageProblem(tres); u != "" {
						why = append(why, u)
					}
					if e := echoedToolContext(tres); e != "" {
						why = append(why, e)
					}
					if tn.EnergyDecrease {
						after := draftMealEnergy(ctx, t, ev, uid)
						if !after.LessThan(energyBefore) {
							why = append(why, fmt.Sprintf("飲食草稿熱量沒有變少（%s → %s kcal）", energyBefore, after))
						}
					}
					for _, w := range why {
						t.Logf("[%s #%d] 未通過：%s", tc.Name, i+1, w)
						tr.ok = false
					}
				}
				if err == nil && ti == len(c.Turns)-1 {
					last := c
					last.MinEntries = 0 // 已在第一則檢查
					for _, why := range checkCase(ctx, t, ev, uid, last, tr.tools, tres) {
						t.Logf("[%s #%d] 未通過：%s", tc.Name, i+1, why)
						tr.ok = false
					}
				}
				results[tc.Name] = append(results[tc.Name], tr)
			}
			svc.WaitIdle()
			// 每次執行都是新的種子使用者，系統提示不同，快取不會被下一次執行用到：用完即刪。
			all.Release(ctx)
		}
	}
	reportEval(t, spec.Name+":"+level, runs, order, results)
	reportUsage(ctx, t, pool, uids)
}

// reportUsage 依模型與種類印出這次評估所有使用者的 token 明細（含背景的標題、摘要、圖片描述與快取建立），供估算費用。
func reportUsage(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uids []uuid.UUID) {
	type key struct{ model, kind string }
	type sums struct{ calls, prompt, cached, output, thinking, toolPrompt int64 }
	all := map[key]*sums{}
	var keys []key
	for _, uid := range uids {
		err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT model, kind, count(*), coalesce(sum(prompt_tokens),0)::bigint, coalesce(sum(cached_tokens),0)::bigint,
				coalesce(sum(output_tokens),0)::bigint, coalesce(sum(thinking_tokens),0)::bigint, coalesce(sum(tool_prompt_tokens),0)::bigint
				FROM chat.llm_usage GROUP BY model, kind`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var k key
				var s sums
				if err := rows.Scan(&k.model, &k.kind, &s.calls, &s.prompt, &s.cached, &s.output, &s.thinking, &s.toolPrompt); err != nil {
					return err
				}
				a := all[k]
				if a == nil {
					a = &sums{}
					all[k] = a
					keys = append(keys, k)
				}
				a.calls += s.calls
				a.prompt += s.prompt
				a.cached += s.cached
				a.output += s.output
				a.thinking += s.thinking
				a.toolPrompt += s.toolPrompt
			}
			return rows.Err()
		})
		testdb.Require(t, err == nil, "用量明細：%v", err)
	}
	slices.SortFunc(keys, func(a, b key) int { return strings.Compare(a.model+a.kind, b.model+b.kind) })
	var b strings.Builder
	b.WriteString("\n用量明細（model kind 次數 輸入 快取命中 輸出 思考 工具提示）\n")
	for _, k := range keys {
		s := all[k]
		fmt.Fprintf(&b, "%s %s %d %d %d %d %d %d\n", k.model, k.kind, s.calls, s.prompt, s.cached, s.output, s.thinking, s.toolPrompt)
	}
	t.Log(b.String())
}

// usageProblem 檢查回覆有沒有帶回用量（呼叫次數、token）；正常時回空字串。
func usageProblem(res agent.ReplyResult) string {
	u := res.AssistantMessage.Usage
	if u == nil || u.Calls < 1 || u.Tokens <= 0 {
		return fmt.Sprintf("回覆沒有用量：%+v", u)
	}
	return ""
}

// echoedToolContext 檢查最終回覆文字有沒有照抄系統附加的查詢資料區塊；正常時回空字串。
func echoedToolContext(res agent.ReplyResult) string {
	if strings.Contains(res.AssistantMessage.Content, toolContextHeader) {
		return "回覆照抄了查詢資料區塊（含 " + toolContextHeader + "）"
	}
	return ""
}

// draftMealEnergy 加總使用者目前仍是草稿的飲食草稿熱量。
func draftMealEnergy(ctx context.Context, t *testing.T, ev *events.Service, uid uuid.UUID) decimal.Decimal {
	t.Helper()
	list, err := ev.List(ctx, uid, events.ListFilter{Status: "draft"})
	testdb.Require(t, err == nil, "列出草稿：%v", err)
	var total decimal.Decimal
	for _, s := range list {
		if s.Kind != diet.KindMeal {
			continue
		}
		e, err := ev.Get(ctx, uid, s.ID)
		testdb.Require(t, err == nil, "讀取草稿：%v", err)
		var c diet.Content
		testdb.Require(t, json.Unmarshal(e.Payload[diet.ModuleName], &c) == nil, "解析飲食草稿")
		for _, en := range c.Entries {
			total = total.Add(en.Nutrients.Energy)
		}
	}
	return total
}

// replaceSummary 統計有呼叫 replace_draft 的輪次數，與其中第一次呼叫就成功的輪次數。
func replaceSummary(results map[string][]evalRun) (firstOK, tried int) {
	for _, rs := range results {
		for _, r := range rs {
			if len(r.replaceOK) == 0 {
				continue
			}
			tried++
			if r.replaceOK[0] {
				firstOK++
			}
		}
	}
	return firstOK, tried
}

// failureLine 是報表中的一種工具錯誤：出現的案例、工具、錯誤內容與次數。
type failureLine struct {
	cases     []string
	tool, msg string
	count     int
}

// groupFailures 依工具與錯誤內容合併所有輪次的錯誤，依次數由多到少排序，次數相同時依出現順序。
func groupFailures(order []liveCase, results map[string][]evalRun) []failureLine {
	idx := map[toolErr]*failureLine{}
	var out []*failureLine
	for _, c := range order {
		for _, r := range results[c.Name] {
			for _, e := range r.errs {
				l := idx[e]
				if l == nil {
					l = &failureLine{tool: e.tool, msg: e.msg}
					idx[e] = l
					out = append(out, l)
				}
				l.count++
				if !slices.Contains(l.cases, c.Name) {
					l.cases = append(l.cases, c.Name)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *failureLine) int { return b.count - a.count })
	lines := make([]failureLine, len(out))
	for i, l := range out {
		lines[i] = *l
	}
	return lines
}

func firstOf(steps [][]string) []string {
	if len(steps) == 0 {
		return nil
	}
	return steps[0]
}

// attachmentDescriptions 讀取附件目前的描述（沒有描述的不在結果中）。
func attachmentDescriptions(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uid uuid.UUID, ids []uuid.UUID) []string {
	t.Helper()
	var out []string
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		m, err := chat.AttachmentDescriptions(ctx, tx, ids)
		for _, id := range ids {
			if d, ok := m[id]; ok {
				out = append(out, d)
			}
		}
		return err
	})
	testdb.Require(t, err == nil, "讀取附件描述：%v", err)
	return out
}

// checkDescriptions 檢查附件描述：每組關鍵字至少出現一個，且不含禁用字。
func checkDescriptions(c liveCase, descs []string) []string {
	if len(c.DescriptionAny) == 0 && len(c.DescriptionNone) == 0 {
		return nil
	}
	all := strings.Join(descs, "\n")
	if all == "" {
		return []string{"附件沒有描述"}
	}
	var why []string
	for _, group := range c.DescriptionAny {
		if !slices.ContainsFunc(group, func(k string) bool { return strings.Contains(all, k) }) {
			why = append(why, fmt.Sprintf("描述沒有提到 %v 其中之一", group))
		}
	}
	for _, k := range c.DescriptionNone {
		if strings.Contains(all, k) {
			why = append(why, "描述不該出現 "+k)
		}
	}
	return why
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

// passesAny 判斷 names 為空，或至少呼叫了其中一個。
func passesAny(names, called []string) bool {
	return len(names) == 0 || slices.ContainsFunc(names, func(n string) bool { return slices.Contains(called, n) })
}

// sumTokens 加總對話的計費 token（與產品顯示的用量同算法，見 chat.BillableTokens）。
func sumTokens(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uid, convID uuid.UUID) int {
	t.Helper()
	var n int64
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT COALESCE(SUM(`+chat.BillableTokensSQL+`), 0)::bigint FROM chat.llm_usage WHERE conversation_id = $1`,
			convID).Scan(&n)
	})
	testdb.Require(t, err == nil, "用量：%v", err)
	return int(n)
}

// sumOutputTokens 加總對話的輸出 token（輸出加思考），不含輸入與工具提示。
func sumOutputTokens(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uid, convID uuid.UUID) int {
	t.Helper()
	var n int64
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT COALESCE(SUM(output_tokens + thinking_tokens), 0)::bigint FROM chat.llm_usage WHERE conversation_id = $1`,
			convID).Scan(&n)
	})
	testdb.Require(t, err == nil, "輸出用量：%v", err)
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
		pass, tok, out := 0, 0, 0
		var seen []string
		for _, r := range rs {
			if r.ok {
				pass++
			}
			tok += r.tokens
			out += r.output
			seen = append(seen, "["+strings.Join(r.tools, ",")+"]")
		}
		a.pass += pass
		a.total += len(rs)
		a.tokens += tok
		fmt.Fprintf(&b, "%-4s %-14s 通過 %d/%d  平均 token %d  平均輸出 token %d  工具 %s\n", c.Group, c.Name, pass, len(rs), tok/max(len(rs), 1), out/max(len(rs), 1), strings.Join(seen, " "))
	}
	imgRuns, firstNote, withDesc, backfilled := 0, 0, 0, 0
	for _, rs := range results {
		for _, r := range rs {
			if !r.image {
				continue
			}
			imgRuns++
			if r.firstNote {
				firstNote++
			}
			if r.hasDesc {
				withDesc++
			}
			if r.backfilled {
				backfilled++
			}
		}
	}
	if imgRuns > 0 {
		fmt.Fprintf(&b, "note_images 第一步呼叫 %d/%d\n補漏 %d/%d（有描述 %d 次）\n", firstNote, imgRuns, backfilled, imgRuns, withDesc)
	}
	for _, g := range groupOrder {
		a := groups[g]
		fmt.Fprintf(&b, "組 %-8s 通過率 %d/%d (%.0f%%)  平均 token %d\n", g, a.pass, a.total, 100*float64(a.pass)/float64(max(a.total, 1)), a.tokens/max(a.total, 1))
	}
	if ok, tried := replaceSummary(results); tried > 0 {
		fmt.Fprintf(&b, "replace_draft 第一次成功 %d/%d\n", ok, tried)
	}
	if fs := groupFailures(order, results); len(fs) > 0 {
		b.WriteString("工具錯誤（次數 工具 案例：內容）\n")
		for _, f := range fs {
			msg := f.msg
			if r := []rune(msg); len(r) > 300 {
				msg = string(r[:300]) + "…"
			}
			fmt.Fprintf(&b, "%d %s %s：%s\n", f.count, f.tool, strings.Join(f.cases, "、"), msg)
		}
	}
	t.Log(b.String())
}

// seedFoods 為使用者建立食品；字串形式為料理（基準 1 碗、熱量 500），物件形式用給定的品牌與基準（熱量 350）。
func seedFoods(ctx context.Context, t *testing.T, pool *pgxpool.Pool, uid uuid.UUID, foods []seedFood) {
	t.Helper()
	fs := &diet.FoodService{Pool: pool}
	for _, f := range foods {
		in := diet.FoodInput{Kind: "food", Name: f.Name, BaseAmount: decimal.NewFromInt(1), BaseUnit: "碗",
			Nutrients: diet.Nutrients{Energy: decimal.NewFromInt(500)}, Source: "estimate",
			Units: []diet.Unit{{Name: "包", Amount: decimal.NewFromInt(1)}, {Name: "份", Amount: decimal.NewFromInt(1)}}}
		if f.object {
			amt, err := decimal.NewFromString(f.BaseAmount)
			testdb.Require(t, err == nil, "食品 %s base_amount：%v", f.Name, err)
			in.Brand, in.BaseAmount, in.BaseUnit = f.Brand, amt, f.BaseUnit
			in.Nutrients.Energy = decimal.NewFromInt(350)
			in.Units = []diet.Unit{{Name: "份", Amount: amt}}
		}
		_, err := fs.Create(ctx, uid, in)
		testdb.Require(t, err == nil, "食品 %s：%v", f.Name, err)
	}
}

// harness 是一個評估使用者在一個對話中的代號對照；模型送出的工具參數是代號，比對前要換回 UUID。
type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	uid   uuid.UUID
	convo uuid.UUID
}

// userLevelTables 是使用者層級代號（c、a、i）對應的資料表，其餘代號查對話代號表。
var userLevelTables = map[byte]string{'c': "finance.categories", 'a': "finance.accounts", 'i': "finance.instruments"}

// codeToken 是整個字串值恰為一個代號（c3、e7、f12…）的樣子。
var codeToken = regexp.MustCompile(`^[caiexmfprL][1-9][0-9]*$`)

var quotedCode = regexp.MustCompile(`"[caiexmfprL][1-9][0-9]*"`)

// lookup 把代號換回 UUID，不檢查是否已輸出；清單代號（L）與不存在的代號回傳 false。
func (h *harness) lookup(code string) (uuid.UUID, bool) {
	if !codeToken.MatchString(code) || code[0] == 'L' {
		return uuid.Nil, false
	}
	n, _ := strconv.Atoi(code[1:])
	var id uuid.UUID
	ctx := context.Background()
	err := db.WithUserTx(ctx, h.pool, h.uid, func(tx pgx.Tx) error {
		if table, ok := userLevelTables[code[0]]; ok {
			return tx.QueryRow(ctx, `SELECT id FROM `+table+` WHERE user_id = $1 AND ref_no = $2`, h.uid, n).Scan(&id)
		}
		return tx.QueryRow(ctx, `SELECT target FROM chat.ref_codes WHERE conversation_id = $1 AND code = $2`, h.convo, code).Scan(&id)
	})
	return id, err == nil
}

// uuidOf 把代號換回 UUID；找不到時讓測試失敗。
func (h *harness) uuidOf(code string) uuid.UUID {
	h.t.Helper()
	id, ok := h.lookup(code)
	testdb.Require(h.t, ok, "代號 %s 找不到對應的記錄", code)
	return id
}

// expandCodes 把 s（工具參數的 JSON 文字）中整個字串值為代號者換成 UUID；找不到的代號保持原樣。
func expandCodes(s string, resolve func(string) (uuid.UUID, bool)) string {
	return quotedCode.ReplaceAllStringFunc(s, func(m string) string {
		if id, ok := resolve(m[1 : len(m)-1]); ok {
			return `"` + id.String() + `"`
		}
		return m
	})
}

// withUUIDs 回傳每筆參數後面附上換成 UUID 的版本，讓 args_contain 與 args_not_contain 的字串寫代號或 UUID 都能比對。
func (h *harness) withUUIDs(args map[string][]string) map[string][]string {
	out := make(map[string][]string, len(args))
	for name, list := range args {
		for _, a := range list {
			out[name] = append(out[name], a+"\n"+expandCodes(a, h.lookup))
		}
	}
	return out
}

// checkArgs 檢查 args_contain 與 args_not_contain，回傳未通過的原因（依工具名稱排序）。
func checkArgs(c liveCase, args map[string][]string) []string {
	var why []string
	for _, name := range slices.Sorted(maps.Keys(c.ArgsContain)) {
		for _, want := range c.ArgsContain[name] {
			if !slices.ContainsFunc(args[name], func(a string) bool { return strings.Contains(a, want) }) {
				why = append(why, fmt.Sprintf("%s 參數缺少 %q", name, want))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.ArgsNotContain)) {
		for _, bad := range c.ArgsNotContain[name] {
			if slices.ContainsFunc(args[name], func(a string) bool { return strings.Contains(a, bad) }) {
				why = append(why, fmt.Sprintf("%s 參數不得包含 %q", name, bad))
			}
		}
	}
	return why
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
	if c.NoTools && len(called) > 0 {
		why = append(why, "不應呼叫工具："+strings.Join(called, " "))
	}
	for _, bad := range c.ReplyNotContains {
		if strings.Contains(res.AssistantMessage.Content, bad) {
			why = append(why, "回覆不得包含 "+bad)
		}
	}
	if c.RefFood == "" && !c.NoRef && !c.NoSave && !c.Components && c.ComponentRefFood == "" && c.NoComponentRef == "" && c.MinEntries == 0 && len(c.ComponentQty) == 0 && c.ProteinRange == nil {
		return why
	}
	type meal struct {
		Entries []struct {
			Name      string           `json:"name"`
			FoodID    *string          `json:"food_id"`
			FoodName  *string          `json:"food_name"`
			Quantity  *decimal.Decimal `json:"quantity"`
			Unit      *string          `json:"unit"`
			Nutrients struct {
				Protein decimal.Decimal `json:"protein"`
			} `json:"nutrients"`
			Components []struct {
				Name     string          `json:"name"`
				FoodID   *string         `json:"food_id"`
				FoodName *string         `json:"food_name"`
				Quantity decimal.Decimal `json:"quantity"`
				Unit     string          `json:"unit"`
			} `json:"components"`
		} `json:"entries"`
		NewFoods []struct {
			Save bool `json:"save"`
		} `json:"new_foods"`
	}
	var meals []meal
	var raws []string
	for _, id := range res.AssistantMessage.EventIDs {
		e, err := ev.Get(ctx, uid, id)
		testdb.Require(t, err == nil, "讀取草稿：%v", err)
		if e.Kind != diet.KindMeal {
			continue
		}
		var m meal
		testdb.Require(t, json.Unmarshal(e.Payload[diet.ModuleName], &m) == nil, "解析飲食草稿")
		meals = append(meals, m)
		raws = append(raws, string(e.Payload[diet.ModuleName]))
	}
	if len(meals) == 0 {
		return append(why, "沒有飲食草稿")
	}
	refFound, anyRef, anySave, anyComponents, compRef, noRefHit := false, false, false, false, false, false
	entries := 0
	qtyOK := map[string]bool{}
	qtySeen := map[string][]string{}
	protein := decimal.Zero
	// 自行估算整道料理時紀錄沒有用量，這種情況不檢查用量（改看 protein_range）。
	matchQty := func(name string, foodName *string, qty decimal.Decimal, unit string) {
		for key, rng := range c.ComponentQty {
			if !strings.Contains(name, key) && (foodName == nil || !strings.Contains(*foodName, key)) {
				continue
			}
			q := qty.InexactFloat64()
			qtySeen[key] = append(qtySeen[key], qty.String()+" "+unit)
			if unit == "g" && q >= rng[0] && q <= rng[1] {
				qtyOK[key] = true
			}
		}
	}
	for _, m := range meals {
		entries += len(m.Entries)
		for _, e := range m.Entries {
			anyComponents = anyComponents || len(e.Components) > 0
			protein = protein.Add(e.Nutrients.Protein)
			if len(e.Components) == 0 && e.Quantity != nil && e.Unit != nil {
				matchQty(e.Name, e.FoodName, *e.Quantity, *e.Unit)
			}
			if c.NoComponentRef != "" && e.FoodID != nil && e.FoodName != nil && *e.FoodName == c.NoComponentRef {
				noRefHit = true
			}
			for _, cp := range e.Components {
				matchQty(cp.Name, cp.FoodName, cp.Quantity, cp.Unit)
				if cp.FoodName == nil {
					continue
				}
				if cp.FoodID != nil && *cp.FoodName == c.ComponentRefFood {
					compRef = true
				}
				if c.NoComponentRef != "" && cp.FoodID != nil && *cp.FoodName == c.NoComponentRef {
					noRefHit = true
				}
			}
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
	if c.ComponentRefFood != "" && !compRef {
		why = append(why, "沒有在 components 引用 "+c.ComponentRefFood)
	}
	if noRefHit {
		why = append(why, "不該引用 "+c.NoComponentRef)
	}
	if c.Components && !anyComponents {
		why = append(why, "飲食草稿沒有 components")
	}
	if c.NoRef && anyRef {
		why = append(why, "不該引用食品資料庫")
	}
	if entries < c.MinEntries {
		why = append(why, fmt.Sprintf("飲食紀錄 %d 筆，至少要 %d 筆", entries, c.MinEntries))
	}
	if c.NoSave && anySave {
		why = append(why, "new_foods 不該 save")
	}
	for key, rng := range c.ComponentQty {
		if len(qtySeen[key]) == 0 {
			t.Logf("[%s] component_qty 略過 %s：沒有帶用量的紀錄或明細", c.Name, key)
			continue
		}
		if !qtyOK[key] {
			why = append(why, fmt.Sprintf("%s 用量應在 %g–%g g，實際 %v；草稿：%s", key, rng[0], rng[1], qtySeen[key], strings.Join(raws, " | ")))
		}
	}
	if r := c.ProteinRange; r != nil {
		if p := protein.InexactFloat64(); p < r[0] || p > r[1] {
			why = append(why, fmt.Sprintf("蛋白質合計應在 %g–%g g，實際 %s g；草稿：%s", r[0], r[1], protein.String(), strings.Join(raws, " | ")))
		}
	}
	return why
}

// checkArgs：args_contain 要有至少一次呼叫的參數含每個字串；args_not_contain 任何一次都不得包含。
func TestCheckArgs(t *testing.T) {
	c := liveCase{
		ArgsContain:    map[string][]string{"propose_settings_change": {"food_update"}},
		ArgsNotContain: map[string][]string{"propose_settings_change": {"food_archive"}},
	}
	ok := map[string][]string{"propose_settings_change": {`{"ops":[{"op":"food_update"}]}`}}
	testdb.Require(t, len(checkArgs(c, ok)) == 0, "ok: %v", checkArgs(c, ok))
	missing := map[string][]string{"propose_settings_change": {`{"ops":[{"op":"food_create"}]}`}}
	testdb.Require(t, slices.Equal(checkArgs(c, missing), []string{`propose_settings_change 參數缺少 "food_update"`}), "missing: %v", checkArgs(c, missing))
	notCalled := map[string][]string{}
	testdb.Require(t, slices.Equal(checkArgs(c, notCalled), []string{`propose_settings_change 參數缺少 "food_update"`}), "not called: %v", checkArgs(c, notCalled))
	both := map[string][]string{"propose_settings_change": {`{"op":"food_archive"}`, `{"op":"food_update"}`}}
	testdb.Require(t, slices.Equal(checkArgs(c, both), []string{`propose_settings_change 參數不得包含 "food_archive"`}), "both: %v", checkArgs(c, both))
}

// expandCodes 只換整個字串值為代號者；withUUIDs 的結果同時保留代號與 UUID 兩種寫法。
func TestExpandCodes(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	resolve := func(c string) (uuid.UUID, bool) { return id, c == "c3" }
	got := expandCodes(`{"category_id":"c3","note":"c3 好","x":"c4","id":"f12abc"}`, resolve)
	want := `{"category_id":"` + id.String() + `","note":"c3 好","x":"c4","id":"f12abc"}`
	testdb.Require(t, got == want, "expandCodes: %s", got)
	c := liveCase{ArgsContain: map[string][]string{"t": {`"c3"`, id.String()}}, ArgsNotContain: map[string][]string{"t": {"c4"}}}
	raw := `{"a":"c3"}`
	args := map[string][]string{"t": {raw + "\n" + expandCodes(raw, resolve)}}
	testdb.Require(t, len(checkArgs(c, args)) == 0, "code or uuid: %v", checkArgs(c, args))
}

// 案例檔能解析；discard_before 為 true 時是全部，字串時是比對字，其他型別或空字串報錯。
func TestLiveCasesParse(t *testing.T) {
	var cases []liveCase
	testdb.Require(t, json.Unmarshal(liveCasesJSON, &cases) == nil, "解析 live_cases.json")
	var all, match int
	for _, c := range cases {
		for _, tn := range c.Turns {
			if tn.DiscardBefore.All {
				all++
			}
			if tn.DiscardBefore.Match != "" {
				match++
			}
		}
	}
	testdb.Require(t, all == 1 && match == 1, "discard_before all=%d match=%d", all, match)
	energy := 0
	for _, c := range cases {
		for _, tn := range c.Turns {
			if tn.EnergyDecrease {
				energy++
			}
		}
	}
	testdb.Require(t, energy == 2, "energy_decrease %d", energy)
	var d discardSpec
	testdb.Require(t, json.Unmarshal([]byte(`1`), &d) != nil, "number should fail")
	testdb.Require(t, json.Unmarshal([]byte(`""`), &d) != nil, "empty string should fail")
}

// discardDrafts：true 捨棄全部草稿（已確認的略過），字串只捨棄內容含該字的草稿。
func TestDiscardDrafts(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	ev := &events.Service{Pool: pool, Modules: server.EventModules(pool)}
	uid := testdb.NewUser(t, pool)
	meal := func(name string) uuid.UUID {
		p := fmt.Sprintf(`{"entries":[{"eaten_at":"2026-11-19T12:30:00+08:00","meal_tag":"lunch","source":"estimate","name":%q,"nutrients":{"energy":"300"}}]}`, name)
		d, err := ev.CreateDraft(ctx, uid, events.CreateInput{Kind: "meal", OccurredOn: "2026-11-19",
			Payload: map[string]json.RawMessage{"diet": json.RawMessage(p)}})
		testdb.Require(t, err == nil, "draft: %v", err)
		return d.ID
	}
	a, b, c := meal("滷肉飯"), meal("貢丸湯"), meal("滷肉飯")
	_, err := ev.Confirm(ctx, uid, c)
	testdb.Require(t, err == nil, "confirm: %v", err)

	gone, err := discardDrafts(ctx, ev, uid, []uuid.UUID{a, b, c}, discardSpec{Match: "滷肉飯"})
	testdb.Require(t, err == nil && slices.Equal(gone, []uuid.UUID{a}), "match: %v %v", gone, err)
	gone, err = discardDrafts(ctx, ev, uid, []uuid.UUID{a, b, c}, discardSpec{All: true})
	testdb.Require(t, err == nil && slices.Equal(gone, []uuid.UUID{b}), "all: %v %v", gone, err)
	for id, want := range map[uuid.UUID]string{a: "discarded", b: "discarded", c: "confirmed"} {
		e, err := ev.Get(ctx, uid, id)
		testdb.Require(t, err == nil && e.Status == want, "%s status %s want %s", id, e.Status, want)
	}
}

// replaceSummary 只算有呼叫 replace_draft 的輪次，以第一次呼叫的結果判斷；groupFailures 合併相同錯誤並依次數排序。
func TestReplaceSummaryAndFailures(t *testing.T) {
	bad := toolErr{tool: "replace_draft", msg: `{"error":"缺 occurred_on"}`}
	other := toolErr{tool: "create_meal_draft", msg: `{"error":"x"}`}
	results := map[string][]evalRun{
		"A":   {{replaceOK: []bool{true}}, {replaceOK: []bool{false, true}, errs: []toolErr{bad}}},
		"A/B": {{}, {replaceOK: []bool{false}, errs: []toolErr{bad, other}}},
	}
	ok, tried := replaceSummary(results)
	testdb.Require(t, ok == 1 && tried == 3, "summary %d/%d", ok, tried)

	fs := groupFailures([]liveCase{{Name: "A"}, {Name: "A/B"}}, results)
	testdb.Require(t, len(fs) == 2 && fs[0].count == 2 && fs[0].tool == "replace_draft" && slices.Equal(fs[0].cases, []string{"A", "A/B"}) &&
		fs[1].count == 1 && fs[1].tool == "create_meal_draft", "failures %+v", fs)
}

func TestPassesAny(t *testing.T) {
	testdb.Require(t, passesAny(nil, nil), "empty")
	testdb.Require(t, passesAny([]string{"a", "b"}, []string{"x", "b"}), "one hit")
	testdb.Require(t, !passesAny([]string{"a", "b"}, []string{"x"}), "no hit")
}

// validateRanges 確認 component_qty 與 protein_range 都寫成 [最小, 最大]：值的個數不對或最小大於最大時，案例會誤判且看不出原因。
func validateRanges(c liveCase) error {
	for key, r := range c.ComponentQty {
		if !validRange(r) {
			return fmt.Errorf("component_qty %s 必須是 [最小, 最大]，實際 %v", key, r)
		}
	}
	if c.ProteinRange != nil && !validRange(c.ProteinRange) {
		return fmt.Errorf("protein_range 必須是 [最小, 最大]，實際 %v", c.ProteinRange)
	}
	return nil
}

func validRange(r []float64) bool { return len(r) == 2 && r[0] <= r[1] && r[1] > 0 }
