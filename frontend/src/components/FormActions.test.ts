import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import FormActions from './FormActions.vue'

describe('FormActions', () => {
  it('有錯誤時顯示於 alert，空字串不顯示', () => {
    expect(mount(FormActions, { props: { error: '分類已封存' } }).find('[role="alert"]').text()).toBe('分類已封存')
    expect(mount(FormActions, { props: { error: '' } }).find('[role="alert"]').exists()).toBe(false)
  })

  it('儲存中：儲存按鈕停用並顯示「儲存中…」', () => {
    const w = mount(FormActions, { props: { saving: true } })
    const submit = w.find('button[type="submit"]')
    expect(submit.attributes('disabled')).toBeDefined()
    expect(submit.text()).toBe('儲存中…')
    expect(mount(FormActions).find('button[type="submit"]').text()).toBe('儲存')
  })

  it('按取消 emit cancel，extra 插槽會顯示', async () => {
    const w = mount(FormActions, { slots: { extra: '<button type="button" class="x">作廢</button>' } })
    expect(w.find('.x').text()).toBe('作廢')
    await w.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
  })
})

describe('FormActions 儲存中', () => {
  it('取消按鈕停用', () => {
    const w = mount(FormActions, { props: { saving: true } })
    expect(w.findAll('button').find((b) => b.text() === '取消')!.attributes('disabled')).toBeDefined()
  })
})
