import { afterEach, describe, expect, it, vi } from 'vitest'
import { bootDone, markBoot } from './boot'

type W = { keelBoot?: { mark: (s: string) => void; done: () => void } }

describe('boot', () => {
  afterEach(() => {
    delete (window as W).keelBoot
  })

  it('沒有 keelBoot 時不出錯', () => {
    expect(() => markBoot('route')).not.toThrow()
    expect(() => bootDone()).not.toThrow()
  })

  it('有 keelBoot 時轉呼叫', () => {
    const k = { mark: vi.fn(), done: vi.fn() }
    ;(window as W).keelBoot = k
    markBoot('auth-restore')
    bootDone()
    expect(k.mark).toHaveBeenCalledWith('auth-restore')
    expect(k.done).toHaveBeenCalledTimes(1)
  })
})
