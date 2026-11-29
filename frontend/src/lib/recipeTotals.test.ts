import { describe, expect, it } from 'vitest'
import { recipeTotals, type IngredientSource } from './recipeTotals'

const zero = { protein: '0', fat: '0' }
function src(p: Partial<IngredientSource>): IngredientSource {
  return { kind: 'ingredient', base_amount: '100', base_unit: 'g', units: [], nutrients: {}, ...p }
}
const ing = (food_id: string, quantity: string, unit: string) => ({ food_id, quantity, unit })

describe('recipeTotals', () => {
  it('一般食材', () => {
    const m: Record<string, IngredientSource> = { chicken: src({ nutrients: { protein: '23' } }) }
    expect(recipeTotals([ing('chicken', '150', 'g')], (id) => m[id]).protein).toBeCloseTo(34.5)
  })

  it('換算單位', () => {
    const m: Record<string, IngredientSource> = {
      egg: src({ units: [{ name: '顆', amount: '50' }], nutrients: { protein: '12' } }),
    }
    expect(recipeTotals([ing('egg', '2', '顆')], (id) => m[id]).protein).toBeCloseTo(12)
  })

  it('同草稿料理遞迴', () => {
    const m: Record<string, IngredientSource> = {
      oil: src({ nutrients: { fat: '100' } }),
      'ref:醬': src({ kind: 'recipe', base_amount: '1', base_unit: '份', nutrients: zero, ingredients: [ing('oil', '10', 'g')] }),
    }
    expect(recipeTotals([ing('ref:醬', '2', '份')], (id) => m[id]).fat).toBeCloseTo(20)
  })

  it('查不到與不合法略過', () => {
    const m: Record<string, IngredientSource> = { a: src({ nutrients: { protein: '23' } }) }
    const r = recipeTotals([ing('none', '1', 'g'), ing('a', 'abc', 'g')], (id) => m[id])
    expect(r.protein).toBe(0)
  })

  it('循環', () => {
    const m: Record<string, IngredientSource> = {
      A: src({ kind: 'recipe', ingredients: [ing('B', '100', 'g')] }),
      B: src({ kind: 'recipe', ingredients: [ing('A', '100', 'g')] }),
    }
    const r = recipeTotals([ing('A', '100', 'g')], (id) => m[id])
    expect(r.protein).toBe(0)
  })

  it('缺少的營養素視為 0 而非 NaN', () => {
    const m: Record<string, IngredientSource> = { a: src({ nutrients: { protein: '23' } }) }
    const r = recipeTotals([ing('a', '100', 'g')], (id) => m[id])
    expect(r.protein).toBeCloseTo(23)
    expect(r.fat).toBe(0)
  })
})
