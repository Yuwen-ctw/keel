package agent_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func TestReply_PromptListsCategoriesAndAccounts(t *testing.T) {
	f := setup(t)
	food := f.category("伙食")
	cs := &categories.Service{Pool: f.pool}
	sub, err := cs.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "早餐", ParentID: &food})
	testdb.Require(t, err == nil, "sub: %v", err)
	old, err := cs.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "舊分類"})
	testdb.Require(t, err == nil, "old: %v", err)
	_, err = cs.Archive(f.ctx, f.uid, old.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	acct, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: "錢包", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "account: %v", err)

	f.setTitle(f.conv.ID, "記帳")
	f.model.Steps = []agenttest.Step{{Text: "好的"}}
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)

	sys := systemText(f.model.Requests[0])
	foodCode, subCode, acctCode := f.userCode("finance.categories", food), f.userCode("finance.categories", sub.ID), f.userCode("finance.accounts", acct.ID)
	for _, want := range []string{"## 分類", "｜" + foodCode + "\n", "｜" + subCode + "\n", "早餐", "## 帳戶", "錢包", "｜" + acctCode} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q:\n%s", want, sys)
	}
	testdb.Require(t, !strings.Contains(sys, "舊分類"), "archived category listed:\n%s", sys)
	// 子分類標出上層名稱。
	line := ""
	for _, l := range strings.Split(sys, "\n") {
		if strings.HasSuffix(l, "｜"+subCode) {
			line = l
		}
	}
	testdb.Require(t, strings.Contains(line, "伙食"), "sub category line lacks parent: %q", line)
	// 跨工具規則：直接用清單代號；重複檢查說明已搬進 create_draft 描述，系統提示不再要求先查。
	testdb.Require(t, strings.Contains(sys, "不需要再呼叫 list_categories") && !strings.Contains(sys, "possible_duplicates") && !strings.Contains(sys, "記帳前先用 search_records"), "rules:\n%s", sys)
}

func TestReply_PromptOmitsMergedCategories(t *testing.T) {
	f := setup(t)
	food := f.category("伙食")
	cs := &categories.Service{Pool: f.pool}
	old, err := cs.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "餐費舊"})
	testdb.Require(t, err == nil, "old: %v", err)
	_, err = cs.Merge(f.ctx, f.uid, old.ID, food)
	testdb.Require(t, err == nil, "merge: %v", err)
	f.setTitle(f.conv.ID, "記帳")
	f.model.Steps = []agenttest.Step{{Text: "好的"}}
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	sys := systemText(f.model.Requests[0])
	testdb.Require(t, strings.Contains(sys, "｜"+f.userCode("finance.categories", food)+"\n") && !strings.Contains(sys, "餐費舊"), "merged category listed:\n%s", sys)
}

// userCode 回傳分類（table 為 finance.categories）或帳戶（finance.accounts）的使用者層級代號：前綴加 ref_no。
func (f *fixture) userCode(table string, id uuid.UUID) string {
	f.t.Helper()
	var n int
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT ref_no FROM `+table+` WHERE id = $1`, id).Scan(&n)
	})
	testdb.Require(f.t, err == nil, "ref_no: %v", err)
	prefix := "c"
	if table == "finance.accounts" {
		prefix = "a"
	}
	return fmt.Sprintf("%s%d", prefix, n)
}

var uuidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// 系統提示的分類、帳戶列代號，沒有任何 UUID；同一天、都沒有摘要的兩個對話系統提示相同。
// 列出的代號不經工具輸出就能使用；已封存的分類不在提示中，要先出現在工具輸出才能用。
func TestSystemPromptUsesCodes(t *testing.T) {
	f := setup(t)
	f.category("伙食")
	f.category("交通")
	food := f.category("餐飲")
	cs := &categories.Service{Pool: f.pool}
	old, err := cs.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "舊分類"})
	testdb.Require(t, err == nil, "old: %v", err)
	_, err = cs.Archive(f.ctx, f.uid, old.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	acct, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: "錢包", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "account: %v", err)
	foodCode, oldCode, acctCode := f.userCode("finance.categories", food), f.userCode("finance.categories", old.ID), f.userCode("finance.accounts", acct.ID)
	testdb.Require(t, foodCode == "c3", "新使用者第三個分類應為 c3，got %s", foodCode)

	other := f.newConv(f.uid)
	f.setTitle(f.conv.ID, "記帳")
	f.setTitle(other.ID, "記帳二")
	f.model.Steps = []agenttest.Step{
		call("create_draft", lunchArgs(foodCode, "2026-11-19")), {Text: "已建立草稿"},
		call("create_draft", lunchArgs(oldCode, "2026-11-19")), {Text: "不行"},
	}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil && len(res.AssistantMessage.EventIDs) == 1, "reply 1: %v %+v", err, res.AssistantMessage)
	_, err = f.svc.Reply(f.ctx, f.uid, other.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply 2: %v", err)
	testdb.Require(t, len(f.model.Requests) == 4, "requests %d", len(f.model.Requests))

	sys := systemText(f.model.Requests[0])
	for _, want := range []string{"\n- expense｜餐飲｜c3\n", "\n- 錢包｜cash｜TWD｜" + acctCode} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q:\n%s", want, sys)
	}
	testdb.Require(t, !uuidRe.MatchString(sys), "system prompt has UUID %q", uuidRe.FindString(sys))
	testdb.Require(t, sys == systemText(f.model.Requests[2]), "兩個對話的系統提示不同")
	resp := fmt.Sprint(functionResponse(f.model.Requests[3], "create_draft"))
	testdb.Require(t, strings.Contains(resp, "這些代號尚未查看"), "封存分類的代號應尚未查看：%s", resp)
}

// 飲食提示詞：拆解料理用 search_ingredients 與 components、以生重估計；連鎖店與包裝食品才用 lookup_food_nutrition。
func TestReply_DietPromptBreakdown(t *testing.T) {
	f := setup(t)
	f.setTitle(f.conv.ID, "記帳")
	f.model.Steps = []agenttest.Step{{Text: "好的"}}
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	sys := systemText(f.model.Requests[0])
	for _, want := range []string{"search_ingredients", "components", "生重", "連鎖店"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
	testdb.Require(t, !strings.Contains(sys, "估算營養前先用 lookup_food_nutrition 上網查"), "old rule still present")
}

// 重新產生改用替換，並說明草稿清單是系統附加的資料。
func TestPrompt_ReplaceForRegenerate(t *testing.T) {
	f := setup(t)
	f.setTitle(f.conv.ID, "記帳")
	f.model.Steps = []agenttest.Step{{Text: "好的"}}
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	sys := systemText(f.model.Requests[0])
	for _, want := range []string{"用 replace_draft 整份替換，不先捨棄再新建", "助理訊息後的草稿清單是系統附加的資料"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// replySystemPrompt 送出一則訊息，回傳模型收到的系統提示。
func replySystemPrompt(t *testing.T) string {
	t.Helper()
	f := setup(t)
	f.setTitle(f.conv.ID, "記帳")
	f.model.Steps = []agenttest.Step{{Text: "好的"}}
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	return systemText(f.model.Requests[0])
}

// 使用者明確要求上網查或不要衛福部時，一般食物用 kind=generic 查。
func TestPrompt_GenericLookupRule(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{"kind=generic", "不要衛福部", "網路上查不到可信的資料"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 依照片估量時依參照物、容器與體積推算，回覆每個品項附一句依據。
func TestPrompt_PhotoEstimateSteps(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{"參照物", "容器", "體積", "每個品項附一句依據", "瀝乾", "得到照片中狀態的重量"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
	testdb.Require(t, !strings.Contains(sys, "不描述如何從外觀辨識食物"), "old rule still present")
}

// 生熟重：狀態一致優先，依使用者比例、同狀態樣品、參考範圍的順序決定用量；舊的生重規則已移除。
func TestPrompt_RawCookedRules(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{
		"自訂分析指示", "同狀態的樣品", "熟重 ÷ 生重", "0.70–0.85", "2.5–3.0", "葉菜類", "不換算",
		"沒說時視為使用者實際秤到的狀態", "另列為調味食材", "不做生熟換算",
		"使用者說的是熟重（或煮好的）時，同樣依下面的順序換算", "用量（quantity）填換算後的生重（或乾重）",
		"葉菜類除外，見第 4 步", "有與估到的狀態相同的樣品時優先選它",
	} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
	for _, old := range []string{"食材以生重估計；衛福部的熟食樣品（描述標示熟）以熟重估計", "名稱與狀態最接近的"} {
		testdb.Require(t, !strings.Contains(sys, old), "old rule still present: %q", old)
	}
}

// 估算依據標示生熟狀態與換算方式；文字給熟重而有換算時也附依據。
func TestPrompt_EstimateBasisShowsState(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{
		"熟重約 120 g，以熟重約為生重 75% 換算，生重約 160 g", "直接用熟樣品", "給的是熟重而有換算時，附一句換算依據",
	} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 修改自己的食品用 food_update；衛福部的食品不能修改。
func TestPrompt_FoodUpdateRule(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{"food_update", "不要用 food_archive 加 food_create", "衛福部的食品不能修改"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 沒有實際呼叫寫入工具並成功，不能說已建立或已更新；更正草稿用 replace_draft 實際更新。
func TestPrompt_NoUnperformedWriteClaims(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{"實際呼叫寫入工具", "才能說已建立、已更新", "照實說明尚未完成", "使用者更正本對話中待確認的記帳或飲食草稿時，用 replace_draft 實際更新"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 連鎖店、店家品項與包裝食品：先查自己的食品資料庫，沒有才上網查；查到的預設存入。
func TestPrompt_LookupOrder(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{
		"先用 search_foods 查自己的食品資料庫",
		"以 food_id 引用，不上網查",
		"查到（found=true）的品項放進 new_foods",
		"looked_up_at",
		"查到同名同品牌的食品時，查詢結果仍放進 new_foods 但 save=false",
		"更新資料庫的那筆",
		"網路也查不到（found=false）：估算，source=estimate",
	} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 舊規則（說出品牌但資料庫沒有就估算、new_foods 一律不存）不能與新順序並存。
func TestPrompt_NoContradictoryBrandRule(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, old := range []string{"資料庫沒有同品項時改為估算", "new_foods 的 save 一律 false"} {
		testdb.Require(t, !strings.Contains(sys, old), "old rule still present: %q", old)
	}
}

// 審查修正：明確要求上網查時仍先查資料庫（判斷同名同品牌）、相符要同品牌、一般食物查到也存、營養標示優先。
func TestPrompt_LookupOrderConsistent(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{
		"有同品牌（或同店家）且品項相符的食品",
		"品牌或店家不同、或資料庫的食品沒有品牌時，視為沒有相符",
		"略過第 2 步：仍先用 search_foods 查，但不引用",
		"lookup_food_nutrition 查到（found=true）的品項一律 save=true",
		"有營養標示時依營養標示的規則，不走這個順序",
	} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
	testdb.Require(t, !strings.Contains(sys, "略過第 1、2 步"), "old skip rule still present")
	testdb.Require(t, !strings.Contains(sys, "查到的品項依上方的取得順序"), "save rule still tied to order")
}

// 不再儲存參考網址，提示詞不要求照抄 source_urls。
func TestPrompt_NoSourceURLs(t *testing.T) {
	sys := replySystemPrompt(t)
	testdb.Require(t, !strings.Contains(sys, "source_urls"), "system prompt still mentions source_urls")
}

// 最終審查：說出品牌的引用也要同品牌；要求上網查一般食物時同樣先查資料庫，已有同名食品不重複存入。
func TestPrompt_BrandAndGenericDuplicates(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{
		"連鎖店、店家品項與包裝食品另須同品牌（或同店家）才算相符",
		"一般食物上網查之前同樣先用 search_foods 查自己的食品資料庫",
		"例外是自己的食品資料庫已有同名（同品牌）的食品時為 false",
	} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 互不相依的查詢一起送出；本則回覆查過的資料沿用，不重查。
func TestPrompt_ParallelAndReuseRules(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{"互不相依的查詢在同一步一起呼叫", "本則回覆查過的資料", "確認了草稿", "這份資料是系統附加的，不要在回覆中輸出"} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
}

// 食品引用標記的三條規則：指定的食品一律以 food_id 引用且不再查、沒標記的照原規則、缺單位時請使用者補充。
func TestSystemPrompt_MentionRule(t *testing.T) {
	sys := replySystemPrompt(t)
	for _, want := range []string{
		"[文字](food:代號)", "一律以 food_id 引用這個代號", "「引用食品」中的單位", "不要再用 search_foods、search_ingredients、lookup_food_nutrition 查這一項", "也不要詢問是否引用",
		"沒有標記的品名照原本的規則處理，即使名稱與標記的食品相同",
		"沒有使用者說的單位、也無法換算時，在回覆中說明並請使用者補充份量，不改用其他食品或估算",
	} {
		testdb.Require(t, strings.Contains(sys, want), "system prompt lacks %q", want)
	}
	// 規則放在「食品資料庫的引用」段落最前面。
	i, j := strings.Index(sys, "食品資料庫的引用："), strings.Index(sys, "[文字](food:代號)")
	k := strings.Index(sys, "整個品項（例如使用者吃的")
	testdb.Require(t, i >= 0 && i < j && j < k, "順序 %d %d %d", i, j, k)
}
