import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./diet', () => ({ getFood: vi.fn() }))
import { getFood } from './diet'
import { cachedFood, loadFood } from './foodCache'

const mocked = vi.mocked(getFood)
beforeEach(() => {
  mocked.mockReset()
})

describe('foodCache', () => {
  it('requests each id only once', async () => {
    mocked.mockResolvedValue({ id: 'f1', name: '豆漿' } as never)
    expect(cachedFood('f1')).toBeUndefined()
    const [a, b] = await Promise.all([loadFood('f1'), loadFood('f1')])
    await loadFood('f1')
    expect(a?.name).toBe('豆漿')
    expect(b).toBe(a)
    expect(mocked).toHaveBeenCalledTimes(1)
    expect(cachedFood('f1')?.name).toBe('豆漿')
  })
  it('failure resolves null and is cached', async () => {
    mocked.mockImplementation(async () => {
      throw new Error('boom')
    })
    expect(await loadFood('f2')).toBeNull()
    expect(cachedFood('f2')).toBeNull()
    await loadFood('f2')
    expect(mocked).toHaveBeenCalledTimes(1)
  })
})
