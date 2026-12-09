import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import FormField from './FormField.vue'
import ItemField from './ItemField.vue'

const slot = { default: '<input type="text" name="x" />' }

describe('ItemField', () => {
  it('與原值不同時黃底，顯示「原本」與「還原」', () => {
    const w = mount(ItemField, { props: { label: '分類', original: { text: '生活', changed: true } }, slots: slot })
    expect(w.classes()).toContain('changed')
    expect(w.find('.orig').text()).toContain('原本：生活')
    expect(w.find('button.restore').text()).toBe('還原')
  })

  it('按「還原」送出 restore', async () => {
    const w = mount(ItemField, { props: { label: '分類', original: { text: '生活', changed: true } }, slots: slot })
    await w.find('button.restore').trigger('click')
    expect(w.emitted('restore')).toHaveLength(1)
  })

  it('停用時「還原」也停用', () => {
    const w = mount(ItemField, { props: { label: '分類', original: { text: '生活', changed: true }, disabled: true }, slots: slot })
    expect(w.find('button.restore').attributes('disabled')).toBeDefined()
  })

  it('與原值相同或沒有原值時不標示', () => {
    const same = mount(ItemField, { props: { label: '分類', original: { text: '生活', changed: false } }, slots: slot })
    expect(same.classes()).not.toContain('changed')
    expect(same.find('.orig').exists()).toBe(false)
    const none = mount(ItemField, { props: { label: '分類' }, slots: slot })
    expect(none.classes()).not.toContain('changed')
    expect(none.find('button.restore').exists()).toBe(false)
  })

  it('錯誤以 role=alert 顯示', () => {
    const w = mount(ItemField, { props: { label: '金額', error: '請輸入金額' }, slots: slot })
    expect(w.find('[role="alert"]').text()).toBe('請輸入金額')
  })

  it('標籤包住輸入欄；group 時改為 fieldset 與 legend', () => {
    const w = mount(ItemField, { props: { label: '金額' }, slots: slot })
    expect(w.find('label .lbl').text()).toBe('金額')
    expect(w.find('label input[name="x"]').exists()).toBe(true)
    const g = mount(ItemField, { props: { label: '標籤', group: true }, slots: slot })
    expect(g.find('fieldset legend.lbl').text()).toBe('標籤')
    expect(g.find('label.lab').exists()).toBe(false)
  })

  it('FormField 為 ItemField 的薄包裝', () => {
    const w = mount(FormField, { props: { label: '名稱', error: '錯' }, slots: slot })
    expect(w.findComponent(ItemField).exists()).toBe(true)
    expect(w.find('.ff .lbl').text()).toBe('名稱')
    expect(w.find('[role="alert"]').text()).toBe('錯')
  })
})
