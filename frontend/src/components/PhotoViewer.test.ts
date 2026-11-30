import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, ref } from 'vue'

const urls: Record<string, string | null> = {}
vi.mock('../lib/attachmentUrls', () => ({
  acquireAttachment: vi.fn((id: string) => ({ url: ref(urls[id] ?? null), failed: ref(false) })),
  releaseAttachment: vi.fn(),
}))

import { acquireAttachment, releaseAttachment } from '../lib/attachmentUrls'
import PhotoViewer from './PhotoViewer.vue'

function open(ids: string[], index: number | null) {
  return mount(PhotoViewer, { props: { ids, index }, attachTo: document.body })
}
const q = (sel: string) => document.querySelector(sel) as HTMLElement | null
const byLabel = (label: string) => q(`[aria-label="${label}"]`)

describe('PhotoViewer', () => {
  beforeEach(() => {
    urls.a = 'blob:a'
    urls.b = 'blob:b'
    urls.c = 'blob:c'
    vi.mocked(acquireAttachment).mockClear()
    vi.mocked(releaseAttachment).mockClear()
  })
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('index 為 null 時不顯示', () => {
    open(['a'], null)
    expect(q('[role="dialog"]')).toBeNull()
  })

  it('顯示目前照片與位置', () => {
    open(['a', 'b', 'c'], 1)
    expect(q('[role="dialog"]')?.getAttribute('aria-modal')).toBe('true')
    expect(q('.photo')?.getAttribute('src')).toBe('blob:b')
    expect(q('.pos')?.textContent).toBe('2 / 3')
  })

  it('單張不顯示箭頭與位置', () => {
    open(['a'], 0)
    expect(byLabel('上一張')).toBeNull()
    expect(byLabel('下一張')).toBeNull()
    expect(q('.pos')).toBeNull()
  })

  it('第一張沒有上一張、最後一張沒有下一張', async () => {
    const w = open(['a', 'b', 'c'], 0)
    expect(byLabel('上一張')).toBeNull()
    await w.setProps({ index: 2 })
    expect(byLabel('下一張')).toBeNull()
  })

  it('點箭頭與方向鍵切換', () => {
    const w = open(['a', 'b', 'c'], 1)
    byLabel('下一張')!.click()
    q('.viewer')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }))
    expect(w.emitted('update:index')).toEqual([[2], [0]])
  })

  it('最後一張按右方向鍵不循環', () => {
    const w = open(['a', 'b'], 1)
    q('.viewer')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    expect(w.emitted('update:index')).toBeUndefined()
  })

  it('點關閉、點背景、按 Esc 都關閉；點圖片不關閉', () => {
    const w = open(['a'], 0)
    q('.photo')!.click()
    expect(w.emitted('update:index')).toBeUndefined()
    byLabel('關閉')!.click()
    q('.viewer')!.click()
    q('.viewer')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(w.emitted('update:index')).toEqual([[null], [null], [null]])
  })

  it('向左滑動切到下一張，位移太小不切換', () => {
    const w = open(['a', 'b'], 0)
    const v = q('.viewer')!
    v.dispatchEvent(new PointerEvent('pointerdown', { clientX: 200, clientY: 100, bubbles: true }))
    v.dispatchEvent(new PointerEvent('pointerup', { clientX: 170, clientY: 100, bubbles: true }))
    expect(w.emitted('update:index')).toBeUndefined()
    v.dispatchEvent(new PointerEvent('pointerdown', { clientX: 200, clientY: 100, bubbles: true }))
    v.dispatchEvent(new PointerEvent('pointerup', { clientX: 100, clientY: 100, bubbles: true }))
    expect(w.emitted('update:index')).toEqual([[1]])
  })

  it('滑動後的 click 不關閉', () => {
    const w = open(['a', 'b'], 0)
    const v = q('.viewer')!
    v.dispatchEvent(new PointerEvent('pointerdown', { clientX: 200, clientY: 100, bubbles: true }))
    v.dispatchEvent(new PointerEvent('pointerup', { clientX: 100, clientY: 100, bubbles: true }))
    v.click()
    expect(w.emitted('update:index')).toEqual([[1]])
  })

  it('照片還沒載入時顯示佔位', () => {
    urls.a = null
    open(['a'], 0)
    expect(q('.photo')).toBeNull()
    expect(q('.ph')).not.toBeNull()
  })

  it('開啟時焦點在關閉按鈕，關閉後回到原本的元素', async () => {
    const opener = document.createElement('button')
    document.body.appendChild(opener)
    opener.focus()
    const w = open(['a'], null)
    await w.setProps({ index: 0 })
    await nextTick()
    expect(document.activeElement).toBe(byLabel('關閉'))
    await w.setProps({ index: null })
    await nextTick()
    expect(document.activeElement).toBe(opener)
  })

  it('開啟時引用整組照片，關閉時釋放', async () => {
    const w = open(['a', 'b'], 0)
    expect(vi.mocked(acquireAttachment).mock.calls.map((c) => c[0])).toEqual(['a', 'b'])
    await w.setProps({ index: null })
    expect(vi.mocked(releaseAttachment).mock.calls.map((c) => c[0])).toEqual(['a', 'b'])
  })

  it('卸載時釋放引用', () => {
    const w = open(['a'], 0)
    w.unmount()
    expect(releaseAttachment).toHaveBeenCalledWith('a')
  })
})
