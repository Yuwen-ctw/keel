package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strconv"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/limits"
)

const dateHint = "日期格式一律為 YYYY-MM-DD。"

// builder 依序把 Toolbox 方法包成 ADK function tool，遇到第一個錯誤就停止。
type builder struct {
	tb    *Toolbox
	tools []tool.Tool
	err   error
}

// add 以 functiontool.New 包裝一個方法：參數的 JSON Schema 由 A 推導（欄位說明來自 jsonschema tag）。
// 模型看到與送出的記錄 ID 都是代號：呼叫 fn 前以 ResolveArgs 把參數中的代號換回 UUID，
// 呼叫後把結果中的 UUID 換成代號，模型與查詢紀錄（tool_context）都只看到代號；Toolbox 方法本身照舊收送 UUID。
// 結果型別含 uuid、decimal 等自訂 JSON 編碼的欄位，推導出的 schema 與實際輸出不符，
// 因此輸出 schema 只限定為 object，模型看到的是 encoding/json 的實際輸出。
// 錯誤經 forModel 把欄位名稱放進訊息，因為 ADK 只把 err.Error() 交給模型。
func add[A, R any](b *builder, name, desc string, fn func(context.Context, A) (R, error), opts ...func(*functiontool.Config) error) {
	if b.err != nil {
		return
	}
	checkRefTags(reflect.TypeFor[A]())
	cfg := functiontool.Config{Name: name, Description: desc}
	for _, opt := range opts {
		if err := opt(&cfg); err != nil {
			b.err = fmt.Errorf("build tool %s: %w", name, err)
			return
		}
	}
	if err := json.Unmarshal([]byte(`{"type":"object"}`), &cfg.OutputSchema); err != nil {
		b.err = err
		return
	}
	tb := b.tb
	t, err := functiontool.New(cfg, func(ctx agent.Context, args A) (any, error) {
		start := time.Now()
		// 查詢紀錄存模型送出的參數（代號），在解析前複製；解析會就地改寫參數中的 map。
		var sent A
		if queryTools[name] {
			sent = copyArgs(args)
		}
		var out any
		err := tb.ResolveArgs(ctx, &args)
		if err == nil {
			var r R
			if r, err = fn(ctx, args); err == nil {
				if out, err = tb.encodeOutput(ctx, r); err != nil && writeTools[name] {
					err = writeDoneErr(tb, name, err)
				}
			}
		}
		tb.logCall(name, err, time.Since(start))
		if err == nil && queryTools[name] {
			tb.recordQuery(name, sent, out)
		}
		return out, tb.limitRepeats(name, tb.maskUUIDs(name, forModel(err)))
	})
	if err != nil {
		b.err = fmt.Errorf("build tool %s: %w", name, err)
		return
	}
	b.tools = append(b.tools, t)
}

// copyArgs 以 JSON 來回複製參數（參數來自模型的 JSON，來回不失真），之後改寫原參數不影響複本。
func copyArgs[A any](args A) A {
	var out A
	if b, err := json.Marshal(args); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// withFieldDescription 以推導出的 schema 為基礎改寫某個參數欄位的說明，
// 讓說明文字中的數字可以由 limits 常數產生（struct tag 只能是字面值）。
func withFieldDescription[A any](field, description string) func(*functiontool.Config) error {
	return func(cfg *functiontool.Config) error {
		schema, err := jsonschema.For[A](nil)
		if err != nil {
			return err
		}
		prop, ok := schema.Properties[field]
		if !ok {
			return fmt.Errorf("schema 沒有欄位 %s", field)
		}
		prop.Description = description
		cfg.InputSchema = schema
		return nil
	}
}

// logCall 記錄一次工具呼叫：只記對話 ID、工具名稱、錯誤代碼與耗時；
// 非預期錯誤（internal）另記原始錯誤的型別與 PostgreSQL SQLSTATE。不記參數、結果或錯誤訊息。
func (tb *Toolbox) logCall(name string, err error, d time.Duration) {
	code, detail := "ok", ""
	if err != nil {
		code = "internal"
		cause := err
		if ae, ok := errors.AsType[*apperr.Error](err); ok {
			code, cause = ae.Code, ae.Cause
		}
		if cause != nil {
			detail = fmt.Sprintf(" error_type=%T", cause)
			if pg, ok := errors.AsType[*pgconn.PgError](cause); ok {
				detail += " sqlstate=" + pg.Code
			}
		}
	}
	log.Printf("agent tool conversation=%s tool=%s code=%s duration=%s%s", tb.ConversationID, name, code, d.Round(time.Millisecond), detail)
}

// forModel 讓錯誤訊息帶上欄位名稱（apperr.Error.Error() 不含 Field），模型才能修正參數；
// 非 apperr 的錯誤一律轉成 internal。
func forModel(err error) error {
	if err == nil {
		return nil
	}
	ae, ok := errors.AsType[*apperr.Error](err)
	if !ok {
		return appErr(err)
	}
	if ae.Field == "" {
		return ae
	}
	return &apperr.Error{Code: ae.Code, Message: "欄位 " + ae.Field + "：" + ae.Message, Field: ae.Field}
}

// ADKTools 把查詢與寫入工具包成 ADK function tool；工具描述為繁體中文。
// 寫入工具只能產生草稿與提案，沒有任何確認入帳或直接儲存的工具。
func (tb *Toolbox) ADKTools() ([]tool.Tool, error) {
	if tb.Refs == nil {
		return nil, errors.New("tools: 未設定代號登錄（Toolbox.Refs）")
	}
	b := &builder{tb: tb}
	add(b, "list_categories", "列出分類（支出、收入、預算、標籤），含上層分類 parent_id、狀態 status 與合併目標 merged_into。記帳前用來找分類 ID。", tb.ListCategories)
	add(b, "list_accounts", "列出帳戶（現金、證券、估值資產、貸款、信用卡），含幣別與狀態。", tb.ListAccounts)
	add(b, "list_instruments", "列出曾經記過的投資標的（代號、市場、幣別、股債類別、名稱）。", tb.ListInstruments)
	add(b, "list_budget_rules", "列出預算規則：哪個支出分類自哪天起從哪個預算扣款。", tb.ListBudgetRules)
	add(b, "list_events", "依建立時間由新到舊列出事件摘要（不含明細），可依狀態與類型篩選。", tb.ListEvents)
	add(b, "get_event", "取得單一事件與全部明細；明細的 id 為唯讀，可作為修改提案的目標。批次修改草稿不列明細，只回 batch（changes、change_labels、total、selected 與不能套用的列 unavailable）。", tb.GetEvent)
	add(b, "search_records", "依日期區間、金額範圍、關鍵字（店家、品項、備註）與類型搜尋既有的支出、收入與轉帳明細，結果依日期由新到舊。用來查詢既有紀錄（記帳時的重複檢查由 create_draft 負責）。"+
		"rows 最多 limit 筆，每列依 columns 的順序；line_id 可作為修改提案的 target_id，event_id 可給 get_event；totals 是所有符合條件明細的筆數與原幣金額合計（依類型、狀態、幣別分組，不受 limit 影響），truncated 為 true 表示 rows 沒有列出全部。"+
		"回答筆數或總額時一律以 totals 為準，不要自己加總 rows，也不要為了補齊而分段重查。"+dateHint, tb.SearchRecords,
		withFieldDescription[SearchRecordsArgs]("limit", fmt.Sprintf("最多幾筆，預設 20、上限 %d，超過請縮小日期區間或關鍵字條件", limits.SearchRecords)))
	add(b, "pivot", "樞紐分析：依年、月、日（day）、分類、子分類、預算等維度彙總期間內已入帳的支出（退款為負數，外幣以當天匯率換算台幣）；可用 keyword 只計入店家、品項或備註符合的明細，例如依月份統計某個品項的花費；同期間的草稿另列於 excluded，不計入數字。結果超過 500 格時回 invalid，請縮小期間或減少維度後重查。"+dateHint, tb.Pivot)
	add(b, "budget_balances", "截止日當天各預算的餘額：每個預算的 currency 為其幣別，餘額與期間撥入、支出（period_in、period_out，期間為截止日所在月）都以該幣別計，依幣別分列、不跨幣別相加，也不做換算（需要台幣等值時另以 fx_rate 換算並說明匯率）；截止日以前的草稿另列於 excluded，筆數為 draft_count，金額影響依幣別分列於 draft_amounts（[{currency, amount}]），不計入餘額。"+dateHint, tb.BudgetBalances)
	add(b, "account_balances", "每個啟用中帳戶（不含證券帳戶）的最新已入帳餘額與最後更新日期。", tb.AccountBalances)
	add(b, "investments_summary", "截止日當天的投資總覽：各證券帳戶籃子的持股、市值、流入流出、報酬率與 XIRR，以及台幣合計與股債比；缺價格或匯率時標記 incomplete。"+dateHint, tb.InvestmentsSummary)
	add(b, "net_worth", "截止日當天的淨值（台幣）：那天有月底快照時回傳快照（source=import 或 computed，含組成項目）；否則在淨值資料起點之後即時計算（source=live，含資產負債明細）；起點以前沒有資料（available=false）。缺價格或匯率時標記 incomplete。"+dateHint, tb.NetWorth)
	add(b, "net_worth_change", "期間淨值變化（台幣）；兩端都是即時計算時拆成投資市值變動與其餘變化（split=true），任一端是快照時只給總變化。某一端沒有資料時（start_available 或 end_available 為 false）不提供 start、end 與 change，不可當成 0 回答；淨值資料起點以前只有月底快照，年初請用前一年 12-31、月初請用上個月月底。"+dateHint, tb.NetWorthChange)
	add(b, "fx_rate", "查詢外幣對台幣的匯率：回傳 as_of 當天或之前最近一筆（含該筆的日期與來源），as_of 省略為今天；currency 目前只支援 USD（不可為 TWD）；沒有匯率資料時回傳找不到。換算外幣金額時用它，並向使用者說明用的匯率與日期。"+dateHint, tb.FxRate)
	add(b, "create_draft", "建立記帳草稿（不會入帳，使用者在介面確認後才入帳）。finance 為"+financeShape+"。回傳的事件含各明細 id。"+draftCreateGuidance+currencyGuidance+balanceGuidance+investmentTradeGuidance+dateHint, tb.CreateDraft)
	add(b, "replace_draft", "以新內容整份替換一筆本對話中由你建立的草稿；手動建立、週期性排程產生、其他對話建立的草稿會被拒絕，請使用者到介面上自行修改。"+
		"替換記帳、飲食、設定變更草稿前，先用 get_event 讀出目前內容，只改需要改的部分，未變動的項目照原樣帶入（批次修改草稿不在此限，見 (4)）。修改提案與快照修正草稿不能替換；已入帳的紀錄請用 propose_amendment。"+
		"記帳、飲食、設定變更、批次修改四種草稿不能互換，要換種類請捨棄後重建。"+
		"(1) 飲食草稿：只帶 entries、new_foods（可加 note），格式如下：\n"+mealShape+"\n不要帶 kind、finance、ops、occurred_on。"+
		"get_event 讀出的 id、food_name、owner、引用食品換算出的營養、拆解紀錄的加總營養與 source=breakdown 可以原樣帶回；拆解紀錄要直接改營養時給 nutrients 並把 components 設為 []。"+
		"(2) 記帳草稿：帶 kind 與 finance，finance 格式如下：\n"+financeShape+"\noccurred_on 省略時沿用原本的日期。"+currencyGuidance+balanceGuidance+investmentTradeGuidance+
		"(3) 設定變更草稿：只帶 ops（整份取代），格式如下：\n"+settingsShape+"\n"+
		"(4) 批次修改草稿：不需先 get_event，直接以新的 list、selection（必要時先用 find_batch_candidates 重新查詢）替換；只帶 list、selection、mode、changes（可加 occurred_on、note），替換會覆蓋使用者在卡片上調整過的勾選。"+batchSelectionGuidance+"\n"+batchShape+"\n"+dateHint, tb.ReplaceDraft)
	add(b, "discard_draft", "捨棄一筆本對話中由你建立的草稿；其他草稿（手動建立、週期性排程產生、其他對話建立）會被拒絕，請使用者到介面上自行捨棄。", tb.DiscardDraft)
	add(b, "propose_amendment", "針對已入帳的明細建立修改提案草稿（修改白名單內的欄位或作廢），使用者確認後才生效。單一提案最多 "+strconv.Itoa(limits.EventLines)+" 項，超過請分成多份提案；要把多筆已入帳支出改成同一個消費類型、或加上／移除同一個標籤，改用 find_batch_candidates + propose_batch_edit。回傳的提案含各目標目前的值 current。"+amendmentShape+"\nbudget_entry 的 budget_id 只能改到同幣別的預算；要改到不同幣別請作廢後重新記錄。balance_snapshot（含扣款快照）只能改 amount 或作廢；快照的 amount 是扣款後的結果餘額，使用者更正扣款金額時，先用 get_event 讀出該快照的 prev_amount，把 amount 設為 prev_amount 加上更正後的增減額，並在回覆中說明原本 → 改為。meal_entry 可改 "+mealAmendFields+"；其中 components 每項欄位如下：\n"+componentShape+"\nset.components 整份取代明細，保留的項目帶 current 中的 id（food_id、quantity、unit 沒變時沿用原本的營養）；有明細的紀錄改為直接營養時，nutrients 要與 components: [] 一起給；只改 quantity 不給 components 時，明細的用量與營養依份數等比例縮放。meal_entry 的 set.food_id 換成另一個食品（id 由 search_foods 取得）時，營養依新食品與 set 後的份量、單位重算，不可同時給 nutrients；有明細的紀錄要同時給 components: []；set.food_id 為 null 表示取消引用，營養保留。"+dateHint, tb.ProposeAmendment)
	add(b, "find_batch_candidates", "查詢批次修改的候選明細：依條件列出已入帳且未作廢的支出（草稿中的明細不列），依發生日由新到舊、同日依明細 ID 排序，建立一份清單（代號 L…）並回傳第 1 頁。"+
		fmt.Sprintf("每頁 %d 列，rows 每列依 columns 的順序，ref 為清單成員代號（同一份清單內連續，可寫成範圍 x101-x140），category 為「上層/子分類」；total 為總筆數、pages 為總頁數，", limits.ListPageRows)+
		"提案前必須以 list 加 page 讀完每一頁（不重新查詢；帶 list 時不能同時給篩選條件）。條件皆選填、至少一項：category_ids 預設只比對指定的分類本身，include_children=true 才包含子分類；tag_ids 任一符合即列出；起訖日期不受 366 天限制。"+
		fmt.Sprintf("符合超過 %s 筆時回 invalid 並帶出筆數，請縮小條件；0 筆時只回 total=0，不建立清單。", limits.Format(limits.ListMembers))+dateHint, tb.FindBatchCandidates)
	add(b, "propose_batch_edit", "建立批次修改草稿：一份清單中選取的已入帳支出套用同一組變更（改消費類型、加上或移除標籤），使用者在卡片逐列檢查、調整勾選後確認才套用。"+
		batchSelectionGuidance+"\n"+batchShape+"\n"+dateHint, tb.ProposeBatchEdit)
	add(b, "propose_settings_change", "建立設定變更草稿（分類、預算規則、營養素門檻、食品資料庫），草稿由使用者在介面確認後才依序套用，不會直接生效；只在使用者要求調整這些設定或建立組合時使用。"+settingsShape+" 回傳的事件含各 op 與名稱對照；格式錯誤時錯誤訊息會指出 ops[i] 的欄位。"+dateHint, tb.ProposeSettingsChange)
	add(b, "propose_snapshot_revision", "建立月底淨值快照修正草稿：只指定日期，程式以目前已入帳的資料重算該月底淨值，回傳修正前（before）、修正後（after）、淨值差額（change）與各項目差異（diff），不會改寫快照；由使用者在介面按「確認更新」才改寫。只有排程計算的快照（source=computed）可以修正；重算結果相同或缺價格、匯率時回傳錯誤。"+snapshotRevisionGuidance+dateHint, tb.ProposeSnapshotRevision)
	add(b, "note_images", "記錄這則訊息中圖片的文字描述（客觀列出品項、估計份量、參照物與容器的估計尺寸、看得到的文字與價格；看不到價格時寫明「沒有看得到的價格」，每張最多 1000 字）。使用者附圖時，第一步就與其他工具同一步呼叫；每張圖片只能記錄一次。", tb.NoteImages)
	add(b, "view_images", "重看本對話中先前傳送的圖片（1～4 個附件 ID，見歷史中的「圖片 <id>」）；呼叫後下一步會附上圖片。只在使用者要求重新判斷、重看，或描述不足以回答時使用。", tb.ViewImages)
	// 飲食工具
	add(b, "search_foods", "依名稱或品牌搜尋食品資料庫，回傳每基準量的營養、換算單位 units 與組合的食材。比對方式：名稱或品牌包含關鍵字，或關鍵字包含名稱（查「清燉牛肉麵」會找到「牛肉麵」），名稱完全相同者優先、其次名稱長度與關鍵字接近者。使用者明確要引用、要判斷泛稱是否有相符食品，以及連鎖店、品牌或包裝食品取得營養前先查時使用；用完整說法查不到時，以核心品項（去掉口味、做法等修飾）重查一次。", tb.SearchFoods)
	add(b, "search_ingredients", "查食材的營養：拆解料理後的食材一次查，最多 15 個；同時查你的食品（owner=me，最多 3 筆，用量以其 base_unit 或 units 的單位）與衛福部食品（owner=tfda，每 100 g，最多 5 筆，平均值優先）。以 food_id 加用量放進紀錄的 components。", tb.SearchIngredients)
	add(b, "lookup_food_nutrition", "上網查連鎖店、品牌或包裝食品公布的營養（kind=packaged 包裝食品、kind=dish 店家品項）；一般料理（牛肉麵、肉醬麵、炒飯等）不要用本工具，一律拆成食材放進 components 並用 search_ingredients 查；只有使用者在這則訊息明確要求上網查（上網查、網路搜尋、查網路），或明確表示不要用衛福部資料時，一般食物才用 kind=generic 查。同一則訊息的多個品項一次查（最多 8 個）。results 與 items 同序；found=true 的 food 可放進 new_foods（save 依系統指示的存入規則），紀錄以 food_ref 加份量、單位引用。found=false 的品項改以推估並標示 source=estimate；kind=generic 查不到時，告訴使用者網路上查不到可信的資料，並提議改用衛福部資料或估算，不要說成食品資料庫沒有。", tb.LookupFoodNutrition)
	add(b, "create_meal_draft", "建立飲食草稿（不會入帳，使用者確認後才入帳）。"+mealShape, tb.CreateMealDraft)
	add(b, "search_meals", "依日期區間與關鍵字列出已入帳的飲食紀錄（含各筆營養與 id，id 可作為 meal_entry 修改目標）。"+dateHint, tb.SearchMeals)
	add(b, "nutrition_summary", "期間的營養彙總（只計已入帳）：day 為每日合計，week、month 為日平均；含記錄天數與門檻超標、未達天數。熱量與營養統計一律用它。"+dateHint, tb.NutritionSummary)
	if b.err != nil {
		return nil, b.err
	}
	return b.tools, nil
}

// maxSameError 是同一個工具在同一次回覆中回傳同樣錯誤訊息的次數上限；第 3 次起改回停止重試的指示。
const maxSameError = 3

// limitRepeats 計算同一工具的同一則錯誤訊息在本次回覆出現的次數（Toolbox 每次回覆各一個），
// 第 maxSameError 次起回傳要求停止重試的錯誤，避免模型一再送出同樣的參數直到耗盡呼叫上限。
// 工具可能平行執行，計數受 mu 保護。
func (tb *Toolbox) limitRepeats(name string, err error) error {
	if err == nil {
		return nil
	}
	key := name + "\x00" + err.Error()
	tb.mu.Lock()
	if tb.errRepeats == nil {
		tb.errRepeats = map[string]int{}
	}
	tb.errRepeats[key]++
	n := tb.errRepeats[key]
	tb.mu.Unlock()
	if n < maxSameError {
		return err
	}
	return &apperr.Error{Code: "invalid", Message: fmt.Sprintf("同樣的錯誤已出現 %d 次（%s），請停止重試，向使用者說明無法完成的原因", n, err.Error())}
}

// msgWriteDone 是寫入已完成、但結果換成代號時失敗的固定訊息：讓模型不要重試，避免重複建立。
const msgWriteDone = "這個操作已完成，但結果無法顯示；請勿重試。"

// writeTools 是會寫入資料的工具：輸出編碼失敗時改回 msgWriteDone；其餘工具（查詢）照常回錯誤，重試無害。
var writeTools = map[string]bool{
	"create_draft": true, "replace_draft": true, "discard_draft": true, "propose_amendment": true,
	"propose_settings_change": true, "propose_snapshot_revision": true, "create_meal_draft": true,
	"note_images": true, "view_images": true, "propose_batch_edit": true,
}

// writeDoneErr 在寫入工具已成功、只有輸出編碼失敗時改回固定訊息，原始錯誤只記在日誌與 Cause。
func writeDoneErr(tb *Toolbox, name string, err error) error {
	log.Printf("agent tool conversation=%s tool=%s encode_output_failed error_type=%T", tb.ConversationID, name, err)
	return &apperr.Error{Code: "internal", Message: msgWriteDone, Cause: err}
}
