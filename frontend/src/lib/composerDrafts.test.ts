import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

vi.mock('./auth', async () => {
  const { ref } = await import('vue')
  return { currentUser: ref<{ uid: string; email: string } | null>(null) }
})

import { currentUser } from './auth'

import {
  DRAFT_TTL_MS,
  addDraftAttachment,
  beginUpload,
  clearAllDrafts,
  clearDraft,
  endUpload,
  initComposerDrafts,
  loadDraft,
  onDraftAttachmentAdded,
  removeDraftAttachment,
  saveText,
  sweepDrafts,
  uploadingAny,
  uploadingFor,
} from './composerDrafts'

const HOUR = 60 * 60 * 1000
const NOW = Date.parse('2026-12-01T12:00:00Z')
const raw = (uid: string) => JSON.parse(localStorage.getItem(`keel:composer:${uid}`) ?? 'null')

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
  localStorage.clear()
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('composerDrafts', () => {
  it('過期時間為 24 小時', () => {
    expect(DRAFT_TTL_MS).toBe(24 * HOUR)
  })

  it('saveText 後 loadDraft 取回文字，鍵為 keel:composer:<uid>', () => {
    saveText('u1', 'c1', '午餐 120 ')
    expect(loadDraft('u1', 'c1')).toEqual({ text: '午餐 120 ', attachments: [], updatedAt: NOW })
    expect(raw('u1').c1.text).toBe('午餐 120 ')
  })

  it('不同對話、不同使用者互不影響', () => {
    saveText('u1', 'c1', 'A')
    saveText('u1', 'c2', 'B')
    saveText('u2', 'c1', 'C')
    expect(loadDraft('u1', 'c1')?.text).toBe('A')
    expect(loadDraft('u1', 'c2')?.text).toBe('B')
    expect(loadDraft('u2', 'c1')?.text).toBe('C')
  })

  it('附件加入、移除並記錄加入時間', () => {
    addDraftAttachment('u1', 'c1', 'a1')
    vi.setSystemTime(NOW + 1000)
    addDraftAttachment('u1', 'c1', 'a2')
    expect(loadDraft('u1', 'c1')?.attachments).toEqual([
      { id: 'a1', addedAt: NOW },
      { id: 'a2', addedAt: NOW + 1000 },
    ])
    removeDraftAttachment('u1', 'c1', 'a1')
    expect(loadDraft('u1', 'c1')?.attachments.map((a) => a.id)).toEqual(['a2'])
  })

  it('updatedAt 超過 24 小時：loadDraft 回 null，localStorage 沒有該項目', () => {
    saveText('u1', 'c1', '舊的')
    vi.setSystemTime(NOW + 24 * HOUR + 1)
    expect(loadDraft('u1', 'c1')).toBeNull()
    expect(raw('u1')?.c1).toBeUndefined()
  })

  it('文字 20 小時前、附件 25 小時前：保留文字、移除附件', () => {
    addDraftAttachment('u1', 'c1', 'a1')
    vi.setSystemTime(NOW + 5 * HOUR)
    saveText('u1', 'c1', '還在打')
    vi.setSystemTime(NOW + 25 * HOUR)
    expect(loadDraft('u1', 'c1')).toEqual({ text: '還在打', attachments: [], updatedAt: NOW + 5 * HOUR })
  })

  it('只剩過期附件且沒有文字：整筆刪除', () => {
    addDraftAttachment('u1', 'c1', 'a1')
    vi.setSystemTime(NOW + 23 * HOUR)
    saveText('u1', 'c1', '')
    vi.setSystemTime(NOW + 25 * HOUR)
    expect(loadDraft('u1', 'c1')).toBeNull()
    expect(raw('u1')?.c1).toBeUndefined()
  })

  it('saveText 空字串且沒有附件：刪除項目', () => {
    saveText('u1', 'c1', 'A')
    saveText('u1', 'c1', '')
    expect(raw('u1')?.c1).toBeUndefined()
    expect(loadDraft('u1', 'c1')).toBeNull()
  })

  it('clearDraft 只刪除該對話', () => {
    saveText('u1', 'c1', 'A')
    saveText('u1', 'c2', 'B')
    clearDraft('u1', 'c1')
    expect(loadDraft('u1', 'c1')).toBeNull()
    expect(loadDraft('u1', 'c2')?.text).toBe('B')
  })

  it('sweepDrafts 刪除過期項目、保留未過期項目', () => {
    saveText('u1', 'old', '舊')
    vi.setSystemTime(NOW + 10 * HOUR)
    saveText('u1', 'new', '新')
    vi.setSystemTime(NOW + 25 * HOUR)
    sweepDrafts('u1')
    expect(Object.keys(raw('u1'))).toEqual(['new'])
  })

  it('clearAllDrafts 刪除整個鍵', () => {
    saveText('u1', 'c1', 'A')
    clearAllDrafts('u1')
    expect(localStorage.getItem('keel:composer:u1')).toBeNull()
  })

  it('localStorage 丟例外：loadDraft 回 null、寫入不丟例外', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    expect(loadDraft('u1', 'c1')).toBeNull()
    expect(() => saveText('u1', 'c1', 'A')).not.toThrow()
    expect(() => addDraftAttachment('u1', 'c1', 'a1')).not.toThrow()
    expect(() => sweepDrafts('u1')).not.toThrow()
  })

  it('項目格式不對（缺 attachments、text 不是字串、附件格式錯）時移除該項，不丟例外', () => {
    localStorage.setItem(
      'keel:composer:u1',
      JSON.stringify({
        a: { text: 'x', updatedAt: NOW },
        b: { text: 5, attachments: [], updatedAt: NOW },
        c: { text: 'y', attachments: [{ id: 1 }], updatedAt: NOW },
        d: { text: 'ok', attachments: [], updatedAt: NOW },
      }),
    )
    expect(() => sweepDrafts('u1')).not.toThrow()
    expect(loadDraft('u1', 'a')).toBeNull()
    expect(loadDraft('u1', 'b')).toBeNull()
    expect(loadDraft('u1', 'c')).toBeNull()
    expect(loadDraft('u1', 'd')?.text).toBe('ok')
  })

  it('JSON 損毀：loadDraft 回 null', () => {
    localStorage.setItem('keel:composer:u1', '{壞掉')
    expect(loadDraft('u1', 'c1')).toBeNull()
  })

  it('對話 ID 為 __proto__ 等物件內建名稱：當一般對話存取，不改動 Object.prototype', () => {
    for (const id of ['__proto__', 'constructor', 'toString']) {
      saveText('u1', id, `草稿 ${id}`)
      addDraftAttachment('u1', id, 'a1')
      removeDraftAttachment('u1', id, 'a1')
      expect(loadDraft('u1', id)?.text).toBe(`草稿 ${id}`)
    }
    expect(Object.keys(raw('u1')).sort()).toEqual(['__proto__', 'constructor', 'toString'])
    const probe = {} as Record<string, unknown>
    expect(probe.text).toBeUndefined()
    expect(probe.attachments).toBeUndefined()
    expect(probe.updatedAt).toBeUndefined()
    clearDraft('u1', '__proto__')
    expect(loadDraft('u1', '__proto__')).toBeNull()
    expect(loadDraft('u1', 'constructor')?.text).toBe('草稿 constructor')
  })

  it('沒有草稿時 loadDraft 不把物件內建屬性當成草稿', () => {
    saveText('u1', 'c1', 'A')
    for (const id of ['__proto__', 'constructor', 'toString', 'hasOwnProperty']) {
      expect(loadDraft('u1', id)).toBeNull()
    }
  })

  it('localStorage 裡有 __proto__ 鍵：當一般項目讀出，其他項目不受影響', () => {
    localStorage.setItem(
      'keel:composer:u1',
      '{"__proto__":{"text":"P","attachments":[],"updatedAt":' + NOW + '},"c1":{"text":"A","attachments":[],"updatedAt":' + NOW + '}}',
    )
    expect(loadDraft('u1', '__proto__')?.text).toBe('P')
    expect(loadDraft('u1', 'c1')?.text).toBe('A')
    saveText('u1', 'c2', 'B')
    expect(Object.keys(raw('u1')).sort()).toEqual(['__proto__', 'c1', 'c2'])
  })

  it('beginUpload／endUpload 依對話記錄，改變 uploadingFor 與 uploadingAny', () => {
    expect(uploadingAny.value).toBe(false)
    beginUpload('c1')
    beginUpload('c1')
    beginUpload('c2')
    endUpload('c1')
    expect(uploadingFor('c1')).toBe(true)
    endUpload('c1')
    expect(uploadingFor('c1')).toBe(false)
    expect(uploadingAny.value).toBe(true)
    endUpload('c2')
    expect(uploadingAny.value).toBe(false)
  })

  it('addDraftAttachment 通知訂閱者，取消後不再通知', () => {
    const seen: string[] = []
    const off = onDraftAttachmentAdded((uid, convId, id) => seen.push(`${uid}/${convId}/${id}`))
    addDraftAttachment('u1', 'c1', 'a1')
    off()
    addDraftAttachment('u1', 'c1', 'a2')
    expect(seen).toEqual(['u1/c1/a1'])
  })

  it('initComposerDrafts：uid 由 A 變為 null 或 B 時刪除 A 的鍵；由無到 A 時只清掃過期項目', async () => {
    saveText('A', 'old', '舊')
    vi.setSystemTime(NOW + 10 * HOUR)
    saveText('A', 'new', '新')
    saveText('B', 'c1', 'B 的')
    vi.setSystemTime(NOW + 25 * HOUR)
    initComposerDrafts()
    currentUser.value = { uid: 'A', email: 'a@example.com' }
    await nextTick()
    expect(Object.keys(raw('A'))).toEqual(['new'])
    currentUser.value = { uid: 'B', email: 'b@example.com' }
    await nextTick()
    expect(raw('A')).toBeNull()
    expect(raw('B').c1.text).toBe('B 的')
    currentUser.value = null
    await nextTick()
    expect(raw('B')).toBeNull()
  })
})
