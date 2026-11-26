import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import ConversationInfo from './ConversationInfo.vue'
import type { Conversation, ConversationStats } from '../lib/chatTypes'

const conv: Conversation = {
  id: 'c1',
  title: 't',
  model: 'a',
  created_at: '2026-11-26T01:12:00Z',
  last_active_at: '2026-11-26T01:12:00Z',
}
const one: ConversationStats = { messages: 18, tokens: 12340, by_model: [{ model: 'a', calls: 3, tokens: 12340 }] }
const two: ConversationStats = {
  messages: 18,
  tokens: 12340,
  by_model: [
    { model: 'a', calls: 2, tokens: 3340 },
    { model: 'b', calls: 1, tokens: 9000 },
  ],
}

function mountInfo(stats: ConversationStats | null, extra = {}) {
  return mount(ConversationInfo, { props: { conversation: conv, stats, deleting: false, disabled: false, ...extra } })
}

describe('ConversationInfo', () => {
  it('一個模型：三行資訊，沒有模型明細', () => {
    const w = mountInfo(one)
    const rows = w.findAll('.row')
    expect(rows).toHaveLength(3)
    expect(rows[0].text()).toContain('建立')
    expect(rows[1].text()).toContain('訊息')
    expect(rows[1].text()).toContain('18 則')
    expect(rows[2].text()).toContain('Token')
    expect(rows[2].text()).toContain('12,340')
    expect(w.find('.by-model').exists()).toBe(false)
  })

  it('兩個以上模型：Token 下依 tokens 由大到小列出明細', () => {
    const w = mountInfo(two)
    const items = w.findAll('.by-model li')
    expect(items).toHaveLength(2)
    expect(items[0].text()).toContain('b')
    expect(items[0].text()).toContain('9,000')
    expect(items[1].text()).toContain('a')
    expect(items[1].text()).toContain('3,340')
  })

  it('stats 尚未載入時不顯示數字', () => {
    const w = mountInfo(null)
    expect(w.text()).not.toContain('則')
    expect(w.text()).toContain('建立')
  })

  it('點「刪除對話」發出 delete；disabled 時按鈕停用', async () => {
    const w = mountInfo(one)
    await w.find('button.delete').trigger('click')
    expect(w.emitted('delete')).toHaveLength(1)
    const d = mountInfo(one, { disabled: true })
    expect(d.find('button.delete').attributes('disabled')).toBeDefined()
  })

  it('按 Escape emit close', () => {
    const onClose = vi.fn()
    const w = mountInfo(one, { onClose })
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(onClose).toHaveBeenCalledTimes(1)
    w.unmount() // 卸載後不再監聽
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })
})
