import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it } from 'vitest'
import { moduleTab } from '../lib/moduleTab'
import ModuleSwitch from './ModuleSwitch.vue'

beforeEach(() => {
  moduleTab.value = 'finance'
})

describe('ModuleSwitch', () => {
  it('點「飲食」切換並更新 aria-pressed', async () => {
    const w = mount(ModuleSwitch)
    const [fin, diet] = w.findAll('button')
    expect(fin.text()).toBe('財務')
    expect(fin.attributes('aria-pressed')).toBe('true')
    await diet.trigger('click')
    expect(moduleTab.value).toBe('diet')
    expect(diet.attributes('aria-pressed')).toBe('true')
    expect(fin.attributes('aria-pressed')).toBe('false')
  })
})
