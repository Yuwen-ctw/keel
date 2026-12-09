import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./diet', () => ({ getFood: vi.fn() }))
import { getFood } from './diet'
import { cachedFood, forgetFoods, loadFood } from './foodCache'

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

describe('foodCache 重試與失效', () => {
  it('retryFailed 重新讀取先前失敗的食品，成功後更新快取', async () => {
    mocked.mockRejectedValueOnce(new Error('boom'))
    expect(await loadFood('r1')).toBeNull()
    mocked.mockResolvedValueOnce({ id: 'r1', name: '豆漿' } as never)
    expect(await loadFood('r1')).toBeNull()
    expect(mocked).toHaveBeenCalledTimes(1)
    expect((await loadFood('r1', { retryFailed: true }))?.name).toBe('豆漿')
    expect(cachedFood('r1')?.name).toBe('豆漿')
    expect(mocked).toHaveBeenCalledTimes(2)
  })

  it('retryFailed 不重讀已讀到的食品', async () => {
    mocked.mockResolvedValue({ id: 'r2', name: '米漿' } as never)
    await loadFood('r2')
    await loadFood('r2', { retryFailed: true })
    expect(mocked).toHaveBeenCalledTimes(1)
  })

  it('forgetFoods 清除快取：之後讀取取得新內容', async () => {
    mocked.mockResolvedValueOnce({ id: 'r3', name: '舊名' } as never)
    await loadFood('r3')
    forgetFoods(['r3'])
    expect(cachedFood('r3')).toBeUndefined()
    mocked.mockResolvedValueOnce({ id: 'r3', name: '新名' } as never)
    expect((await loadFood('r3'))?.name).toBe('新名')
  })
  it('forgetFoods 之後，清除前送出的讀取結果不寫回快取', async () => {
    let resolveOld: (f: never) => void = () => {}
    mocked.mockReturnValueOnce(new Promise((r) => (resolveOld = r)))
    const old = loadFood('r4')
    forgetFoods(['r4'])
    mocked.mockResolvedValueOnce({ id: 'r4', name: '新名' } as never)
    const fresh = loadFood('r4')
    expect(mocked).toHaveBeenCalledTimes(2)
    resolveOld({ id: 'r4', name: '舊名' } as never)
    expect((await old)?.name).toBe('舊名')
    expect((await fresh)?.name).toBe('新名')
    expect(cachedFood('r4')?.name).toBe('新名')
  })

  it('forgetFoods 之後讀取中的舊結果晚到也不覆蓋', async () => {
    let resolveOld: (f: never) => void = () => {}
    mocked.mockReturnValueOnce(new Promise((r) => (resolveOld = r)))
    const old = loadFood('r5')
    forgetFoods(['r5'])
    resolveOld({ id: 'r5', name: '舊名' } as never)
    await old
    expect(cachedFood('r5')).toBeUndefined()
  })
})
