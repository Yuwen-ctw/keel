import { NUTRIENTS, type NutrientKey } from './diet'

export interface IngredientSource {
  kind: string // 'recipe' 時以 ingredients 遞迴計算
  base_amount: string
  base_unit: string
  units: { name: string; amount: string }[]
  nutrients: Partial<Record<NutrientKey, string>>
  ingredients?: { food_id: string; quantity: string; unit: string }[]
}

type Line = { food_id: string; quantity: string; unit: string }
type Lookup = (foodId: string) => IngredientSource | undefined

function sum(lines: Line[], lookup: Lookup, visiting: Set<string>): Record<NutrientKey, number> {
  const out = Object.fromEntries(NUTRIENTS.map((n) => [n.key, 0])) as Record<NutrientKey, number>
  for (const i of lines) {
    if (visiting.has(i.food_id)) continue // 循環：略過
    const f = lookup(i.food_id)
    if (!f) continue
    const q = Number(i.quantity)
    const per = i.unit === f.base_unit ? 1 : Number(f.units.find((u) => u.name === i.unit)?.amount)
    const base = Number(f.base_amount)
    if (!Number.isFinite(q) || !Number.isFinite(per) || !base) continue
    let nut: Record<NutrientKey, number>
    if (f.kind === 'recipe' && f.ingredients) {
      nut = sum(f.ingredients, lookup, new Set(visiting).add(i.food_id))
    } else {
      nut = Object.fromEntries(NUTRIENTS.map((n) => [n.key, Number(f.nutrients[n.key])])) as Record<NutrientKey, number>
    }
    for (const n of NUTRIENTS) {
      const v = nut[n.key]
      // 缺值或非數字的營養素該項視為 0，不影響其他營養素
      if (Number.isFinite(v)) out[n.key] += (v * q * per) / base
    }
  }
  return out
}

// 料理的營養加總；食材為料理時以其 ingredients 遞迴計算（含同草稿新增、尚未存檔的料理）
export function recipeTotals(ingredients: Line[], lookup: Lookup): Record<NutrientKey, number> {
  return sum(ingredients, lookup, new Set())
}
