package finance

import "keel/internal/platform/inputdef"

var currencyEnum = []string{"TWD", "USD"}

// LineDefs 是財務明細各陣列元素的輸入格式定義，鍵與 Lines 的 JSON 欄位同名：
// expenses、incomes、budget_entries、transfers、balances、trades、amendments。
// 用於 AI 工具說明與欄位比對；唯讀欄位（讀回時才有、輸入時忽略）標為 ReadOnly，不列在說明中。
// 所有 ID 欄位都宣告代號種類（Ref）。
var LineDefs = map[string]*inputdef.Def{
	"expenses": {
		Name: "expense", Desc: "支出",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
			{Name: "amount", Kind: inputdef.KindDecimal},
			{Name: "currency", Kind: inputdef.KindString, Enum: currencyEnum, Desc: "預設 TWD；須與扣款預算同幣別"},
			{Name: "merchant", Kind: inputdef.KindString},
			{Name: "item", Kind: inputdef.KindString},
			{Name: "note", Kind: inputdef.KindString},
			{Name: "category_id", Kind: inputdef.KindString, Ref: "c"},
			{Name: "tag_ids", Kind: inputdef.KindArray, Ref: "c"},
			{Name: "budget_override_id", Kind: inputdef.KindString, Ref: "c"},
		},
	},
	"incomes": {
		Name: "income", Desc: "收入",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
			{Name: "amount", Kind: inputdef.KindDecimal},
			{Name: "currency", Kind: inputdef.KindString, Enum: currencyEnum, Desc: "預設為帳戶幣別，須與帳戶同幣別；配息收入一律台幣"},
			{Name: "category_id", Kind: inputdef.KindString, Ref: "c"},
			{Name: "account_id", Kind: inputdef.KindString, Ref: "a"},
			{Name: "note", Kind: inputdef.KindString},
			{Name: "basket_account_id", Kind: inputdef.KindString, Ref: "a"},
		},
	},
	"budget_entries": {
		Name: "budget_entry", Desc: "預算異動",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
			{Name: "budget_id", Kind: inputdef.KindString, Ref: "c"},
			{Name: "amount", Kind: inputdef.KindDecimal},
			{Name: "kind", Kind: inputdef.KindString, Enum: []string{"allocation", "withdrawal", "move"},
				Desc: "跨幣別移轉時台幣與美元兩邊金額都要明確給：移出的幣別各筆全為負數、移入的幣別各筆全為正數"},
			{Name: "note", Kind: inputdef.KindString},
			{Name: "currency", Kind: inputdef.KindString, ReadOnly: true},
		},
	},
	"transfers": {
		Name: "transfer", Desc: "轉移",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
			{Name: "from_account_id", Kind: inputdef.KindString, Ref: "a"},
			{Name: "to_account_id", Kind: inputdef.KindString, Ref: "a"},
			{Name: "amount_from", Kind: inputdef.KindDecimal},
			{Name: "amount_to", Kind: inputdef.KindDecimal},
			{Name: "fx_rate", Kind: inputdef.KindDecimal},
			{Name: "note", Kind: inputdef.KindString},
		},
	},
	"balances": {
		Name: "balance", Desc: "餘額",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
			{Name: "account_id", Kind: inputdef.KindString, Ref: "a"},
			{Name: "amount", Kind: inputdef.KindDecimal, Desc: "新餘額；與 delta 擇一"},
			{Name: "delta", Kind: inputdef.KindDecimal, Desc: "增減，正數為增加、負數為減少；只限現金帳戶；與 amount 擇一"},
			{Name: "balance_on", Kind: inputdef.KindDate, ReadOnly: true},
			{Name: "prev_amount", Kind: inputdef.KindDecimal, ReadOnly: true},
			{Name: "before", Kind: inputdef.KindDecimal, ReadOnly: true},
		},
	},
	"trades": {
		Name: "trade", Desc: "投資交易",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
			{Name: "account_id", Kind: inputdef.KindString, Ref: "a"},
			{Name: "instrument_id", Kind: inputdef.KindString, Ref: "i", ReadOnly: true},
			{Name: "symbol", Kind: inputdef.KindString, Desc: "代號，市場依證券帳戶幣別決定"},
			{Name: "asset_class", Kind: inputdef.KindString, Enum: []string{"equity", "bond"},
				Desc: "一律填寫（新代號必填；已入帳過的標的沿用原類別）"},
			{Name: "name", Kind: inputdef.KindString, Desc: "選填"},
			{Name: "new_instrument", Kind: inputdef.KindBool, ReadOnly: true},
			{Name: "quantity", Kind: inputdef.KindDecimal},
			{Name: "price", Kind: inputdef.KindDecimal},
			{Name: "fee", Kind: inputdef.KindDecimal},
			{Name: "tax", Kind: inputdef.KindDecimal},
			{Name: "note", Kind: inputdef.KindString},
		},
	},
	"amendments": {
		Name: "amendment", Desc: "修改項目",
		Fields: []inputdef.Field{
			{Name: "target", Kind: inputdef.KindString, Required: true,
				Enum: []string{"expense_line", "income_line", "budget_entry", "transfer", "balance_snapshot", "investment_trade", "meal_entry"},
				Desc: "目標明細種類；飲食紀錄為 meal_entry（id 由 search_meals 取得），不可與財務目標混在同一次提案"},
			{Name: "target_id", Kind: inputdef.KindString, Required: true, Ref: "*", Desc: "目標明細 ID（財務明細或飲食紀錄），由 get_event 的明細 id 取得"},
			{Name: "action", Kind: inputdef.KindString, Required: true, Enum: []string{"update", "void"}, Desc: "update 修改欄位，void 作廢"},
			{Name: "set", Kind: inputdef.KindObject, Desc: "只用於 update：要修改的欄位與新值，例如 {\"amount\":\"380\"}；金額請用十進位字串"},
			{Name: "current", Kind: inputdef.KindObject, ReadOnly: true},
			{Name: "before", Kind: inputdef.KindObject, ReadOnly: true},
		},
	},
}
