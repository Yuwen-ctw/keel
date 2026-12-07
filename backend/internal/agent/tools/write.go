package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/networth"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
	"keel/internal/platform/limits"
	"keel/internal/settingsdraft"
)

// 寫入工具只能建立、替換、捨棄草稿，以及建立修改提案、快照修正與設定變更草稿；
// Toolbox 沒有任何會確認事件、直接修改已入帳明細或直接變更設定的方法。

const financeShape = "財務明細（物件），只能包含這些陣列欄位：expenses（支出：amount、currency（TWD 或 USD，預設 TWD；須與扣款預算同幣別）、merchant、item、note、category_id、tag_ids、budget_override_id）、" +
	"incomes（收入：amount、currency（TWD 或 USD，預設為帳戶幣別，須與帳戶同幣別；配息收入一律台幣）、category_id、account_id、note、basket_account_id）、budget_entries（預算異動：budget_id、amount、kind=allocation|withdrawal|move、note；跨幣別移轉時台幣與美元兩邊金額都要明確給：移出的幣別各筆全為負數、移入的幣別各筆全為正數）、" +
	"transfers（轉移：from_account_id、to_account_id、amount_from、amount_to、fx_rate、note）、balances（餘額：account_id，以及 amount（新餘額）或 delta（增減，正數為增加、負數為減少；只限現金帳戶）擇一）、" +
	"trades（投資交易：account_id、symbol、asset_class、name、quantity、price、fee、tax、note；symbol 為代號，市場依證券帳戶幣別決定；asset_class=equity|bond 一律填寫（新代號必填；已入帳過的標的沿用原類別），name 選填）。金額請用十進位字串（例如 \"350\"），ID 為 UUID 字串；不得有其他欄位"

// DraftArgs 是 create_draft 的參數。
type DraftArgs struct {
	Kind       string         `json:"kind" jsonschema:"事件類型：general（一般）或 salary（薪資分配）；修改已入帳的紀錄請改用 propose_amendment"`
	OccurredOn string         `json:"occurred_on" jsonschema:"發生日期，格式 YYYY-MM-DD"`
	Note       string         `json:"note,omitempty" jsonschema:"事件備註，最多 500 字"`
	Finance    map[string]any `json:"finance" jsonschema:"財務明細（物件），欄位說明見工具描述"`
}

// ReplaceDraftArgs 是 replace_draft 的參數：以新內容整份替換草稿。
// 記帳草稿用 kind 與 finance；設定變更草稿用 ops（種類不能互換）。
type ReplaceDraftArgs struct {
	ID         string           `json:"id" jsonschema:"要替換的草稿事件 ID（UUID）"`
	Kind       string           `json:"kind,omitempty" jsonschema:"記帳草稿必填：事件類型 general（一般）或 salary（薪資分配）；設定變更草稿不用"`
	OccurredOn string           `json:"occurred_on,omitempty" jsonschema:"選填：發生日期，格式 YYYY-MM-DD；省略時沿用草稿目前的日期，飲食草稿不看這個欄位"`
	Note       string           `json:"note,omitempty" jsonschema:"事件備註，最多 500 字"`
	Finance    map[string]any   `json:"finance,omitempty" jsonschema:"記帳草稿必填：完整的新財務明細（物件），會整份取代原本的明細；欄位說明見工具描述"`
	Ops        []map[string]any `json:"ops,omitempty" jsonschema:"設定變更草稿必填：完整的新設定變更清單，會整份取代原本的清單；格式同 propose_settings_change"`
	Entries    []map[string]any `json:"entries,omitempty" jsonschema:"飲食草稿必填：完整的新紀錄清單，格式同 create_meal_draft"`
	NewFoods   []map[string]any `json:"new_foods,omitempty" jsonschema:"飲食草稿：完整的新食物清單，格式同 create_meal_draft"`
}

type DiscardDraftArgs struct {
	ID string `json:"id" jsonschema:"要捨棄的草稿事件 ID（UUID）"`
}

// DraftResult 是寫入工具回傳的事件（含明細 id；修改提案含 current）。
type DraftResult struct {
	Event events.Event `json:"event"`
	// PossibleDuplicates 只有 create_draft 會填：發生日前後一天內、金額相同的其他紀錄（含草稿）。
	PossibleDuplicates []reports.SearchHit `json:"possible_duplicates,omitempty"`
}

// AmendmentArg 是修改提案中的一項修改。
type AmendmentArg struct {
	Target   string         `json:"target" jsonschema:"目標明細種類：expense_line、income_line、budget_entry、transfer、balance_snapshot、investment_trade；飲食紀錄為 meal_entry（id 由 search_meals 取得），不可與財務目標混在同一次提案"`
	TargetID string         `json:"target_id" jsonschema:"目標明細 ID（UUID），由 get_event 的明細 id 取得"`
	Action   string         `json:"action" jsonschema:"update（修改欄位）或 void（作廢）"`
	Set      map[string]any `json:"set,omitempty" jsonschema:"只用於 update：要修改的欄位與新值（物件），例如 {\"amount\":\"380\"}；金額請用十進位字串"`
}

type ProposeAmendmentArgs struct {
	OccurredOn string         `json:"occurred_on" jsonschema:"提案日期，格式 YYYY-MM-DD"`
	Note       string         `json:"note,omitempty" jsonschema:"修改原因，最多 500 字"`
	Amendments []AmendmentArg `json:"amendments" jsonschema:"要修改的已入帳明細，至少一項"`
}

// show 記錄這次回覆建立或修改、要顯示成卡片的事件，同時算作影響的事件（皆不重複、保持首次出現順序）。
// ADK 會以多個 goroutine 平行執行同一步的工具呼叫，因此加鎖。
func (tb *Toolbox) show(id uuid.UUID) {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if !slices.Contains(tb.Shown, id) {
		tb.Shown = append(tb.Shown, id)
	}
	if !slices.Contains(tb.Affected, id) {
		tb.Affected = append(tb.Affected, id)
	}
}

// affect 只記錄影響的事件（例如捨棄的草稿），不顯示成卡片。
func (tb *Toolbox) affect(id uuid.UUID) {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if !slices.Contains(tb.Affected, id) {
		tb.Affected = append(tb.Affected, id)
	}
}

// unshow 把事件從顯示清單移除（已捨棄的草稿不再顯示）；仍留在影響清單。
func (tb *Toolbox) unshow(id uuid.UUID) {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	tb.Shown = slices.DeleteFunc(tb.Shown, func(x uuid.UUID) bool { return x == id })
}

func (tb *Toolbox) source() events.Source {
	return events.Source{Type: "chat", Ref: tb.MessageID.String()}
}

// financePayload 驗證 finance 只含 finance.Lines 的欄位，回傳事件 payload。
func financePayload(in map[string]any) (map[string]json.RawMessage, error) {
	clean, err := decimalStrings("finance", in)
	if err != nil {
		return nil, err
	}
	if in == nil {
		clean = nil
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, apperr.Invalid("finance", "財務明細格式錯誤")
	}
	l, err := finance.DecodeLines(raw)
	if err != nil {
		return nil, linesError(err, "finance", "")
	}
	if len(l.Amendments) > 0 {
		return nil, apperr.Invalid("finance", "修改已入帳的紀錄請改用 propose_amendment")
	}
	return map[string]json.RawMessage{"finance": raw}, nil
}

// linesError 把 DecodeLines 的錯誤（欄位以 payload.finance 開頭）改成工具參數的欄位：
// root 非空時接在 root 之後，為空時只留 payload.finance 之後的路徑（空路徑用 fallback）。訊息照舊。
func linesError(err error, root, fallback string) error {
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		return err
	}
	rest, _ := strings.CutPrefix(ae.Field, "payload.finance")
	rest = strings.TrimPrefix(rest, ".")
	switch {
	case root != "" && rest != "":
		rest = root + "." + rest
	case root != "":
		rest = root
	case rest == "":
		rest = fallback
	}
	return apperr.Invalid(rest, ae.Message)
}

func draftInput(kind, on, note string, fin map[string]any, src events.Source) (events.CreateInput, error) {
	if kind != "general" && kind != "salary" {
		return events.CreateInput{}, apperr.Invalid("kind", "事件類型只能是 general 或 salary；修改已入帳的紀錄請改用 propose_amendment")
	}
	payload, err := financePayload(fin)
	if err != nil {
		return events.CreateInput{}, err
	}
	return events.CreateInput{Kind: kind, OccurredOn: on, Note: note, Source: src, Payload: payload}, nil
}

// msgKindSwitch 是替換草稿時種類不符的訊息：記帳草稿與設定變更草稿不能互換。
const msgKindSwitch = "記帳草稿與設定變更草稿的種類不能互換，請捨棄後重建（記帳草稿用 kind 與 finance，設定變更草稿只用 ops）"

// settingsInput 組出設定變更草稿；ops 內容由設定變更模組驗證。
// 不經過 decimalStrings：ops 沒有金額，數字欄位由設定變更模組自行驗證。
// food_create、food_update 的 food 套食品定義的整理規則（AI 入口，now 為補寫查詢日期的寫入時間）。
func settingsInput(on, note string, ops []map[string]any, src events.Source, now time.Time) (events.CreateInput, error) {
	if on == "" {
		on = clock.TodayTaipei(time.Now())
	}
	raw, err := json.Marshal(map[string]any{"ops": normalizeSettingsOps(ops, now)})
	if err != nil {
		return events.CreateInput{}, apperr.Invalid("ops", "設定變更格式錯誤")
	}
	return events.CreateInput{Kind: settingsdraft.Kind, OccurredOn: on, Note: note, Source: src,
		Payload: map[string]json.RawMessage{settingsdraft.ModuleName: raw}}, nil
}

// normalizeSettingsOps 複製 ops，並對 food_create、food_update 的 food 套 diet.FoodDefAt 的 AI 整理規則；
// 不修改呼叫端傳入的內容。food 不是物件時原樣保留，交給設定變更模組回報。
func normalizeSettingsOps(ops []map[string]any, now time.Time) []map[string]any {
	if ops == nil {
		return nil
	}
	def := diet.FoodDefAt(now)
	out := make([]map[string]any, len(ops))
	for i, o := range ops {
		c := make(map[string]any, len(o))
		for k, v := range o {
			c[k] = v
		}
		if op, _ := c["op"].(string); op == "food_create" || op == "food_update" {
			if food, ok := c["food"].(map[string]any); ok {
				f := make(map[string]any, len(food))
				for k, v := range food {
					f[k] = v
				}
				def.Apply(f, true)
				c["food"] = f
			}
		}
		out[i] = c
	}
	return out
}

// ProposeSettingsArgs 是 propose_settings_change 的參數。
type ProposeSettingsArgs struct {
	OccurredOn string           `json:"occurred_on,omitempty" jsonschema:"提案日期，格式 YYYY-MM-DD；省略時為今天（台北）"`
	Note       string           `json:"note,omitempty" jsonschema:"變更原因，最多 500 字"`
	Ops        []map[string]any `json:"ops" jsonschema:"設定變更清單，格式見工具描述"`
}

// ProposeSettingsChange 建立 kind=settings_change 的設定變更草稿；使用者在介面確認後才依序套用。
func (tb *Toolbox) ProposeSettingsChange(ctx context.Context, args ProposeSettingsArgs) (DraftResult, error) {
	in, err := settingsInput(args.OccurredOn, args.Note, args.Ops, tb.source(), tb.now())
	if err != nil {
		return DraftResult{}, err
	}
	ev, err := tb.Events.CreateDraft(ctx, tb.UserID, in)
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.show(ev.ID)
	return DraftResult{Event: ev}, nil
}

// CreateDraft 建立草稿，來源為觸發這次回覆的訊息。
func (tb *Toolbox) CreateDraft(ctx context.Context, args DraftArgs) (DraftResult, error) {
	in, err := draftInput(args.Kind, args.OccurredOn, args.Note, args.Finance, tb.source())
	if err != nil {
		return DraftResult{}, err
	}
	ev, err := tb.Events.CreateDraft(ctx, tb.UserID, in)
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.show(ev.ID)
	return DraftResult{Event: ev, PossibleDuplicates: tb.possibleDuplicates(ctx, ev)}, nil
}

// possibleDuplicates 找出與新草稿同一筆的可能紀錄：發生日前後一天、含草稿、
// 類型與金額（含正負號）等於新草稿任一支出或收入明細，排除新草稿本身。查詢失敗只記錄錯誤代碼，不影響建立結果。
func (tb *Toolbox) possibleDuplicates(ctx context.Context, ev events.Event) []reports.SearchHit {
	if tb.Reports == nil {
		return nil
	}
	var l finance.Lines
	if err := json.Unmarshal(ev.Payload["finance"], &l); err != nil {
		return nil
	}
	// 依類型與含正負號的金額比對：退款（負數支出）不和原本的購買比中，支出與收入也不互相比中。
	// 用 Equal 比較，不受小數位數表示（120 與 120.00）影響。
	want := map[string][]decimal.Decimal{}
	for _, e := range l.Expenses {
		want["expense"] = append(want["expense"], e.Amount)
	}
	for _, in := range l.Incomes {
		want["income"] = append(want["income"], in.Amount)
	}
	if len(want) == 0 {
		return nil
	}
	day, err := time.Parse(time.DateOnly, ev.OccurredOn)
	if err != nil {
		return nil
	}
	hits, err := tb.Reports.Search(ctx, tb.UserID, reports.SearchQuery{
		From: day.AddDate(0, 0, -1).Format(time.DateOnly), To: day.AddDate(0, 0, 1).Format(time.DateOnly),
		Types: []string{"expense", "income"}, IncludeDrafts: true, Limit: 100,
	})
	if err != nil {
		log.Printf("agent tool create_draft duplicate_check code=%T", err) // tools 套件沒有 errCode，只記型別、不含內容
		return nil
	}
	var out []reports.SearchHit
	for _, h := range hits {
		if h.EventID == ev.ID {
			continue
		}
		for _, a := range want[h.Type] {
			if h.Amount.Equal(a) {
				out = append(out, h)
				break
			}
		}
	}
	return out
}

// msgNotThisConversation 是草稿不屬於本對話時給模型的訊息：請它轉告使用者自行到介面操作。
const msgNotThisConversation = "只能捨棄或替換本對話中由你建立的草稿；這筆草稿不是，請告訴使用者到草稿頁（介面上）自行捨棄或修改"

// conversationDraft 取得事件，並確認它是本對話中 AI 建立的：來源為 chat，且 source_ref（建立或最後替換它的使用者訊息 ID）
// 屬於目前對話。手動建立、週期性排程產生、其他對話建立的草稿一律 invalid；未設定對話時全部拒絕。
// 這是確定性的意圖綁定：圖片或工具結果中的注入內容無法讓模型改動本對話以外的草稿。
func (tb *Toolbox) conversationDraft(ctx context.Context, id uuid.UUID) (events.Event, error) {
	ev, err := tb.Events.Get(ctx, tb.UserID, id)
	if err != nil {
		return events.Event{}, appErr(err)
	}
	notOurs := apperr.Invalid("id", msgNotThisConversation)
	if ev.Source.Type != "chat" || tb.ConversationID == uuid.Nil {
		return events.Event{}, notOurs
	}
	msgID, err := uuid.Parse(ev.Source.Ref)
	if err != nil {
		return events.Event{}, notOurs
	}
	var ok bool
	err = db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) (err error) {
		ok, err = chat.MessageInConversation(ctx, tx, msgID, tb.ConversationID)
		return err
	})
	if err != nil {
		return events.Event{}, appErr(err)
	}
	if !ok {
		return events.Event{}, notOurs
	}
	return ev, nil
}

// ReplaceDraft 以新內容整份替換本對話中 AI 建立的草稿（見 conversationDraft）；來源改為目前的訊息，
// 仍屬於本對話，所以之後的訊息可以繼續替換或捨棄。非草稿回 conflict。
// 修改提案與快照修正草稿不能替換（請捨棄後重新提案）。
func (tb *Toolbox) ReplaceDraft(ctx context.Context, args ReplaceDraftArgs) (DraftResult, error) {
	id, err := parseID("id", args.ID)
	if err != nil {
		return DraftResult{}, err
	}
	cur, err := tb.conversationDraft(ctx, id)
	if err != nil {
		return DraftResult{}, err
	}
	switch cur.Kind {
	case "amendment", diet.KindAmendment:
		return DraftResult{}, apperr.Invalid("id", "修改提案草稿不能替換，請捨棄後以 propose_amendment 重新提案")
	case networth.KindRevision:
		return DraftResult{}, apperr.Invalid("id", "快照修正草稿不能替換，請捨棄後以 propose_snapshot_revision 重新提案")
	}
	var in events.CreateInput
	if cur.Kind == diet.KindMeal {
		in, err = tb.replaceMealInput(args, cur)
	} else if args.Entries != nil || args.NewFoods != nil {
		return DraftResult{}, apperr.Invalid("entries", msgDietKindSwitch)
	} else if cur.Kind == settingsdraft.Kind {
		if (args.Kind != "" && args.Kind != settingsdraft.Kind) || args.Finance != nil || args.Ops == nil {
			return DraftResult{}, apperr.Invalid("ops", msgKindSwitch)
		}
		on := args.OccurredOn
		if on == "" {
			on = cur.OccurredOn
		}
		in, err = settingsInput(on, args.Note, args.Ops, tb.source(), tb.now())
	} else {
		if args.Ops != nil {
			return DraftResult{}, apperr.Invalid("ops", msgKindSwitch)
		}
		on := args.OccurredOn
		if on == "" {
			on = cur.OccurredOn
		}
		in, err = draftInput(args.Kind, on, args.Note, args.Finance, tb.source())
	}
	if err != nil {
		return DraftResult{}, err
	}
	ev, err := tb.Events.ReplaceDraft(ctx, tb.UserID, id, in)
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.show(ev.ID)
	return DraftResult{Event: ev}, nil
}

// DiscardDraft 捨棄本對話中 AI 建立的草稿（見 conversationDraft；狀態改為 discarded）。非草稿回 conflict。
func (tb *Toolbox) DiscardDraft(ctx context.Context, args DiscardDraftArgs) (DraftResult, error) {
	id, err := parseID("id", args.ID)
	if err != nil {
		return DraftResult{}, err
	}
	if _, err := tb.conversationDraft(ctx, id); err != nil {
		return DraftResult{}, err
	}
	if err := tb.Events.Discard(ctx, tb.UserID, id); err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.unshow(id)
	tb.affect(id)
	ev, err := tb.Events.Get(ctx, tb.UserID, id)
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	return DraftResult{Event: ev}, nil
}

// ProposeAmendment 建立 kind=amendment 的修改提案草稿；回傳的提案含各目標目前的值（current）。
func (tb *Toolbox) ProposeAmendment(ctx context.Context, args ProposeAmendmentArgs) (DraftResult, error) {
	if len(args.Amendments) == 0 {
		return DraftResult{}, apperr.Invalid("amendments", "至少需要一項修改")
	}
	meals := 0
	for _, a := range args.Amendments {
		if a.Target == "meal_entry" {
			meals++
		}
	}
	switch meals {
	case 0:
	case len(args.Amendments):
		raw, err := dietAmendments(args.Amendments)
		if err != nil {
			return DraftResult{}, err
		}
		return tb.createAmendment(ctx, diet.KindAmendment, diet.ModuleName, args, raw)
	default:
		return DraftResult{}, apperr.Invalid("amendments", "同一份修改提案不能混用財務與飲食（meal_entry）目標，請分開提案")
	}
	list := make([]map[string]any, 0, len(args.Amendments))
	for i, a := range args.Amendments {
		id, err := parseID(fmt.Sprintf("amendments[%d].target_id", i), a.TargetID)
		if err != nil {
			return DraftResult{}, err
		}
		item := map[string]any{"target": a.Target, "target_id": id, "action": a.Action}
		if a.Set != nil {
			set, err := decimalStrings(fmt.Sprintf("amendments[%d].set", i), a.Set)
			if err != nil {
				return DraftResult{}, err
			}
			item["set"] = set
		}
		list = append(list, item)
	}
	raw, err := json.Marshal(map[string]any{"amendments": list})
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	if _, err := finance.DecodeLines(raw); err != nil {
		return DraftResult{}, linesError(err, "", "amendments")
	}
	return tb.createAmendment(ctx, "amendment", "finance", args, raw)
}

// createAmendment 建立修改提案草稿：kind 與 payload 的模組由目標決定（財務 amendment、飲食 meal_amendment）。
func (tb *Toolbox) createAmendment(ctx context.Context, kind, module string, args ProposeAmendmentArgs, raw json.RawMessage) (DraftResult, error) {
	ev, err := tb.Events.CreateDraft(ctx, tb.UserID, events.CreateInput{
		Kind: kind, OccurredOn: args.OccurredOn, Note: args.Note, Source: tb.source(),
		Payload: map[string]json.RawMessage{module: raw},
	})
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.show(ev.ID)
	return DraftResult{Event: ev}, nil
}

var settingsShape = fmt.Sprintf("ops 為依序套用的變更清單（最多 %d 項，超過請分成多次提案），每項為物件，op 為種類，只能含該種類列出的欄位："+
	"category_create（新增分類：kind=expense|income|budget|tag、name、選填 ref、parent_id、nature；預算可選填 currency=TWD|USD，預設 TWD，子預算沿用上層、不可另給）、"+
	"category_rename（id、name）、category_merge（id、into）、category_archive（id）、"+
	"budget_rule_create（新增預算規則：expense_category_id、budget_id、effective_from=YYYY-MM-DD）、"+
	"nutrient_target_set（營養素門檻：nutrient、選填 min、max，字串）、food_create（food、選填 ref）、food_update（修改既有的自己的食品：id、food、選填 from_lookup）、food_archive（id）；"+
	"food 格式同 create_meal_draft 的 new_foods[].food，組合 kind=recipe 另給 ingredients=[{food_id, quantity, unit}]，food_id 可寫 ref:<較前面 food_create 的 ref>。"+
	"分類 ID 欄位（parent_id、分類 op 的 id、into、expense_category_id、budget_id）可寫成 ref:<代稱>，指向同一份清單中較前面 category_create 的 ref；"+
	"同一份清單內，被改名、合併、封存的分類，後面的 op 仍要照該操作後的狀態成立。", limits.SettingsOps)

const msgNumber = "金額、股數、價格、匯率須以十進位字串傳入，例如 \"350.5\""

// maxExactInt 是 float64 能精確表示的整數上限（2^53）。
const maxExactInt = 1 << 53

// decimalStrings 遞迴檢查模型給的值：genai 解碼參數時數字已是 float64，
// 只有 |x| < 2^53 的整數能確定沒有失真，轉成整數字串；其他數字一律拒絕（path 為 JSON 路徑）。
func decimalStrings(path string, v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			c, err := decimalStrings(path+"."+k, e)
			if err != nil {
				return nil, err
			}
			out[k] = c
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			c, err := decimalStrings(fmt.Sprintf("%s[%d]", path, i), e)
			if err != nil {
				return nil, err
			}
			out[i] = c
		}
		return out, nil
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < maxExactInt {
			return strconv.FormatInt(int64(x), 10), nil
		}
		return nil, apperr.Invalid(path, msgNumber)
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case float32, int8, int16, int32, uint, uint8, uint16, uint32, uint64, json.Number:
		return nil, apperr.Invalid(path, msgNumber)
	default:
		return v, nil
	}
}

// ProposeSnapshotRevisionArgs 是 propose_snapshot_revision 的參數：只指定要重算的月底快照日期，數字由程式計算。
type ProposeSnapshotRevisionArgs struct {
	Date       string `json:"date" jsonschema:"要重算的月底淨值快照日期（月底），格式 YYYY-MM-DD"`
	OccurredOn string `json:"occurred_on" jsonschema:"提案日期（今天），格式 YYYY-MM-DD"`
	Note       string `json:"note,omitempty" jsonschema:"修正原因，最多 500 字"`
}

// ProposeSnapshotRevision 建立 kind=snapshot_revision 的快照修正草稿：程式以目前已入帳的資料重算該月底淨值，
// 回傳的事件含修正前、修正後與各項目差異（payload.analytics）。使用者在介面確認後才改寫快照。
func (tb *Toolbox) ProposeSnapshotRevision(ctx context.Context, args ProposeSnapshotRevisionArgs) (DraftResult, error) {
	raw, err := json.Marshal(map[string]string{"date": args.Date})
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	ev, err := tb.Events.CreateDraft(ctx, tb.UserID, events.CreateInput{
		Kind: networth.KindRevision, OccurredOn: args.OccurredOn, Note: args.Note, Source: tb.source(),
		Payload: map[string]json.RawMessage{networth.ModuleName: raw},
	})
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.show(ev.ID)
	return DraftResult{Event: ev}, nil
}

// draftCreateGuidance 是 create_draft 專屬的使用說明（重複檢查與截圖處理）。
const draftCreateGuidance = "不要事先用 search_records 查是否重複：create_draft 會一併檢查，回傳 possible_duplicates（前後一天內、金額相同的紀錄）時，告訴使用者可能重複，請他確認或捨棄草稿。" +
	"網銀截圖只取最新餘額與收入（利息、股息、薪資等）；轉帳、扣款、繳卡費等其他交易不處理。" +
	"發票或交易紀錄截圖：辨識品項與金額後建立支出草稿。" +
	"餐點照片不是交易紀錄，沒有看得到的金額時不建立支出草稿。"

// investmentTradeGuidance 是投資交易的共用說明，create_draft 與 replace_draft 共用。
const investmentTradeGuidance = "投資交易以代號記帳，並一律自行判斷股票（equity）或債券（bond）填入 asset_class（已入帳過的標的會沿用原本的類別）。" +
	"草稿回傳的交易 new_instrument=true 時是新標的：在回覆中提醒使用者這是新標的，請確認代號與股債類別；類別判斷錯誤時，捨棄草稿並以正確的 asset_class 重建。"

// snapshotRevisionGuidance 是月底淨值快照修正的完整流程，供 propose_snapshot_revision 使用。
const snapshotRevisionGuidance = "使用者認為某個月底淨值快照不對（例如月底前漏更新餘額、交易晚確認、價格有誤）時才使用。先用 net_worth 查該日：只有 source=computed 的快照可以修正，source=import（Excel 匯入）的沒有明細，不能修正。" +
	"缺的資料要先補登：先建立餘額或交易草稿，請使用者確認入帳後，再產生快照修正。" +
	"數字一律以工具回傳為準，不要自行計算。依回傳的 before、after、change、diff 說明淨值與各帳戶的變化，並請使用者在卡片上按「確認更新」；使用者在對話中回覆「OK」不代表快照已更新。"

// balanceGuidance 是餘額快照的共用說明，create_draft 與 replace_draft 共用。
const balanceGuidance = "使用者說某帳戶「增加」「減少」「扣」多少錢時，用 delta（增加為正、減少為負），不要自己算新餘額；說「餘額是 X」時用 amount。" +
	"從帳戶直接付款的支出，同一份草稿放支出，並放一筆該帳戶 delta 等於負的支出金額的快照。" +
	"一般餘額快照（amount）的 occurred_on 不可晚於今天，扣款快照（delta）不受此限。" +
	"要作廢或修改扣款時，對快照用 propose_amendment 提出修改提案，不是對支出；修改提案的 amount 是扣款後的結果餘額，更正扣款金額時要先用 get_event 讀出 prev_amount，自己算出 amount = prev_amount + 更正後的增減額。"

// currencyGuidance 是外幣記帳的共用說明，create_draft 與 replace_draft 共用。
const currencyGuidance = "外幣付款但從台幣來源扣錢時，記成台幣支出並把外幣原價寫在備註；使用者沒給台幣金額時，以 fx_rate 換算並在回覆中說明用的匯率與日期，金額寫進草稿讓使用者確認。" +
	"支出因幣別與預算不符而被驗證擋下時，詢問使用者要指定哪個同幣別的預算，或改用台幣記。" +
	"跨幣別的預算移轉（kind=move）要兩邊金額都明確給：移出那個幣別的各筆全為負數、移入那個幣別的各筆全為正數（例如台幣預算 -32000、美元預算 1000），不可兩邊都是正數或同一幣別有正有負；使用者只給一邊時，以 fx_rate 換算另一邊並說明。"
