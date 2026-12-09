// @vitest-environment node
// 讀取後端共用案例需要 node 型別：本檔由 tsconfig.node.json 檢查，tsconfig.app.json 排除（映像建置只複製 frontend/，不能在型別檢查時匯入 backend 的檔案）
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { mentionDisplay, mentionQuery, parseMentions, plainText, serializeMention } from './mention.ts'

// 與後端 internal/chat 共用同一組案例
type Case = { name: string; input: string; mentions: { text: string; food_id: string }[]; plain: string }
const shared = JSON.parse(
  readFileSync(fileURLToPath(new URL('../../../backend/internal/chat/testdata/mentions.json', import.meta.url)), 'utf8'),
) as { cases: Case[] }

describe('共用案例', () => {
  for (const c of shared.cases) {
    it(`parseMentions：${c.name}`, () => {
      const segs = parseMentions(c.input)
      const got = segs
        .filter((seg) => 'foodId' in seg)
        .map((seg) => ({ text: seg.text, food_id: (seg as { foodId: string }).foodId }))
      expect(got).toEqual(c.mentions)
      // 片段接回去等於把標記換成顯示文字
      expect(segs.map((seg) => seg.text).join('')).toBe(c.plain)
    })
    it(`plainText：${c.name}`, () => {
      expect(plainText(c.input)).toBe(c.plain)
    })
  }
})

describe('serializeMention', () => {
  it('serializeMention escapes brackets and newlines', () => {
    expect(serializeMention('燕麥[原味]', 'id')).toBe('[燕麥［原味］](food:id)')
    expect(serializeMention('無糖\n豆漿', 'id')).toBe('[無糖 豆漿](food:id)')
  })
  it('顯示文字最多 100 字（以字元計）', () => {
    const out = serializeMention('豆'.repeat(120), 'id')
    expect(out).toBe(`[${'豆'.repeat(100)}](food:id)`)
  })
})

describe('mentionQuery', () => {
  it('游標前同一行最後一個 @ 之後為關鍵字', () => {
    const s = '早餐一杯@統一豆'
    expect(mentionQuery(s, s.length)).toEqual({ start: 4, query: '統一豆' })
  })
  it('只打 @ 不觸發', () => {
    expect(mentionQuery('@', 1)).toBeNull()
  })
  it('@ 到游標之間有空白不觸發', () => {
    expect(mentionQuery('@a b', 4)).toBeNull()
  })
  it('超過 20 字不觸發', () => {
    const s = '@' + '豆'.repeat(21)
    expect(mentionQuery(s, s.length)).toBeNull()
    const ok = '@' + '豆'.repeat(20)
    expect(mentionQuery(ok, ok.length)?.query).toBe('豆'.repeat(20))
  })
  it('只看游標之前的文字', () => {
    expect(mentionQuery('@豆漿 加糖', 3)).toEqual({ start: 0, query: '豆漿' })
    expect(mentionQuery('@豆漿 加糖', 6)).toBeNull()
  })
  it('換行後的文字不屬於前一行的 @', () => {
    expect(mentionQuery('@豆\n漿', 4)).toBeNull()
  })
  it('沒有 @ 時為 null', () => {
    expect(mentionQuery('豆漿', 2)).toBeNull()
  })
})

describe('mentionDisplay', () => {
  it('名稱 · 品牌；沒有品牌只有名稱', () => {
    expect(mentionDisplay({ name: '無糖豆漿', brand: '統一' })).toBe('無糖豆漿 · 統一')
    expect(mentionDisplay({ name: '豆漿', brand: '' })).toBe('豆漿')
    expect(mentionDisplay({ name: '豆漿' })).toBe('豆漿')
  })
})
