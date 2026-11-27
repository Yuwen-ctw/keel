import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import NutrientTargetsSettings from './NutrientTargetsSettings.vue'

let w: VueWrapper
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')

async function type(label: string, v: string) {
  const el = w.find<HTMLInputElement>(`input[aria-label="${label}"]`)
  await el.setValue(v)
  await el.trigger('blur')
  await flushPromises()
}

beforeEach(() => {
  apiMock.mockReset()
  apiMock.mockImplementation(async (m: string) => {
    if (m === 'GET') return { targets: [{ nutrient: 'energy', min: null, max: '2000' }, { nutrient: 'protein', min: '90', max: null }] }
    return {}
  })
})
afterEach(() => w.unmount())

describe('NutrientTargetsSettings', () => {
  it('九項營養素各一列，帶入既有門檻', async () => {
    w = mount(NutrientTargetsSettings)
    await flushPromises()
    expect(w.findAll('[data-testid="target-row"]')).toHaveLength(9)
    expect(w.find<HTMLInputElement>('input[aria-label="熱量 上限"]').element.value).toBe('2000')
    expect(w.find<HTMLInputElement>('input[aria-label="蛋白質 下限"]').element.value).toBe('90')
  })

  it('下限大於上限：顯示錯誤，不呼叫 API', async () => {
    w = mount(NutrientTargetsSettings)
    await flushPromises()
    await w.find<HTMLInputElement>('input[aria-label="脂肪 下限"]').setValue('100')
    await type('脂肪 上限', '50')
    expect(w.text()).toContain('下限不可大於上限')
    expect(writes()).toHaveLength(0)
  })

  it('失焦且有變更才儲存，兩端都送出，空白清除', async () => {
    w = mount(NutrientTargetsSettings)
    await flushPromises()
    await type('蛋白質 下限', '90')
    expect(writes()).toHaveLength(0)
    await type('蛋白質 下限', '100')
    expect(writes()).toEqual([['PUT', '/v1/diet/targets/protein', { min: '100', max: null }]])
    await type('熱量 上限', '')
    expect(writes()[1]).toEqual(['PUT', '/v1/diet/targets/energy', { min: null, max: null }])
  })

  it('不合法的數值顯示錯誤，不送出', async () => {
    w = mount(NutrientTargetsSettings)
    await flushPromises()
    await type('糖 上限', 'abc')
    expect(w.text()).toContain('請輸入不小於 0 的數字')
    expect(writes()).toHaveLength(0)
  })
})
