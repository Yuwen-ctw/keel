import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import ComposerMenu from './ComposerMenu.vue'

describe('ComposerMenu', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  function make(props: Partial<{ model: string; cameraDisabled: boolean; modelDisabled: boolean }> = {}) {
    return mount(ComposerMenu, {
      props: { model: 'gemini-a', cameraDisabled: false, modelDisabled: false, ...props },
      attachTo: document.body,
    })
  }

  it('預設收合，只有 ＋ 按鈕', () => {
    const w = make()
    const btn = w.find('button[aria-label="更多功能"]')
    expect(btn.attributes('aria-expanded')).toBe('false')
    expect(w.find('[role="menu"]').exists()).toBe(false)
  })

  it('點 ＋ 展開兩列並變成 ×，模型列顯示目前模型', async () => {
    const w = make()
    await w.find('button[aria-label="更多功能"]').trigger('click')
    const btn = w.find('button[aria-label="收合"]')
    expect(btn.attributes('aria-expanded')).toBe('true')
    const items = w.findAll('[role="menuitem"]')
    expect(items.map((i) => i.text())).toEqual(['相機／圖片', '模型gemini-a'])
  })

  it('點選單外收合', async () => {
    const w = make()
    await w.find('button[aria-label="更多功能"]').trigger('click')
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await w.vm.$nextTick()
    expect(w.find('[role="menu"]').exists()).toBe(false)
  })

  it('點 × 收合', async () => {
    const w = make()
    await w.find('button[aria-label="更多功能"]').trigger('click')
    await w.find('button[aria-label="收合"]').trigger('click')
    expect(w.find('[role="menu"]').exists()).toBe(false)
  })

  it('點相機列 emit camera 並收合', async () => {
    const w = make()
    await w.find('button[aria-label="更多功能"]').trigger('click')
    await w.findAll('[role="menuitem"]')[0].trigger('click')
    expect(w.emitted('camera')).toHaveLength(1)
    expect(w.find('[role="menu"]').exists()).toBe(false)
  })

  it('點模型列 emit model 並收合', async () => {
    const w = make()
    await w.find('button[aria-label="更多功能"]').trigger('click')
    await w.findAll('[role="menuitem"]')[1].trigger('click')
    expect(w.emitted('model')).toHaveLength(1)
    expect(w.find('[role="menu"]').exists()).toBe(false)
  })

  it('modelDisabled 時模型列停用、cameraDisabled 時相機列停用', async () => {
    const w = make({ modelDisabled: true, cameraDisabled: true })
    await w.find('button[aria-label="更多功能"]').trigger('click')
    const items = w.findAll('[role="menuitem"]')
    expect(items[0].attributes('disabled')).toBeDefined()
    expect(items[1].attributes('disabled')).toBeDefined()
    await items[1].trigger('click')
    expect(w.emitted('model')).toBeUndefined()
  })
})
