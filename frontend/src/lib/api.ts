import { clearQueryCache } from './queryStore'

export class ApiError extends Error {
  code: string
  field?: string
  status: number
  constructor(status: number, code: string, message: string, field?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.field = field
  }
}

// 權杖由 auth 模組注入（Firebase ID 權杖，每次請求重新取得以便自動更新）
type TokenProvider = () => Promise<string | null>
let tokenProvider: TokenProvider | null = null

export function setTokenProvider(p: TokenProvider | null): void {
  tokenProvider = p
}

// 登出處理；預設延遲載入 auth，避免 api ↔ auth 循環匯入
let signOutHandler: (() => Promise<void>) | null = null

export function setSignOutHandler(h: (() => Promise<void>) | null): void {
  signOutHandler = h
}

// 401／403 時的導向處理。預設延遲載入 router，避免 api ↔ router 循環匯入；測試可注入替代處理器。
// reason 為 forbidden 時，登入頁會說明「此 Google 帳號沒有使用權限」。
export type UnauthorizedReason = 'forbidden'
type UnauthorizedHandler = (reason?: UnauthorizedReason) => void
let unauthorizedHandler: UnauthorizedHandler | null = null

export function setUnauthorizedHandler(h: UnauthorizedHandler | null): void {
  unauthorizedHandler = h
}

function redirectToLogin(reason?: UnauthorizedReason): void {
  // 已在登入頁就不再導向：登入頁自己顯示錯誤，也避免打斷帶著 #id_token 的初始導覽
  if (location.pathname === '/login') return
  if (unauthorizedHandler) {
    unauthorizedHandler(reason)
    return
  }
  const to = reason ? `/login?reason=${reason}` : '/login'
  void import('../router').then((m) => m.default.replace(to))
}

function handleUnauthorized(reason?: UnauthorizedReason): void {
  const out = signOutHandler ? signOutHandler() : import('./auth').then((m) => m.signOutAll())
  // 清掉上一位使用者的快取（分類、帳戶、草稿摘要、提示）；延遲載入避免 api ↔ catalog 循環匯入
  // 這個檔案載入失敗（例如部署後舊頁面要的檔案已不存在）時無法清快取，改為整頁導向登入頁，記憶體中的資料一併清掉；
  // 同樣要等登出完成才導向，否則重新載入後仍是登入狀態
  void import('./session')
    .then((m) => m.resetSession())
    .catch(() =>
      out
        .catch(() => undefined)
        .then(() => location.assign(reason ? `/login?reason=${reason}` : '/login')),
    )
  // 等登出完成（currentUser 已清空）才導向，否則路由守衛仍視為已登入，會把 /login 轉回 /chat
  void out.catch(() => undefined).then(() => redirectToLogin(reason))
}

async function authHeaders(extra?: Record<string, string>): Promise<Headers> {
  const h = new Headers(extra)
  let token: string | null = null
  try {
    token = tokenProvider ? await tokenProvider() : null
  } catch {
    // 取權杖失敗視同未登入：不帶 Authorization，由後端回 401
  }
  if (token) h.set('Authorization', `Bearer ${token}`)
  return h
}

async function toError(res: Response): Promise<ApiError> {
  let code = 'internal'
  let message = '發生錯誤，請稍後再試'
  let field: string | undefined
  try {
    const body = await res.json()
    if (body?.error) {
      code = body.error.code ?? code
      message = body.error.message ?? message
      field = body.error.field || undefined
    }
  } catch {
    // 回應不是 JSON，使用預設訊息
  }
  return new ApiError(res.status, code, message, field)
}

// 2xx 但內容不是合法 JSON：轉成中文的 ApiError，不讓 JSON.parse 的英文訊息露出
function parseJSON(res: Response, text: string): unknown {
  if (!text) return undefined
  try {
    return JSON.parse(text)
  } catch {
    throw new ApiError(res.status, 'bad_response', '伺服器回應格式錯誤')
  }
}

async function errorCode(res: Response): Promise<string | undefined> {
  try {
    return (await res.clone().json())?.error?.code
  } catch {
    return undefined
  }
}

async function send(path: string, init: RequestInit): Promise<Response> {
  const res = await fetch('/api' + path, init)
  if (!res.ok) {
    if (res.status === 401) {
      // 在登入頁上沒帶權杖的 401（登入狀態還在還原、尚未登入）不登出，以免把剛完成的登入登出掉；
      // 其他頁面即使沒帶權杖（取權杖一直失敗）也要登出，否則守衛會在 /login 與 /chat 間來回
      if (new Headers(init.headers).has('Authorization') || location.pathname !== '/login') handleUnauthorized()
    } else if (res.status === 403 && (await errorCode(res)) === 'forbidden') handleUnauthorized('forbidden')
    throw await toError(res)
  }
  return res
}

// opts.readOnly：這個非 GET 請求只是查詢（例如樞紐分析的 POST），成功後不清空查詢快取
export async function api<T>(method: string, path: string, body?: unknown, opts?: { readOnly?: boolean }): Promise<T> {
  const headers = await authHeaders(body !== undefined ? { 'Content-Type': 'application/json' } : undefined)
  const res = await send(path, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  // 寫入類請求成功後，已快取的查詢可能過期，一律清空；
  // 在 parseJSON 之前清，因為變更已經成功，即使回應內容格式錯誤也不能留著舊快取
  if (method.toUpperCase() !== 'GET' && !opts?.readOnly) clearQueryCache()
  if (res.status === 204) return undefined as T
  return parseJSON(res, await res.text()) as T
}

export async function apiBlob(path: string): Promise<Blob> {
  const res = await send(path, { method: 'GET', headers: await authHeaders() })
  return res.blob()
}

export async function upload(path: string, file: File): Promise<unknown> {
  const form = new FormData()
  form.append('file', file)
  // 不設定 Content-Type，讓瀏覽器帶上 multipart boundary
  const res = await send(path, { method: 'POST', headers: await authHeaders(), body: form })
  clearQueryCache()
  return parseJSON(res, await res.text())
}

// 送出 JSON 並回傳原始 Response（供 SSE 串流讀取）；非 2xx 一樣丟 ApiError
export async function apiStream(path: string, body: unknown, signal?: AbortSignal): Promise<Response> {
  return send(path, {
    method: 'POST',
    headers: await authHeaders({ 'Content-Type': 'application/json', Accept: 'text/event-stream' }),
    body: JSON.stringify(body),
    signal,
  })
}
