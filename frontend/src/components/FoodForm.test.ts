import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FoodForm from './FoodForm.vue'
import { ApiError } from '../lib/api'
import type { FoodInput } from '../lib/diet'
import { btn } from '../views/settings/testHelpers'

const nut = (over: Record<string, string> = {}) => ({
  energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0', ...over,
})
const oil = {
  id: 'oil', kind: 'food', owner: 'me', name: '油', aliases: '', category: '', description: '', brand: '', base_amount: '100', base_unit: 'g',
  nutrients: nut({ fat: '100' }), source: 'user', source_urls: [], looked_up_at: null, status: 'active', units: [], ingredients: [],
}
const food = (over: Partial<FoodInput> = {}): FoodInput => ({
  kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut({ energy: '40' }),
  source: 'label', source_urls: ['https://example.com'], looked_up_at: '2026-11-01T00:00:00Z', units: [], ...over,
})
const recipe = (ingredients: FoodInput['ingredients']): FoodInput =>
  food({ kind: 'recipe', name: '炒菜', base_amount: '1', base_unit: '份', nutrients: nut(), ingredients })

let w: VueWrapper
const gets = () => apiMock.mock.calls.filter((c) => c[0] === 'GET').map((c) => c[1])
const saveBtn = () => btn('儲存')

beforeEach(() => {
  apiMock.mockReset()
  apiMock.mockImplementation(async (m: string, path: string) => {
    if (m === 'GET' && path === '/v1/diet/foods/oil') return oil
    throw new ApiError(404, 'not_found', '找不到')
  })
})
afterEach(() => {
  w?.unmount()
  document.body.innerHTML = ''
})

async function mountForm(props: InstanceType<typeof FoodForm>['$props']) {
  w = mount(FoodForm, { props, attachTo: document.body })
  await flushPromises()
}

describe('FoodForm', () => {
  it('送出整理：去除空白、食品不帶食材；改為組合時營養素送 0 並帶食材，來源原樣帶回', async () => {
    await mountForm({ initial: food({ name: ' 豆漿 ' }) })
    saveBtn().click()
    await flushPromises()
    const first = (w.emitted('submit')![0] as [FoodInput])[0]
    expect(first.name).toBe('豆漿')
    expect(first.ingredients).toBeUndefined()
    expect(first.nutrients.energy).toBe('40')
    expect(first.source).toBe('label')
    expect(first.source_urls).toEqual(['https://example.com'])
    expect(first.looked_up_at).toBe('2026-11-01T00:00:00Z')

    await w.find('select').setValue('recipe')
    saveBtn().click()
    await flushPromises()
    const second = (w.emitted('submit')![1] as [FoodInput])[0]
    expect(Object.values(second.nutrients).every((v) => v === '0')).toBe(true)
    expect(second.ingredients).toEqual([])
  })

  it('hideSubmit 時不顯示「儲存」', async () => {
    await mountForm({ initial: food(), hideSubmit: true })
    expect(w.findAll('button').some((b) => b.text() === '儲存')).toBe(false)
    await w.setProps({ hideSubmit: false })
    expect(w.findAll('button').some((b) => b.text() === '儲存')).toBe(true)
  })

  it('ref 食材：名稱與單位取 draftFoods、沒有替換鈕，加總遞迴計算其資料庫食材，不讀取 ref', async () => {
    await mountForm({
      initial: recipe([{ food_id: 'ref:醬', quantity: '2', unit: '份' }]),
      draftFoods: {
        'ref:醬': {
          name: '醬', kind: 'recipe', base_amount: '1', base_unit: '份', units: [], nutrients: {},
          ingredients: [{ food_id: 'oil', quantity: '10', unit: 'g' }],
        },
      },
    })
    expect(w.find('.fe-ing-name').text()).toBe('醬')
    expect([...w.findAll('[data-testid="ing-unit"] option')].map((o) => o.text())).toContain('份')
    expect(w.find('[data-testid="ing-replace"]').exists()).toBe(false)
    expect(w.find('[data-testid="nutrient-fat"]').text()).toContain('20')
    expect(gets()).toEqual(['/v1/diet/foods/oil'])
    expect(saveBtn().disabled).toBe(false)
  })

  it('404 食材：顯示 nameOf 名稱與「無法讀取」、只能移除，移除前儲存停用', async () => {
    await mountForm({
      initial: recipe([{ food_id: 'f9', quantity: '1', unit: 'g' }]),
      nameOf: (id: string) => (id === 'f9' ? '舊食材' : ''),
    })
    const row = w.find('.fe-line')
    expect(row.text()).toContain('舊食材')
    expect(row.text()).toContain('無法讀取')
    expect(row.find('[data-testid="ing-qty"]').exists()).toBe(false)
    expect(row.find('[data-testid="ing-replace"]').exists()).toBe(false)
    expect(saveBtn().disabled).toBe(true)
    btn('移除', row.element).click()
    await flushPromises()
    expect(saveBtn().disabled).toBe(false)
  })

  it('暫時錯誤：顯示錯誤與「重試」、儲存停用；重試成功後可儲存', async () => {
    let fail = true
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/diet/foods/oil') {
        if (fail) throw new ApiError(503, 'unavailable', '服務暫時無法使用')
        return oil
      }
      return {}
    })
    await mountForm({ initial: recipe([{ food_id: 'oil', quantity: '10', unit: 'g' }]) })
    expect(w.text()).toContain('服務暫時無法使用')
    expect(saveBtn().disabled).toBe(true)
    fail = false
    btn('重試').click()
    await flushPromises()
    expect(w.text()).not.toContain('服務暫時無法使用')
    expect(saveBtn().disabled).toBe(false)
    expect(w.find('[data-testid="nutrient-fat"]').text()).toContain('10')
  })

  describe('暫時錯誤只計入仍被引用的食材', () => {
    beforeEach(() => {
      apiMock.mockImplementation(async (m: string, path: string) => {
        if (m === 'GET' && path === '/v1/diet/foods/oil') throw new ApiError(503, 'unavailable', '服務暫時無法使用')
        if (m === 'GET' && path.startsWith('/v1/diet/foods?')) return { foods: [oil], has_more: false }
        return {}
      })
    })

    it('移除讀取失敗的食材後可儲存', async () => {
      await mountForm({ initial: recipe([{ food_id: 'oil', quantity: '10', unit: 'g' }]) })
      expect(saveBtn().disabled).toBe(true)
      btn('移除', w.find('.fe-line').element).click()
      await flushPromises()
      expect(saveBtn().disabled).toBe(false)
      expect(w.text()).not.toContain('服務暫時無法使用')
    })

    it('種類改為食品後可儲存', async () => {
      await mountForm({ initial: recipe([{ food_id: 'oil', quantity: '10', unit: 'g' }]) })
      expect(saveBtn().disabled).toBe(true)
      await w.find('select').setValue('food')
      expect(saveBtn().disabled).toBe(false)
    })

    it('從選擇面板加入讀取失敗的同一食品後，清除失敗紀錄並可儲存', async () => {
      vi.useFakeTimers()
      try {
        await mountForm({ initial: recipe([{ food_id: 'oil', quantity: '10', unit: 'g' }]) })
        expect(saveBtn().disabled).toBe(true)
        await w.find('[data-testid="ing-add"]').trigger('click')
        await w.find('input[type="search"]').setValue('油')
        vi.advanceTimersByTime(300)
        await flushPromises()
        await w.find('[data-testid="food-pick"]').trigger('click')
        await flushPromises()
        expect(saveBtn().disabled).toBe(false)
        expect(w.find('[data-testid="nutrient-fat"]').text()).toContain('11')
      } finally {
        vi.useRealTimers()
      }
    })

    it('替換讀取失敗的食材為同一食品後，清除失敗紀錄並可儲存', async () => {
      vi.useFakeTimers()
      try {
        await mountForm({ initial: recipe([{ food_id: 'oil', quantity: '10', unit: 'g' }]) })
        await w.find('[data-testid="ing-replace"]').trigger('click')
        await w.find('input[type="search"]').setValue('油')
        vi.advanceTimersByTime(300)
        await flushPromises()
        await w.find('[data-testid="food-pick"]').trigger('click')
        await flushPromises()
        expect(saveBtn().disabled).toBe(false)
        expect(w.find('[data-testid="nutrient-fat"]').text()).toContain('10')
      } finally {
        vi.useRealTimers()
      }
    })
  })

  it('載入中：食材尚未讀到時顯示「載入中…」、儲存停用', async () => {
    let done!: (v: unknown) => void
    apiMock.mockImplementation(() => new Promise((r) => (done = r)))
    await mountForm({ initial: recipe([{ food_id: 'oil', quantity: '10', unit: 'g' }]) })
    expect(w.text()).toContain('載入中…')
    expect(saveBtn().disabled).toBe(true)
    done(oil)
    await flushPromises()
    expect(w.text()).not.toContain('載入中…')
    expect(saveBtn().disabled).toBe(false)
  })

  it('busy 時儲存停用、按 submit 不送出；actions slot 顯示在儲存之後', async () => {
    w = mount(FoodForm, {
      props: { initial: food(), busy: true },
      slots: { actions: '<button type="button">刪除</button>' },
      attachTo: document.body,
    })
    await flushPromises()
    expect(saveBtn().disabled).toBe(true)
    await w.find('form').trigger('submit')
    expect(w.emitted('submit')).toBeUndefined()
    const texts = w.findAll('button').map((b) => b.text())
    expect(texts.indexOf('刪除')).toBeGreaterThan(texts.indexOf('儲存'))
  })

  it('欄位錯誤顯示在欄位下方，一般錯誤顯示在上方', async () => {
    await mountForm({ initial: food(), errors: { name: '名稱必填' }, general: '儲存失敗' })
    expect(w.find('[role="alert"]').text()).toBe('儲存失敗')
    expect(w.text()).toContain('名稱必填')
  })

  it('營養素錯誤：食品顯示在該營養素下方；組合沒有營養素欄位時顯示在上方', async () => {
    await mountForm({ initial: food(), errors: { 'nutrients.fat': '營養素不可為負數' } })
    const fat = w.findAll('.fe-nut').find((r) => r.find('input[aria-label="脂肪"]').exists())!
    expect(fat.find('[role="alert"]').text()).toBe('營養素不可為負數')
    await w.find('select').setValue('recipe')
    expect(w.findAll('.fe-nut [role="alert"]')).toHaveLength(0)
    expect(w.find('[role="alert"]').text()).toBe('營養素不可為負數')
  })
})
