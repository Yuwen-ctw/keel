import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./api', () => ({ api: vi.fn() }))
import { api } from './api'
import { formatNutrient, listFoods, listMeals, NUTRIENTS, scaleDecimal, setTarget } from './diet'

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
