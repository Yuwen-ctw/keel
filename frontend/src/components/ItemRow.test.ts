import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ItemRow from './ItemRow.vue'
import type { CardItem } from '../lib/items/events'
import type { RowView } from '../lib/items/types'

const row = (over: Partial<RowView> = {}): RowView => ({
  label: '支出',
  main: '麥當勞 · 午餐',
  amount: { text: '180' },
  meta: [{ text: '餐飲' }],
  diffs: [],
  ...over,
})
const item = (over: Partial<CardItem> = {}, r: Partial<RowView> = {}): CardItem => ({
  key: 'expenses:0',
  kind: 'expense',
  row: row(r),
  fields: [
    { label: '金額', text: '180' },
    { label: '分類', text: '餐飲' },
  ],
  editable: true,
  sheetIndex: 0,
  ...over,
})
const mk = (props: Record<string, unknown>) =>
  mount(ItemRow, { props: { item: item(), expanded: false, canEdit: true, ...props } as never })

describe('ItemRow', () => {
  it('收合時顯示標籤、主要文字、右側數值與 meta，不顯示欄位', () => {
    const w = mk({})
    expect(w.find('.label').text()).toBe('支出')
    expect(w.find('.main').text()).toBe('麥當勞 · 午餐')
    expect(w.find('.amount').text()).toBe('180')
    expect(w.find('.meta').text()).toContain('餐飲')
    expect(w.find('.line').attributes('aria-expanded')).toBe('false')
    expect(w.find('.fields').exists()).toBe(false)
    expect(w.text()).not.toContain('修改這一項')
  })

  it('點列發出 toggle', async () => {
    const w = mk({})
    await w.find('.line').trigger('click')
    expect(w.emitted('toggle')).toHaveLength(1)
  })

  it('展開時列出全部欄位與「修改這一項」，按下發出 edit', async () => {
    const w = mk({ expanded: true })
    expect(w.find('.line').attributes('aria-expanded')).toBe('true')
    expect(w.find('.fields').text()).toContain('金額')
    expect(w.find('.fields').text()).toContain('分類')
    const btn = w.findAll('button').find((b) => b.text() === '修改這一項')!
    await btn.trigger('click')
    expect(w.emitted('edit')).toHaveLength(1)
  })

  it('不能修改時展開後沒有「修改這一項」', () => {
    const w = mk({ expanded: true, canEdit: false })
    expect(w.find('.fields').exists()).toBe(true)
    expect(w.text()).not.toContain('修改這一項')
  })

  it('忙碌時「修改這一項」停用，列仍可切換展開', async () => {
    const w = mk({ expanded: true, disabled: true })
    const btn = w.findAll('button').find((b) => b.text() === '修改這一項')!
    expect(btn.attributes('disabled')).toBeDefined()
    await w.find('.line').trigger('click')
    expect(w.emitted('toggle')).toHaveLength(1)
  })

  it('右側數值有舊值時舊值加刪除線放在新值前', () => {
    const w = mount(ItemRow, { props: { item: item({}, { amount: { text: '65', was: '75' } }), expanded: false, canEdit: false } })
    expect(w.find('.amount del').text()).toBe('75')
    expect(w.find('.amount').text()).toMatch(/75\s*65/)
  })

  it('meta 的粗體與色調、差異行原值刪除線', () => {
    const w = mount(ItemRow, {
      props: {
        item: item({}, {
          meta: [{ text: '2026-12-02', strong: true }, { text: '模型估算', tone: 'warn' }, { text: '引用 豆漿', tone: 'info' }],
          diffs: [{ label: '分類', from: '生活', to: '生活／吃' }],
        }),
        expanded: false,
        canEdit: false,
      },
    })
    expect(w.find('.meta strong').text()).toBe('2026-12-02')
    expect(w.find('.meta .warn').text()).toBe('模型估算')
    expect(w.find('.meta .info').text()).toBe('引用 豆漿')
    const d = w.find('.diff')
    expect(d.text()).toMatch(/分類\s*生活\s*→\s*生活／吃/)
    expect(d.find('del').text()).toBe('生活')
  })

  it('作廢列整列刪除線', () => {
    const w = mount(ItemRow, { props: { item: item({}, { struck: true }), expanded: false, canEdit: false } })
    expect(w.find('.item').classes()).toContain('struck')
    expect(w.find('del.main').text()).toBe('麥當勞 · 午餐')
  })

  it('找不到原紀錄的列不能展開', async () => {
    const w = mount(ItemRow, {
      props: { item: item({ fields: [], editable: false }, { main: '找不到原紀錄', missing: true, amount: undefined }), expanded: false, canEdit: false },
    })
    expect(w.text()).toContain('找不到原紀錄')
    expect(w.find('[aria-expanded]').exists()).toBe(false)
    expect(w.find('button').exists()).toBe(false)
  })

  describe('勾選', () => {
    const batch = (over: Partial<RowView> = {}) =>
      item({ key: 'rows:a', kind: 'batch_row', fields: [], editable: false, sheetIndex: undefined }, { label: '批次修改', checked: false, ...over })

    it('批次列（toggleOnly）點列切換勾選、不展開；勾選框維持資料的狀態', async () => {
      const w = mount(ItemRow, { props: { item: batch(), expanded: false, canEdit: false, toggleOnly: true } })
      const box = w.find('input[type="checkbox"]')
      ;(box.element as HTMLInputElement).checked = true
      await box.trigger('change')
      expect(w.emitted('toggle')).toHaveLength(1)
      expect((box.element as HTMLInputElement).checked).toBe(false)
      expect(w.find('[aria-expanded]').exists()).toBe(false)
    })

    it('不能套用的列淡化、勾選框停用；忙碌時勾選框停用', () => {
      const off = mount(ItemRow, { props: { item: batch({ disabled: true, meta: [{ text: '已作廢' }] }), expanded: false, canEdit: false, toggleOnly: true } })
      expect(off.find('.item').classes()).toContain('off')
      expect(off.find('input').attributes('disabled')).toBeDefined()
      const busy = mount(ItemRow, { props: { item: batch(), expanded: false, canEdit: false, toggleOnly: true, disabled: true } })
      expect(busy.find('input').attributes('disabled')).toBeDefined()
    })

    it('新食品的「加入食品資料庫」勾選發出 check，列仍可展開', async () => {
      const nf = item({ key: 'new_foods:0', kind: 'new_food' }, { label: '新食品', checked: true, checkLabel: '加入食品資料庫' })
      const w = mount(ItemRow, { props: { item: nf, expanded: false, canEdit: false } })
      const box = w.find('.check input')
      expect(w.find('.check').text()).toBe('加入食品資料庫')
      ;(box.element as HTMLInputElement).checked = false
      await box.trigger('change')
      expect(w.emitted('check')).toEqual([[false]])
      expect((box.element as HTMLInputElement).checked).toBe(true)
      expect(w.emitted('toggle')).toBeUndefined()
      expect(w.find('.line').attributes('aria-expanded')).toBe('false')
    })

    it('非草稿（不可修改）的新食品只顯示勾選結果', () => {
      const nf = item({ key: 'new_foods:0', kind: 'new_food', editable: false }, { label: '新食品', checked: true, checkLabel: '加入食品資料庫' })
      const w = mount(ItemRow, { props: { item: nf, expanded: false, canEdit: false } })
      expect(w.find('.check input').attributes('disabled')).toBeDefined()
    })
  })
})
