import { describe, expect, it } from 'vitest'
import { foodFormValue, foodInputFromForm } from './foodForm'

const nut = (over: Record<string, string> = {}) => ({
  energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0', ...over,
})

describe('食品表單值', () => {
  it('foodFormValue：缺的欄位補預設、缺的營養素補 0，不整理空白', () => {
    const v = foodFormValue({ name: ' 豆漿 ', nutrients: { energy: '40', fat: undefined } })
    expect(v.kind).toBe('food')
    expect(v.name).toBe(' 豆漿 ')
    expect(v.nutrients).toEqual(nut({ energy: '40' }))
    expect(v.units).toEqual([])
    expect(v.ingredients).toEqual([])
    expect(v.source).toBe('user')
    expect(v.looked_up_at).toBeNull()
  })
  it('foodFormValue 對自己的輸出不變（受控編輯時來回轉換不失真）', () => {
    const v = foodFormValue({ kind: 'recipe', name: 'a ', nutrients: nut({ fat: '' }), ingredients: [{ food_id: 'x', quantity: '1 ', unit: 'g' }] })
    expect(foodFormValue(v)).toEqual(v)
  })
  it('foodInputFromForm：去除空白；食品營養空白為 0、不帶食材；組合營養一律 0 並帶食材', () => {
    const v = foodFormValue({ name: ' 豆漿 ', brand: ' 統一 ', base_amount: ' 100 ', base_unit: ' ml ', nutrients: nut({ energy: ' 40 ', fat: '' }), units: [{ name: ' 瓶 ', amount: ' 400 ' }] })
    const a = foodInputFromForm(v)
    expect(a).toMatchObject({ name: '豆漿', brand: '統一', base_amount: '100', base_unit: 'ml', units: [{ name: '瓶', amount: '400' }] })
    expect(a.nutrients.energy).toBe('40')
    expect(a.nutrients.fat).toBe('0')
    expect(a.ingredients).toBeUndefined()
    const r = foodInputFromForm({ ...v, kind: 'recipe', ingredients: [{ food_id: 'x', quantity: ' 2 ', unit: 'g', review: true }] })
    expect(Object.values(r.nutrients).every((n) => n === '0')).toBe(true)
    expect(r.ingredients).toEqual([{ food_id: 'x', quantity: '2', unit: 'g' }])
  })
})
