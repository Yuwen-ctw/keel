import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./api', () => ({ api: vi.fn() }))
import { api } from './api'
import { componentFor, foodUnitAmount, formatNutrient, replacementAmount, searchFoods, listMeals, NUTRIENTS, saveAsRecipe, scaleComponent, scaleDecimal, setTarget, sumComponents, type Food, type MealComponent, type Nutrients } from './diet'

const mocked = vi.mocked(api)
beforeEach(() => mocked.mockReset())

describe('formatNutrient', () => {
  it('四捨五入到小數一位、加千分位、省略尾端 .0', () => {
    expect(formatNutrient('1419.6')).toBe('1,419.6')
    expect(formatNutrient('1419.64')).toBe('1,419.6')
    expect(formatNutrient('1420')).toBe('1,420')
    expect(formatNutrient('1419.96')).toBe('1,420')
    expect(formatNutrient('0.05')).toBe('0.1')
    expect(formatNutrient('-0.05')).toBe('−0.1')
    expect(formatNutrient('0.04')).toBe('0')
    expect(formatNutrient('0')).toBe('0')
    expect(formatNutrient('2.5000')).toBe('2.5')
  })
})

describe('NUTRIENTS', () => {
  it('九項，順序固定', () => {
    expect(NUTRIENTS.map((n) => n.key)).toEqual([
      'energy', 'protein', 'fat', 'saturated_fat', 'trans_fat', 'carbohydrate', 'sugar', 'sodium', 'fiber',
    ])
  })
})

describe('API', () => {
  it('listMeals 組查詢字串並取出 entries', async () => {
    mocked.mockResolvedValue({ entries: [{ id: 'm1' }] })
    expect(await listMeals({ from: '2026-11-01', to: '2026-11-26', includeDrafts: true })).toEqual({ entries: [{ id: 'm1' }], upcoming: [] })
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/meals?from=2026-11-01&to=2026-11-26&include_drafts=true')
  })
  it('listMeals 依 plan 組預排參數並取出 upcoming', async () => {
    mocked.mockResolvedValue({ entries: [], upcoming: [{ id: 'u1' }] })
    const r = await listMeals({ plan: { upcoming: 'only', upcomingFrom: '2026-12-05', upcomingTo: '2026-12-10' } })
    expect(r).toEqual({ entries: [], upcoming: [{ id: 'u1' }] })
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/meals?upcoming=only&upcoming_from=2026-12-05&upcoming_to=2026-12-10')
  })
  it('listMeals 有 plan 時取代 from、to，並保留 q', async () => {
    mocked.mockResolvedValue({ entries: [] })
    await listMeals({ from: 'x', to: 'y', q: '麵', plan: { from: '2026-12-01', to: '2026-12-01', upcoming: 'true' } })
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/meals?from=2026-12-01&to=2026-12-01&upcoming=true&q=%E9%BA%B5')
  })
  it('setTarget 一定送出 min 與 max', async () => {
    mocked.mockResolvedValue({})
    await setTarget('sodium', null, '2300')
    expect(mocked).toHaveBeenCalledWith('PUT', '/v1/diet/targets/sodium', { min: null, max: '2300' })
  })
})

describe('scaleDecimal', () => {
  it('以字串精確等比例換算，四捨五入到小數 4 位並去掉尾端 0', () => {
    expect(scaleDecimal('650', '1.5', '1')).toBe('975')
    expect(scaleDecimal('0.1', '3', '1')).toBe('0.3')
    expect(scaleDecimal('10', '1', '3')).toBe('3.3333')
    expect(scaleDecimal('20', '2', '3')).toBe('13.3333')
    expect(scaleDecimal('2', '1', '3')).toBe('0.6667')
    expect(scaleDecimal('0', '2', '1')).toBe('0')
    expect(scaleDecimal('12.5', '0.5', '2.5')).toBe('2.5')
  })
})

const nut = (o: Partial<Nutrients>): Nutrients => ({
  energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0',
  carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0', ...o,
})
const comp = (o: Partial<MealComponent>): MealComponent => ({
  name: 'x', food_id: null, quantity: '1', unit: '份', nutrients: nut({}), source: 'estimate', ...o,
})

describe('searchFoods scope', () => {
  it('空關鍵字帶 scope=all', async () => {
    mocked.mockResolvedValue({ foods: [] })
    await searchFoods('', { limit: 20, scope: 'all' })
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/foods?limit=20&scope=all')
  })
})

describe('sumComponents', () => {
  it('精確加總各營養素', () => {
    const r = sumComponents([
      comp({ nutrients: nut({ energy: '34.5', sodium: '0.1' }) }),
      comp({ nutrients: nut({ energy: '88.4', sodium: '0.2' }) }),
      comp({ nutrients: nut({ energy: '5', sodium: '0.0003' }) }),
    ])
    expect(r.energy).toBe('127.9')
    expect(r.sodium).toBe('0.3003')
    expect(r.protein).toBe('0')
  })
  it('非數值時報錯', () => {
    expect(() => sumComponents([comp({ nutrients: nut({ energy: 'abc' }) })])).toThrow()
  })
  it('空陣列全為 0', () => {
    expect(sumComponents([]).energy).toBe('0')
  })
})

describe('scaleComponent', () => {
  it('依基準食品與新份量換算', () => {
    const base = { base_amount: '100', base_unit: 'g', nutrients: nut({ energy: '250' }), id: 'f1', name: '雞胸', source: 'tfda' } as Food
    const r = scaleComponent(comp({ name: '雞胸', food_id: 'f1' }), base, '150')
    expect(r.quantity).toBe('150')
    expect(r.nutrients.energy).toBe('375')
    expect(r.unit).toBe('g')
    expect(r.source).toBe('tfda')
    expect(r.food_id).toBe('f1')
  })
})

describe('saveAsRecipe', () => {
  it('POST from-components', async () => {
    mocked.mockResolvedValue({ id: 'r1' })
    const c = comp({ name: '飯', food_id: 'f1' })
    await saveAsRecipe('便當', [c])
    expect(mocked).toHaveBeenCalledWith('POST', '/v1/diet/foods/from-components', {
      name: '便當',
      components: [{ name: '飯', food_id: 'f1', quantity: '1', unit: '份', nutrients: c.nutrients, source: 'estimate' }],
    })
  })
})

describe("searchFoods", () => {
  it("帶 offset 並回傳 hasMore", async () => {
    mocked.mockResolvedValueOnce({ foods: [], has_more: true })
    expect(await searchFoods("蝦", { limit: 8, scope: "all", offset: 8 })).toEqual({ foods: [], hasMore: true })
    expect(mocked).toHaveBeenCalledWith("GET", "/v1/diet/foods?q=%E8%9D%A6&limit=8&offset=8&scope=all")
  })
  it("回應缺 has_more 視為 false、offset 0 與 scope mine 省略", async () => {
    mocked.mockResolvedValueOnce({ foods: [] })
    expect(await searchFoods("a", { limit: 20, scope: "mine", offset: 0 })).toEqual({ foods: [], hasMore: false })
    expect(mocked).toHaveBeenCalledWith("GET", "/v1/diet/foods?q=a&limit=20")
  })
})

describe("替換用量", () => {
  const shrimp = {
    id: "f2", name: "熟蝦仁", owner: "me", base_amount: "100", base_unit: "g", source: "user",
    nutrients: nut({ energy: "90", protein: "20" }), units: [{ name: "隻", amount: "15" }],
  } as Food
  it("foodUnitAmount：基準單位為 1、換算單位為單位量、其他為 null", () => {
    expect(foodUnitAmount(shrimp, "g")).toBe("1")
    expect(foodUnitAmount(shrimp, "隻")).toBe("15")
    expect(foodUnitAmount(shrimp, "碗")).toBeNull()
  })
  it("replacementAmount：基準單位保留、換算單位保留、沒有該單位改用 fallback 並標示", () => {
    const fb = { quantity: "100", unit: "g" }
    expect(replacementAmount(shrimp, "150", "g", fb)).toEqual({ quantity: "150", unit: "g", needsReview: false })
    expect(replacementAmount(shrimp, "3", "隻", fb)).toEqual({ quantity: "3", unit: "隻", needsReview: false })
    expect(replacementAmount(shrimp, "1", "碗", fb)).toEqual({ quantity: "100", unit: "g", needsReview: true })
  })
  it("componentFor：換算單位先乘單位量，帶入新食品的識別與來源", () => {
    const r = componentFor(comp({ id: "c1", name: "生蝦仁", food_id: "f1" }), shrimp, "2", "隻")!
    expect(r).toMatchObject({ id: "c1", name: "熟蝦仁", food_id: "f2", food_name: "熟蝦仁", owner: "me", quantity: "2", unit: "隻", source: "user" })
    expect(r.nutrients.energy).toBe("27")
    expect(r.nutrients.protein).toBe("6")
  })
  it("componentFor：基準單位直接比例；單位不認得回 null", () => {
    expect(componentFor(comp({}), shrimp, "150", "g")!.nutrients.energy).toBe("135")
    expect(componentFor(comp({}), shrimp, "1", "碗")).toBeNull()
  })
})
