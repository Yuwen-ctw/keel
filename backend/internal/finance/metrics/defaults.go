package metrics

// defaults 回傳新使用者的預設定義。預設定義不引用任何分類 ID，每個使用者都能直接使用。
//
// 儲蓄率：
//
//	分母 = +收入（全部） − 支出（資金性質 business_cost）
//	分子 = 分母 − 支出（資金性質 consumption）
func defaults() []Definition {
	income := Term{Sign: 1, Source: SourceIncome}
	businessCost := Term{Sign: -1, Source: SourceExpense, Filter: Filter{Natures: []string{NatureBusinessCost}}}
	consumption := Term{Sign: -1, Source: SourceExpense, Filter: Filter{Natures: []string{NatureConsumption}}}
	return []Definition{normalize(Definition{
		Kind:        KindRatio,
		Name:        "儲蓄率",
		Denominator: []Term{income, businessCost},
		Numerator:   []Term{income, businessCost, consumption},
	})}
}
