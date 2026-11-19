const TOKEN_KEY = 'keel.token'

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

export function setToken(t: string | null): void {
  try {
    if (t === null) localStorage.removeItem(TOKEN_KEY)
    else localStorage.setItem(TOKEN_KEY, t)
  } catch {
    // localStorage 不可用時忽略
  }
}

export function getToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY)
  } catch {
    return null
  }
}

// 401 時的導向處理。預設延遲載入 router，避免 api ↔ router 循環匯入；測試可注入替代處理器。
type UnauthorizedHandler = () => void
let unauthorizedHandler: UnauthorizedHandler | null = null

export function setUnauthorizedHandler(h: UnauthorizedHandler | null): void {
  unauthorizedHandler = h
}

function handleUnauthorized(): void {
  setToken(null)
  if (unauthorizedHandler) {
    unauthorizedHandler()
    return
  }
  void import('../router').then((m) => m.default.replace('/login'))
}

function authHeaders(extra?: Record<string, string>): Headers {
  const h = new Headers(extra)
  const token = getToken()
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

async function send(path: string, init: RequestInit): Promise<Response> {
  const res = await fetch('/api' + path, init)
  if (!res.ok) {
    if (res.status === 401) handleUnauthorized()
    throw await toError(res)
  }
  return res
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers = authHeaders(body !== undefined ? { 'Content-Type': 'application/json' } : undefined)
  const res = await send(path, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export async function apiBlob(path: string): Promise<Blob> {
  const res = await send(path, { method: 'GET', headers: authHeaders() })
  return res.blob()
}

export async function upload(path: string, file: File): Promise<unknown> {
  const form = new FormData()
  form.append('file', file)
  // 不設定 Content-Type，讓瀏覽器帶上 multipart boundary
  const res = await send(path, { method: 'POST', headers: authHeaders(), body: form })
  const text = await res.text()
  return text ? JSON.parse(text) : undefined
}

// 送出 JSON 並回傳原始 Response（供 SSE 串流讀取）；非 2xx 一樣丟 ApiError
export async function apiStream(path: string, body: unknown, signal?: AbortSignal): Promise<Response> {
  return send(path, {
    method: 'POST',
    headers: authHeaders({ 'Content-Type': 'application/json', Accept: 'text/event-stream' }),
    body: JSON.stringify(body),
    signal,
  })
}
