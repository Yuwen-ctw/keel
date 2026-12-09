import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import code from './bootWatchdog.js?raw'


type Boot = { mark(stage: string): void; done(): void; stage: string }
const boot = () => (window as unknown as { keelBoot: Boot }).keelBoot
const screen = () => document.querySelector<HTMLElement>('.boot-screen')
const text = () => screen()?.textContent ?? ''
const button = (label: string) =>
  [...document.querySelectorAll<HTMLButtonElement>('.boot-screen button')].find((b) => b.textContent === label)

function run() {
  new Function(code)()
}

let assign: ReturnType<typeof vi.fn>
let removers: (() => void)[] = []

beforeEach(() => {
  document.head.innerHTML = ''
  document.body.innerHTML = ''
  vi.useFakeTimers()
  delete (window as unknown as { keelBoot?: Boot }).keelBoot
  assign = vi.fn()
  vi.stubGlobal('location', { ...window.location, assign, reload: vi.fn(), href: 'http://x/overview' })
  // 每次執行腳本都會掛新的監聽；記下並在測試後移除，避免互相影響
  const add = window.addEventListener.bind(window)
  const spy = ((type: string, fn: EventListenerOrEventListenerObject, opts?: boolean | AddEventListenerOptions) => {
    add(type, fn, opts)
    removers.push(() => window.removeEventListener(type, fn, opts))
  }) as typeof window.addEventListener
  vi.spyOn(window, 'addEventListener').mockImplementation(spy)
})

afterEach(() => {
  try {
    boot()?.done()
  } catch {
    // 忽略
  }
  removers.forEach((r) => r())
  removers = []
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function flush() {
  for (let i = 0; i < 50; i++) await Promise.resolve()
}

describe('bootWatchdog.js', () => {
  it('8 秒前不顯示，8 秒後顯示「載入程式」', () => {
    run()
    vi.advanceTimersByTime(7999)
    expect(screen()).toBeNull()
    vi.advanceTimersByTime(1)
    expect(screen()).not.toBeNull()
    expect(text()).toContain('載入程式')
    expect(text()).toContain('8 秒')
  })

  it('mark 後顯示對應步驟', () => {
    run()
    boot().mark('auth-restore')
    vi.advanceTimersByTime(8000)
    expect(text()).toContain('還原登入狀態')
    expect(button('清除登入資料')).toBeTruthy()
    boot().mark('route')
    expect(text()).toContain('載入頁面')
    expect(button('清除登入資料')).toBeUndefined()
  })

  it('已等待秒數每秒更新', () => {
    run()
    vi.advanceTimersByTime(8000)
    vi.advanceTimersByTime(2000)
    expect(text()).toContain('10 秒')
  })

  it('done 移除畫面並停止計時', () => {
    run()
    vi.advanceTimersByTime(8000)
    boot().done()
    expect(screen()).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
    expect(() => boot().done()).not.toThrow()
  })

  it('done 之前的 script 載入錯誤立即顯示', () => {
    run()
    const s = document.createElement('script')
    s.setAttribute('src', '/assets/index-abc.js')
    document.body.appendChild(s)
    s.dispatchEvent(new Event('error'))
    expect(screen()).not.toBeNull()
    expect(text()).toContain('無法載入')
    expect(text()).toContain('/assets/index-abc.js')
  })

  it('done 之後的錯誤不顯示', () => {
    run()
    boot().done()
    window.dispatchEvent(new ErrorEvent('error', { message: 'x' }))
    vi.advanceTimersByTime(10000)
    expect(screen()).toBeNull()
  })

  it('done 之前的執行錯誤顯示訊息，標題改為發生錯誤', () => {
    run()
    window.dispatchEvent(new ErrorEvent('error', { message: 'boom', filename: location.origin + '/assets/index-x.js' }))
    expect(text()).toContain('boom')
    expect(text()).toContain('啟動時發生錯誤')
    expect(text()).not.toContain('啟動時間過長')
  })

  it('其他來源腳本的錯誤不顯示', () => {
    run()
    window.dispatchEvent(new ErrorEvent('error', { message: 'ext', filename: 'safari-web-extension://abc/content.js' }))
    window.dispatchEvent(new ErrorEvent('error', { message: 'Script error.' }))
    expect(screen()).toBeNull()
  })

  it('圖片等非腳本資源的錯誤不顯示', () => {
    run()
    const img = document.createElement('img')
    document.body.appendChild(img)
    img.dispatchEvent(new Event('error'))
    expect(screen()).toBeNull()
  })

  it('未處理的 Promise 拒絕立即顯示訊息', () => {
    run()
    const e = new Event('unhandledrejection') as Event & { reason?: unknown }
    e.reason = new Error('rejected')
    window.dispatchEvent(e)
    expect(text()).toContain('rejected')
  })

  it('沒有訊息的拒絕原因只顯示畫面，不列錯誤', () => {
    run()
    const e = new Event('unhandledrejection') as Event & { reason?: unknown }
    e.reason = undefined
    window.dispatchEvent(e)
    expect(screen()).not.toBeNull()
    expect(text()).not.toContain('undefined')
    expect(text()).not.toContain('錯誤')
  })

  it('fail 立即顯示主程式回報的錯誤', () => {
    run()
    boot().mark('route')
    ;(boot() as Boot & { fail(m: string): void }).fail('頁面錯誤')
    expect(text()).toContain('載入頁面')
    expect(text()).toContain('頁面錯誤')
  })

  it('錯誤先顯示後 8 秒計時到時不會多一個計時器', () => {
    run()
    window.dispatchEvent(new ErrorEvent('error', { message: 'boom' }))
    const count = vi.getTimerCount()
    vi.advanceTimersByTime(8000)
    expect(vi.getTimerCount()).toBe(count - 1)
  })

  it('畫面為 alertdialog，秒數不即時朗讀', () => {
    run()
    vi.advanceTimersByTime(8000)
    expect(screen()!.getAttribute('role')).toBe('alertdialog')
    const title = document.getElementById(screen()!.getAttribute('aria-labelledby')!)
    expect(title?.textContent).toBe('啟動時間過長')
    expect(document.querySelector('[aria-live="off"]')?.textContent).toContain('秒')
  })

  it('說明提示網路較慢時可以再等一下', () => {
    run()
    vi.advanceTimersByTime(8000)
    expect(text()).toContain('網路較慢')
  })

  it('版本取自主程式檔名', () => {
    const s = document.createElement('script')
    s.type = 'module'
    s.setAttribute('src', '/assets/index-Ab12_c.js')
    document.head.appendChild(s)
    run()
    vi.advanceTimersByTime(8000)
    expect(text()).toContain('Ab12_c')
  })

  it('沒有主程式 script 時版本為無法判斷', () => {
    run()
    vi.advanceTimersByTime(8000)
    expect(text()).toContain('（無法判斷）')
  })

  it('離線停在載入程式時隱藏修復按鈕', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    run()
    vi.advanceTimersByTime(8000)
    expect(text()).toContain('需要連上網路')
    expect(button('修復並重新載入')).toBeUndefined()
    expect(button('重新載入')).toBeTruthy()
  })

  it('修復會註銷 service worker、刪快取再載入', async () => {
    const order: string[] = []
    const regs = [{ unregister: vi.fn(async () => order.push('u1')) }, { unregister: vi.fn(async () => order.push('u2')) }]
    vi.stubGlobal('navigator', { ...navigator, onLine: true, serviceWorker: { getRegistrations: async () => regs } })
    const del = vi.fn(async (k: string) => order.push('d:' + k))
    vi.stubGlobal('caches', { keys: async () => ['a', 'b'], delete: del })
    assign.mockImplementation(() => order.push('assign'))
    run()
    vi.advanceTimersByTime(8000)
    button('修復並重新載入')!.click()
    await flush()
    expect(regs[0].unregister).toHaveBeenCalled()
    expect(regs[1].unregister).toHaveBeenCalled()
    expect(del).toHaveBeenCalledWith('a')
    expect(del).toHaveBeenCalledWith('b')
    expect(assign).toHaveBeenCalledTimes(1)
    expect(order[order.length - 1]).toBe('assign')
  })

  it('修復時寫入與 chunkRecovery 相同的已修復記號', async () => {
    vi.stubGlobal('navigator', { ...navigator, onLine: true, serviceWorker: { getRegistrations: async () => [] } })
    vi.stubGlobal('caches', { keys: async () => [], delete: vi.fn() })
    sessionStorage.clear()
    run()
    vi.advanceTimersByTime(8000)
    button('修復並重新載入')!.click()
    await flush()
    expect(sessionStorage.getItem('keel.chunkRepaired')).toBe('1')
  })

  it('修復時 getRegistrations 失敗仍會載入', async () => {
    vi.stubGlobal('navigator', {
      ...navigator,
      onLine: true,
      serviceWorker: { getRegistrations: () => Promise.reject(new Error('no')) },
    })
    vi.stubGlobal('caches', { keys: async () => [], delete: vi.fn() })
    run()
    vi.advanceTimersByTime(8000)
    button('修復並重新載入')!.click()
    await flush()
    expect(assign).toHaveBeenCalledTimes(1)
  })

  it('修復時 service worker 沒有回應，5 秒後照樣載入，且不重複執行', async () => {
    const getRegistrations = vi.fn(() => new Promise(() => {}))
    vi.stubGlobal('navigator', { ...navigator, onLine: true, serviceWorker: { getRegistrations } })
    vi.stubGlobal('caches', { keys: async () => [], delete: vi.fn() })
    run()
    vi.advanceTimersByTime(8000)
    button('修復並重新載入')!.click()
    await flush()
    const busy = button('修復中…')!
    expect(busy.disabled).toBe(true)
    busy.click()
    vi.advanceTimersByTime(4999)
    expect(assign).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(assign).toHaveBeenCalledTimes(1)
    expect(getRegistrations).toHaveBeenCalledTimes(1)
  })

  it('內容不含 </script，可以內嵌', () => {
    expect(code.toLowerCase()).not.toContain('</script')
  })

  describe('樣式表阻擋畫面', () => {
    function link(href: string, loaded: boolean) {
      const l = document.createElement('link')
      l.rel = 'stylesheet'
      l.setAttribute('href', href)
      Object.defineProperty(l, 'sheet', { value: loaded ? {} : null })
      return l
    }

    it('顯示時移除未載完的樣式表、保留已載入的，done 後放回原位', () => {
      const meta = document.createElement('meta')
      const a = link('/a.css', false)
      const b = link('/b.css', true)
      const c = link('/c.css', false)
      document.head.append(a, b, c, meta)
      run()
      vi.advanceTimersByTime(8000)
      expect([...document.head.children]).toEqual([b, meta])
      expect(text()).toContain('/a.css、/c.css')
      boot().done()
      expect([...document.head.children]).toEqual([a, b, c, meta])
    })

    it('主程式之後才插入的樣式表（動態匯入的路由 CSS）不移除', () => {
      const a = link('/a.css', false)
      document.head.append(a)
      run()
      const route = link('/assets/RouteView.css', false)
      document.head.append(route)
      vi.advanceTimersByTime(8000)
      expect(a.parentNode).toBeNull()
      expect(route.parentNode).toBe(document.head)
      expect(text()).toContain('/a.css、/assets/RouteView.css')
    })

    it('解析中執行時，以解析完成當下的樣式表為準', () => {
      const state = vi.spyOn(document, 'readyState', 'get').mockReturnValue('loading')
      run()
      const a = link('/a.css', false)
      document.head.append(a)
      state.mockReturnValue('interactive')
      document.dispatchEvent(new Event('readystatechange'))
      const route = link('/assets/RouteView.css', false)
      document.head.append(route)
      vi.advanceTimersByTime(8000)
      expect(a.parentNode).toBeNull()
      expect(route.parentNode).toBe(document.head)
    })

    it('原本的下一個節點不在時，放回後仍維持樣式表順序', () => {
      const a = link('/a.css', false)
      const gap = document.createElement('meta')
      const b = link('/b.css', false)
      const tail = document.createElement('meta')
      document.head.append(a, gap, b, tail)
      run()
      vi.advanceTimersByTime(8000)
      gap.remove()
      boot().done()
      expect([...document.head.children]).toEqual([a, b, tail])
    })

    it('正常完成時不動樣式表', () => {
      const a = link('/a.css', false)
      document.head.append(a)
      run()
      boot().done()
      vi.advanceTimersByTime(8000)
      expect(a.parentNode).toBe(document.head)
    })
  })

  describe('診斷資訊', () => {
    function row(label: string) {
      const dt = [...document.querySelectorAll('.boot-screen dt')].find((d) => d.textContent === label)
      return dt?.nextElementSibling?.textContent
    }

    it.each([
      [{ controller: {} }, '控制中'],
      [{ controller: null }, '未控制'],
      [undefined, '不支援'],
    ])('Service worker 狀態 %o → %s', (sw, want) => {
      vi.stubGlobal('navigator', { ...navigator, onLine: true, serviceWorker: sw })
      run()
      vi.advanceTimersByTime(8000)
      expect(row('Service worker')).toBe(want)
    })

    it('列出 Resource Timing 沒有記錄的腳本與預先載入檔案', () => {
      const main = document.createElement('script')
      main.type = 'module'
      main.setAttribute('src', '/assets/index-a.js')
      const pre = document.createElement('link')
      pre.rel = 'modulepreload'
      pre.setAttribute('href', '/assets/b.js')
      document.head.append(main, pre)
      vi.spyOn(performance, 'getEntriesByType').mockReturnValue([
        { name: new URL('/assets/b.js', document.baseURI).href } as PerformanceEntry,
      ])
      run()
      vi.advanceTimersByTime(8000)
      expect(row('未完成的檔案')).toBe('/assets/index-a.js')
    })

    it('都載完時為「無」', () => {
      vi.spyOn(performance, 'getEntriesByType').mockReturnValue([])
      run()
      vi.advanceTimersByTime(8000)
      expect(row('未完成的檔案')).toBe('無')
    })

    it('不支援 Resource Timing 時只判斷樣式表', () => {
      const main = document.createElement('script')
      main.setAttribute('src', '/assets/index-a.js')
      document.head.append(main)
      vi.stubGlobal('performance', {})
      run()
      vi.advanceTimersByTime(8000)
      expect(row('未完成的檔案')).toBe('無')
    })

    it('mark 時重新計算', () => {
      const entries: PerformanceEntry[] = []
      vi.spyOn(performance, 'getEntriesByType').mockImplementation(() => entries)
      const main = document.createElement('script')
      main.setAttribute('src', '/assets/index-a.js')
      document.head.append(main)
      run()
      vi.advanceTimersByTime(8000)
      expect(row('未完成的檔案')).toBe('/assets/index-a.js')
      entries.push({ name: main.src } as PerformanceEntry)
      boot().mark('auth-config')
      expect(row('未完成的檔案')).toBe('無')
    })
  })

  describe('清除登入資料', () => {
    function stubDelete() {
      const req: { onsuccess?: () => void; onerror?: () => void; onblocked?: () => void } = {}
      const deleteDatabase = vi.fn(() => req)
      vi.stubGlobal('indexedDB', { deleteDatabase })
      return { req, deleteDatabase }
    }
    function openAtRestore() {
      run()
      boot().mark('auth-restore')
      vi.advanceTimersByTime(8000)
    }

    it('確認後刪除並導向 /login', () => {
      vi.stubGlobal('confirm', () => true)
      const { req, deleteDatabase } = stubDelete()
      openAtRestore()
      button('清除登入資料')!.click()
      expect(deleteDatabase).toHaveBeenCalledWith('firebaseLocalStorageDb')
      req.onsuccess!()
      expect(assign).toHaveBeenCalledTimes(1)
      expect(assign).toHaveBeenCalledWith('/login')
    })

    it('刪除不回應時 3 秒後導向', () => {
      vi.stubGlobal('confirm', () => true)
      const { req } = stubDelete()
      openAtRestore()
      button('清除登入資料')!.click()
      vi.advanceTimersByTime(2999)
      expect(assign).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(assign).toHaveBeenCalledWith('/login')
      req.onblocked!()
      expect(assign).toHaveBeenCalledTimes(1)
    })

    it('deleteDatabase 拋例外時立即導向', () => {
      vi.stubGlobal('confirm', () => true)
      vi.stubGlobal('indexedDB', {
        deleteDatabase: () => {
          throw new Error('no idb')
        },
      })
      openAtRestore()
      button('清除登入資料')!.click()
      expect(assign).toHaveBeenCalledWith('/login')
    })

    it('取消確認不刪除', () => {
      vi.stubGlobal('confirm', () => false)
      const { deleteDatabase } = stubDelete()
      openAtRestore()
      button('清除登入資料')!.click()
      expect(deleteDatabase).not.toHaveBeenCalled()
    })
  })
})
