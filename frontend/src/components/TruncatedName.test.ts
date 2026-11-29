import { describe, it, expect, afterEach } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import TruncatedName from './TruncatedName.vue'

let wrapper: VueWrapper | null = null
let clicks = 0

// 父元素帶 @click，用來驗證事件是否往上傳
function setup(text: string, scrollWidth: number, clientWidth: number, rect?: object) {
  clicks = 0
  const Parent = defineComponent({
    render: () => h('div', { class: 'parent', onClick: () => clicks++ }, [h(TruncatedName, { text })]),
  })
  wrapper = mount(Parent, { attachTo: document.body })
  const el = wrapper.find('[data-testid="truncated-name"]').element as HTMLElement
  Object.defineProperty(el, 'scrollWidth', { configurable: true, value: scrollWidth })
  Object.defineProperty(el, 'clientWidth', { configurable: true, value: clientWidth })
  if (rect) el.getBoundingClientRect = () => rect as DOMRect
  return el
}
const tip = () => document.querySelector('[role="tooltip"]') as HTMLElement | null
const tick = () => new Promise((r) => setTimeout(r, 0))

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  document.body.innerHTML = ''
})

describe('TruncatedName', () => {
  it('沒被截斷：點擊不出現提示框，事件往上傳給父層', async () => {
    const el = setup('短名', 100, 100)
    el.click()
    await tick()
    expect(clicks).toBe(1)
    expect(tip()).toBeNull()
  })

  it('被截斷：點擊顯示全名提示框，事件不往上傳', async () => {
    const el = setup('很長很長的名稱', 200, 100)
    el.click()
    await tick()
    expect(tip()?.textContent).toBe('很長很長的名稱')
    expect(clicks).toBe(0)
  })

  it('提示框開著時點其他地方關閉', async () => {
    const el = setup('很長很長的名稱', 200, 100)
    el.click()
    await tick()
    expect(tip()).not.toBeNull()
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await tick()
    expect(tip()).toBeNull()
  })

  it('量寬度等待期間已關閉：不再顯示提示框', async () => {
    const el = setup('很長很長的名稱', 200, 100)
    el.click()
    window.dispatchEvent(new Event('scroll'))
    await tick()
    expect(tip()).toBeNull()
  })

  it('提示框開著時捲動（表格或頁面）關閉', async () => {
    const el = setup('很長很長的名稱', 200, 100)
    el.click()
    await tick()
    window.dispatchEvent(new Event('scroll'))
    await tick()
    expect(tip()).toBeNull()

    el.click()
    await tick()
    expect(tip()).not.toBeNull()
    // 表格捲動不冒泡，要靠 capture 才收得到
    wrapper!.find('.parent').element.dispatchEvent(new Event('scroll'))
    await tick()
    expect(tip()).toBeNull()
  })

  describe('位置夾限', () => {
    const origWidth = window.innerWidth
    afterEach(() => {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: origWidth })
      delete (HTMLElement.prototype as any).offsetWidth
    })
    function mock() {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: 375 })
      Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 200 })
    }

    it('提示框不超出畫面右側 16px', async () => {
      const el = setup('很長很長的名稱', 200, 100, { left: 300, bottom: 40, width: 80 })
      mock()
      el.click()
      await tick()
      await tick()
      expect(tip()?.style.left).toBe('159px')
      expect(tip()?.style.top).toBe('44px')
    })

    it('提示框不超出畫面左側 16px', async () => {
      const el = setup('很長很長的名稱', 200, 100, { left: 4, bottom: 40, width: 80 })
      mock()
      el.click()
      await tick()
      await tick()
      expect(tip()?.style.left).toBe('16px')
    })
  })
})
