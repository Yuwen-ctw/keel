import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import ReapplyPrompt from './ReapplyPrompt.vue'
import { reapplyState, requestReapply, resetReapplyQueue } from '../lib/reapplyQueue'

afterEach(() => {
  resetReapplyQueue()
  document.body.innerHTML = ''
})

describe('ReapplyPrompt', () => {
  it('詢問中卸載（例如登入失效）後重新掛載：新的請求仍會詢問', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => ({ entries: path.includes('f1') ? 2 : 3 }))
    const first = mount(ReapplyPrompt, { attachTo: document.body })
    void requestReapply(['f1'])
    await flushPromises()
    expect(document.body.textContent).toContain('共有 2 筆紀錄')
    first.unmount()
    expect(reapplyState.current).toBeNull()

    const second = mount(ReapplyPrompt, { attachTo: document.body })
    void requestReapply(['f2'])
    await flushPromises()
    expect(document.body.textContent).toContain('共有 3 筆紀錄')
    second.unmount()
  })
})
