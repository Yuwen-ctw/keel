import { afterEach, describe, expect, it, vi } from 'vitest'
import { bootDone, bootFail, markBoot } from './boot'

describe('boot', () => {
  afterEach(() => {
    delete window.keelBoot
  })

  it('沒有 keelBoot 時不出錯', () => {
    expect(() => markBoot('route')).not.toThrow()
    expect(() => bootDone()).not.toThrow()
    expect(() => bootFail('x')).not.toThrow()
  })

  it('有 keelBoot 時轉呼叫', () => {
    const k = { mark: vi.fn(), done: vi.fn(), fail: vi.fn() }
    window.keelBoot = k
    markBoot('auth-restore')
    bootDone()
    bootFail('壞了')
    expect(k.mark).toHaveBeenCalledWith('auth-restore')
    expect(k.done).toHaveBeenCalledTimes(1)
    expect(k.fail).toHaveBeenCalledWith('壞了')
  })
})
