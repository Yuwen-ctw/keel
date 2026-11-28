import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./api', () => ({ api: vi.fn() }))
import { api } from './api'
import { formatNutrient, listFoods, listMeals, NUTRIENTS, saveAsRecipe, scaleComponent, scaleDecimal, setTarget, sumComponents, type Food, type MealComponent, type Nutrients } from './diet'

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
    expect(await listMeals({ from: '2026-11-01', to: '2026-11-26', includeDrafts: true })).toEqual([{ id: 'm1' }])
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/meals?from=2026-11-01&to=2026-11-26&include_drafts=true')
  })
  it('listFoods 取出 foods', async () => {
    mocked.mockResolvedValue({ foods: [] })
    expect(await listFoods('雞')).toEqual([])
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/foods?q=%E9%9B%9E')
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

describe('listFoods scope', () => {
  it('帶 scope=all', async () => {
    mocked.mockResolvedValue({ foods: [] })
    await listFoods('', 20, 'all')
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/foods?limit=20&scope=all')
  })
  it('預設 mine 不帶 scope', async () => {
    mocked.mockResolvedValue({ foods: [] })
    await listFoods()
    expect(mocked).toHaveBeenCalledWith('GET', '/v1/diet/foods')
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
