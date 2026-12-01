import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import PeriodChips from './PeriodChips.vue'

const PERIODS = [
  { key: 'this', label: '本月' },
  { key: 'last', label: '上月' },
  { key: 'custom', label: '自訂' },
]

describe('PeriodChips', () => {
  it('渲染所有期間，選取者 aria-pressed 為 true', () => {
    const w = mount(PeriodChips, { props: { periods: PERIODS, modelValue: 'last', from: '', to: '' } })
    const btns = w.findAll('button')
    expect(btns.map((b) => b.text())).toEqual(['本月', '上月', '自訂'])
    expect(btns.map((b) => b.attributes('aria-pressed'))).toEqual(['false', 'true', 'false'])
    expect(w.find('[role="group"]').attributes('aria-label')).toBe('期間')
  })

  it('點標籤更新 v-model', async () => {
    const w = mount(PeriodChips, { props: { periods: PERIODS, modelValue: 'this', from: '', to: '' } })
    await w.findAll('button')[1].trigger('click')
    expect(w.emitted('update:modelValue')).toEqual([['last']])
  })

  it('選自訂時顯示起始日期、結束日期與「～」，其他期間不顯示', () => {
    const other = mount(PeriodChips, { props: { periods: PERIODS, modelValue: 'this', from: '', to: '' } })
    expect(other.find('input[type="date"]').exists()).toBe(false)
    const w = mount(PeriodChips, { props: { periods: PERIODS, modelValue: 'custom', from: '', to: '' } })
    const inputs = w.findAll('input[type="date"]')
    expect(inputs.map((i) => i.attributes('aria-label'))).toEqual(['起始日期', '結束日期'])
    expect(w.find('.custom').text()).toContain('～')
  })

  it('修改日期更新 v-model:from 與 v-model:to', async () => {
    const w = mount(PeriodChips, { props: { periods: PERIODS, modelValue: 'custom', from: '', to: '' } })
    await w.find('input[aria-label="起始日期"]').setValue('2026-11-01')
    await w.find('input[aria-label="結束日期"]').setValue('2026-11-30')
    expect(w.emitted('update:from')).toEqual([['2026-11-01']])
    expect(w.emitted('update:to')).toEqual([['2026-11-30']])
  })
})

