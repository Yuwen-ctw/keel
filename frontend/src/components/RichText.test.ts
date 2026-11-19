import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import RichText from './RichText.vue'

describe('RichText', () => {
  it('粗體與條列', () => {
    const w = mount(RichText, { props: { text: '**粗**\n- a\n- b' } })
    expect(w.find('strong').text()).toBe('粗')
    expect(w.findAll('li').map((l) => l.text())).toEqual(['a', 'b'])
    expect(w.find('ul').exists()).toBe(true)
  })

  it('有序條列與段落、換行', () => {
    const w = mount(RichText, { props: { text: '第一行\n第二行\n\n1. x\n2. y' } })
    expect(w.findAll('p')).toHaveLength(1)
    expect(w.find('p').findAll('br')).toHaveLength(1)
    expect(w.find('ol').findAll('li')).toHaveLength(2)
  })

  it('HTML、連結、圖片全部以文字顯示，不產生 a、img、script', () => {
    const text =
      '<img src=x onerror=alert(1)> [點我](https://evil) ![](https://evil/x.png) <script>1</script>'
    const w = mount(RichText, { props: { text } })
    expect(w.element.querySelector('a')).toBeNull()
    expect(w.element.querySelector('img')).toBeNull()
    expect(w.element.querySelector('script')).toBeNull()
    expect(w.text()).toContain('<img src=x onerror=alert(1)>')
    expect(w.text()).toContain('[點我](https://evil)')
    expect(w.text()).toContain('<script>1</script>')
  })
})
