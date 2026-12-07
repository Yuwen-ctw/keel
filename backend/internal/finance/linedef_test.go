package finance_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"keel/internal/finance"
	"keel/internal/platform/inputdef"
)

func TestLineDefsMatchStructs(t *testing.T) {
	types := map[string]reflect.Type{
		"expenses":       reflect.TypeOf(finance.ExpenseInput{}),
		"incomes":        reflect.TypeOf(finance.IncomeInput{}),
		"budget_entries": reflect.TypeOf(finance.BudgetEntryInput{}),
		"transfers":      reflect.TypeOf(finance.TransferInput{}),
		"balances":       reflect.TypeOf(finance.BalanceInput{}),
		"trades":         reflect.TypeOf(finance.TradeInput{}),
		"amendments":     reflect.TypeOf(finance.AmendmentInput{}),
	}
	if len(finance.LineDefs) != len(types) {
		t.Fatalf("LineDefs 鍵數 %d，應為 %d", len(finance.LineDefs), len(types))
	}
	for key, typ := range types {
		def, ok := finance.LineDefs[key]
		if !ok {
			t.Fatalf("LineDefs 缺少 %s", key)
		}
		t.Run(key, func(t *testing.T) { inputdef.CheckMatches(t, def, typ) })
	}
}

// 每個 UUID 欄位都要宣告代號種類（Ref）；其餘欄位不可有 Ref。
func TestLineDefsIDRefs(t *testing.T) {
	want := map[string][]string{
		"expenses":       {"id=x", "category_id=c", "tag_ids[*]=c", "budget_override_id=c"},
		"incomes":        {"id=x", "category_id=c", "account_id=a", "basket_account_id=a"},
		"budget_entries": {"id=x", "budget_id=c"},
		"transfers":      {"id=x", "from_account_id=a", "to_account_id=a"},
		"balances":       {"id=x", "account_id=a"},
		"trades":         {"id=x", "account_id=a", "instrument_id=i"},
		"amendments":     {"target_id=*"},
	}
	for key, paths := range want {
		got := refsOf(finance.LineDefs[key])
		if !reflect.DeepEqual(got, paths) {
			t.Errorf("%s 的 Ref = %v，應為 %v", key, got, paths)
		}
	}
}

func refsOf(d *inputdef.Def) []string {
	var out []string
	for _, f := range d.Fields {
		if f.Ref == "" {
			continue
		}
		name := f.Name
		if f.Kind == inputdef.KindArray {
			name += "[*]"
		}
		out = append(out, name+"="+f.Ref)
	}
	return out
}

func TestLineDefsDescribeKeepsRules(t *testing.T) {
	cases := map[string][]string{
		"expenses":       {"currency（字串，TWD｜USD）", "預設 TWD；須與扣款預算同幣別"},
		"incomes":        {"預設為帳戶幣別，須與帳戶同幣別；配息收入一律台幣"},
		"budget_entries": {"allocation｜withdrawal｜move", "移出的幣別各筆全為負數、移入的幣別各筆全為正數"},
		"balances":       {"amount", "新餘額", "delta", "正數為增加、負數為減少；只限現金帳戶", "擇一"},
		"trades":         {"equity｜bond", "新代號必填；已入帳過的標的沿用原類別", "市場依證券帳戶幣別決定"},
	}
	for key, wants := range cases {
		d := finance.LineDefs[key].Describe()
		for _, w := range wants {
			if !strings.Contains(d, w) {
				t.Errorf("%s 說明缺少 %q：\n%s", key, w, d)
			}
		}
	}
	// 唯讀欄位不列在說明中
	for key, def := range finance.LineDefs {
		for _, f := range def.Fields {
			if f.ReadOnly && strings.Contains("\n"+def.Describe(), "\n"+f.Name+"（") {
				t.Errorf("%s 的唯讀欄位 %s 不應出現在說明", key, f.Name)
			}
		}
	}
}

func TestAmendmentTargetEnumIncludesMealEntry(t *testing.T) {
	for _, f := range finance.LineDefs["amendments"].Fields {
		if f.Name == "target" {
			if !slices.Contains(f.Enum, "meal_entry") {
				t.Fatalf("target 的可用值應含 meal_entry：%v", f.Enum)
			}
			return
		}
	}
	t.Fatal("amendments 沒有 target 欄位")
}
