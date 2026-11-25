import { afterEach, describe, expect, it, vi } from 'vitest'
import { compressImage, fitDimensions, JPEG_QUALITY, MAX_PIXELS } from './compressImage'

describe('fitDimensions', () => {
  it('未超過上限時不放大', () => {
    expect(fitDimensions(1000, 1000)).toEqual({ width: 1000, height: 1000 })
  })

  it('剛好等於上限時不縮小', () => {
    expect(fitDimensions(2000, 2000)).toEqual({ width: 2000, height: 2000 })
  })

  it('超過上限時等比例縮小', () => {
    const { width, height } = fitDimensions(4000, 3000)
    expect(width * height).toBeLessThanOrEqual(MAX_PIXELS)
    expect(Math.abs(width / height - 4 / 3)).toBeLessThan(0.01)
  })

  it('長截圖縮小後仍是直的', () => {
    const { width, height } = fitDimensions(1170, 6000)
    expect(width * height).toBeLessThanOrEqual(MAX_PIXELS)
    expect(height).toBeGreaterThan(width)
  })

  it('取整後不超過上限', () => {
    const { width, height } = fitDimensions(4001, 1000)
    expect(width * height).toBeLessThanOrEqual(MAX_PIXELS)
  })
})

describe('compressImage', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  // mockCanvas 讓 document.createElement('canvas') 回傳假的 canvas，並記錄 2D context 的呼叫順序。
  function mockCanvas(blob: Blob | null) {
    const calls: string[] = []
    const ctx = {
      set fillStyle(v: string) {
        calls.push(`fillStyle=${v}`)
      },
      fillRect: () => calls.push('fillRect'),
      drawImage: () => calls.push('drawImage'),
    }
    const toBlob = vi.fn((cb: (b: Blob | null) => void) => cb(blob))
    const canvas = { width: 0, height: 0, getContext: () => ctx, toBlob }
    const orig = document.createElement.bind(document)
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) =>
      tag === 'canvas' ? canvas : orig(tag)) as typeof document.createElement)
    return { calls, toBlob }
  }

  function stubBitmap() {
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width: 100, height: 50, close: () => {} })))
  }

  const png = () => new File([new Uint8Array([1, 2, 3])], 'receipt.png', { type: 'image/png' })

  it('解碼失敗時回傳原檔', async () => {
    vi.stubGlobal('createImageBitmap', vi.fn(async () => Promise.reject(new Error('decode'))))
    const f = png()
    expect(await compressImage(f)).toBe(f)
  })

  it('toBlob 回傳 null 時回傳原檔', async () => {
    stubBitmap()
    mockCanvas(null)
    const f = png()
    expect(await compressImage(f)).toBe(f)
  })

  it('輸出 JPEG 並改副檔名', async () => {
    stubBitmap()
    const { toBlob } = mockCanvas(new Blob([new Uint8Array([9])], { type: 'image/jpeg' }))
    const out = await compressImage(png())
    expect(out.name).toBe('receipt.jpg')
    expect(out.type).toBe('image/jpeg')
    expect(toBlob).toHaveBeenCalledWith(expect.any(Function), 'image/jpeg', JPEG_QUALITY)
  })

  it('先填白底再畫圖', async () => {
    stubBitmap()
    const { calls } = mockCanvas(new Blob([new Uint8Array([9])], { type: 'image/jpeg' }))
    await compressImage(png())
    const fill = calls.findIndex((c) => c === 'fillStyle=#fff' || c === 'fillStyle=#ffffff')
    expect(fill).toBeGreaterThanOrEqual(0)
    expect(calls.indexOf('fillRect')).toBeGreaterThan(fill)
    expect(calls.indexOf('drawImage')).toBeGreaterThan(calls.indexOf('fillRect'))
  })
})

describe('compressImage 相容性與品質', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function mockCanvasCtx() {
    const calls: string[] = []
    const ctx = {
      set fillStyle(_v: string) {},
      set imageSmoothingEnabled(v: boolean) {
        calls.push(`smoothing=${v}`)
      },
      set imageSmoothingQuality(v: string) {
        calls.push(`quality=${v}`)
      },
      fillRect: () => {},
      drawImage: () => calls.push('drawImage'),
    }
    const canvas = {
      width: 0,
      height: 0,
      getContext: () => ctx,
      toBlob: (cb: (b: Blob | null) => void) => cb(new Blob([new Uint8Array([9])], { type: 'image/jpeg' })),
    }
    const orig = document.createElement.bind(document)
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) =>
      tag === 'canvas' ? canvas : orig(tag)) as typeof document.createElement)
    return calls
  }

  const png = () => new File([new Uint8Array([1])], 'a.png', { type: 'image/png' })

  it('不支援 imageOrientation 時不帶選項重試', async () => {
    const bitmap = { width: 10, height: 10, close: () => {} }
    const cib = vi
      .fn()
      .mockRejectedValueOnce(new TypeError('bad enum'))
      .mockResolvedValueOnce(bitmap)
    vi.stubGlobal('createImageBitmap', cib)
    mockCanvasCtx()
    const out = await compressImage(png())
    expect(out.type).toBe('image/jpeg')
    expect(cib).toHaveBeenCalledTimes(2)
    expect(cib.mock.calls[1]).toHaveLength(1)
  })

  it('非圖片直接回傳原檔', async () => {
    const cib = vi.fn()
    vi.stubGlobal('createImageBitmap', cib)
    const pdf = new File([new Uint8Array([1])], 'a.pdf', { type: 'application/pdf' })
    expect(await compressImage(pdf)).toBe(pdf)
    expect(cib).not.toHaveBeenCalled()
  })

  it('使用高品質縮放', async () => {
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width: 10, height: 10, close: () => {} })))
    const calls = mockCanvasCtx()
    await compressImage(png())
    const q = calls.indexOf('quality=high')
    expect(q).toBeGreaterThanOrEqual(0)
    expect(calls).toContain('smoothing=true')
    expect(calls.indexOf('drawImage')).toBeGreaterThan(q)
  })
})
