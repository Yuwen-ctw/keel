// service worker（src/sw.ts）回應預先快取檔案的規則；不依賴 service worker 全域物件，方便單元測試。
// iOS 冷啟動時 Cache Storage 可能一直不回應，整個 App 會卡在空白畫面：查快取太久就改從網路取。

export const CACHE_TIMEOUT_MS = 3000

type Req = Pick<Request, 'method' | 'mode' | 'url'>

// 回傳要查的預先快取鍵；不由 service worker 處理（交給瀏覽器）時回傳 undefined。
// 導覽一律回 index.html（單頁應用的路由在前端），其他請求要在預先快取清單裡。
export function precacheKey(req: Req, origin: string, keyFor: (url: string) => string | undefined): string | undefined {
  if (req.method !== 'GET') return undefined
  if (new URL(req.url).origin !== origin) return undefined
  return keyFor(req.mode === 'navigate' ? 'index.html' : req.url)
}

type Deps = {
  match(key: string): Promise<Response | undefined>
  fetch(req: Request): Promise<Response>
  timeoutMs?: number
}

// 先查快取；超過時間沒回應、拋錯或查不到時改用網路。網路也失敗時讓錯誤往外拋，由瀏覽器照常處理。
export async function respond(req: Request, key: string, deps: Deps): Promise<Response> {
  const cached = await new Promise<Response | undefined>((resolve) => {
    const timer = setTimeout(() => resolve(undefined), deps.timeoutMs ?? CACHE_TIMEOUT_MS)
    deps.match(key).then(
      (r) => {
        clearTimeout(timer)
        resolve(r)
      },
      () => {
        clearTimeout(timer)
        resolve(undefined)
      },
    )
  })
  return cached ?? deps.fetch(req)
}
