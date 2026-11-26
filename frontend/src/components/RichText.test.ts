import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import RichText from './RichText.vue'

const render = (text: string) => mount(RichText, { props: { text } })

describe('RichText', () => {
  it('粗體與條列', () => {
    const w = render('**粗**\n\n- a\n- b')
    expect(w.find('strong').text()).toBe('粗')
    expect(w.findAll('li').map((l) => l.text())).toEqual(['a', 'b'])
    expect(w.find('ul').exists()).toBe(true)
  })

  it('有序條列與段落、單一換行保留為換行', () => {
    const w = render('第一行\n第二行\n\n1. x\n2. y')
    expect(w.findAll('p')).toHaveLength(1)
    expect(w.find('p').findAll('br')).toHaveLength(1)
    expect(w.find('ol').findAll('li')).toHaveLength(2)
  })

  it('標題、斜體、刪除線、行內程式碼與程式碼區塊', () => {
    const w = render('## 本月摘要\n\n*斜* ~~刪~~ `code`\n\n```\nx = 1\n```')
    expect(w.find('h2').text()).toBe('本月摘要')
    expect(w.find('em').text()).toBe('斜')
    expect(w.find('s').text()).toBe('刪')
    expect(w.find('p code').text()).toBe('code')
    expect(w.find('pre code').element.textContent).toBe('x = 1\n')
  })

  it('表格', () => {
    const w = render('| 分類 | 金額 |\n|---|---:|\n| 伙食 | 1,200 |\n| 交通 | 300 |')
    expect(w.findAll('th').map((t) => t.text())).toEqual(['分類', '金額'])
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(w.findAll('td')[1].attributes('style')).toContain('right')
  })

  it('HTML、連結、圖片全部以文字顯示，不產生 a、img、script', () => {
    const text =
      '<img src=x onerror=alert(1)> [點我](https://evil) ![](https://evil/x.png) https://evil.example <script>1</script>'
    const w = render(text)
    expect(w.element.querySelector('a')).toBeNull()
    expect(w.element.querySelector('img')).toBeNull()
    expect(w.element.querySelector('script')).toBeNull()
    expect(w.text()).toContain('<img src=x onerror=alert(1)>')
    expect(w.text()).toContain('[點我](https://evil)')
    expect(w.text()).toContain('![](https://evil/x.png)')
    expect(w.text()).toContain('<script>1</script>')
  })

  it('HTML 區塊也以文字顯示', () => {
    const w = render('<div onclick="x()">hi</div>\n\n<iframe src="https://evil"></iframe>')
    expect(w.element.querySelector('div')).toBeNull()
    expect(w.element.querySelector('iframe')).toBeNull()
    expect(w.text()).toContain('<iframe src="https://evil"></iframe>')
  })
})
