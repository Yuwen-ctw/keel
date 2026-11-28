import { mount } from '@vue/test-utils'
import buttonSrc from './Button.vue?raw'
import cardSrc from './DraftCard.vue?raw'
import { describe, expect, it } from 'vitest'
import Button from './Button.vue'

describe('Button', () => {
  it('標籤不換行：樣式含 white-space: nowrap', () => {
    expect(buttonSrc).toMatch(/\.btn\s*\{[^}]*white-space:\s*nowrap/)
    expect(mount(Button, { slots: { default: '確認入帳' } }).text()).toBe('確認入帳')
  })

  it('DraftCard 動作列：第一顆按鈕不縮到比文字窄', () => {
    expect(cardSrc).toMatch(/\.actions > :first-child\s*\{\s*flex:\s*1 0 auto/)
    expect(cardSrc).toMatch(/\.actions\s*\{[^}]*flex-wrap:\s*wrap/)
  })
})
