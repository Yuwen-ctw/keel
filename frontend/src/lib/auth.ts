import { ref } from 'vue'
import { initializeApp } from 'firebase/app'
import {
  GoogleAuthProvider,
  connectAuthEmulator,
  indexedDBLocalPersistence,
  initializeAuth,
  onAuthStateChanged,
  signInWithCredential,
  signOut,
  type Auth,
} from 'firebase/auth'
import { buildGoogleAuthUrl, parseGoogleRedirect } from './googleRedirect'
import { markBoot } from './boot'

interface AuthConfig {
  projectId: string
  apiKey: string
  googleClientId: string
  emulatorHost?: string
}

const OAUTH_KEY = 'keel.oauth'

export const currentUser = ref<{ uid: string; email: string } | null>(null)

let auth: Auth | null = null
let config: AuthConfig | null = null
let initPromise: Promise<void> | null = null
let readyPromise: Promise<void> | null = null

export function initAuth(): Promise<void> {
  if (initPromise) return initPromise
  const p = (async () => {
    const res = await fetch('/api/v1/auth/config')
    if (!res.ok) throw new Error('無法取得登入設定，請稍後再試')
    const cfg = (await res.json()) as AuthConfig
    markBoot('auth-restore')
    const app = initializeApp({
      // 模擬器不驗證金鑰，但 Firebase 不接受空字串
      apiKey: cfg.apiKey || (cfg.emulatorHost ? 'demo-api-key' : cfg.apiKey),
      projectId: cfg.projectId,
      authDomain: `${cfg.projectId}.firebaseapp.com`,
    })
    // 不用 getAuth()／popup／redirect 解析器：它們會載入 apis.google.com 的外部腳本
    const a = initializeAuth(app, { persistence: indexedDBLocalPersistence })
    if (cfg.emulatorHost) connectAuthEmulator(a, 'http://' + cfg.emulatorHost, { disableWarnings: true })
    config = cfg
    auth = a
    readyPromise = new Promise<void>((resolve) => {
      let first = true
      onAuthStateChanged(a, (u) => {
        currentUser.value = u ? { uid: u.uid, email: u.email ?? '' } : null
        if (first) {
          markBoot('route')
          first = false
          resolve()
        }
      })
    })
  })()
  initPromise = p
  p.catch(() => {
    if (initPromise === p) initPromise = null
  })
  return p
}

export async function authReady(): Promise<void> {
  await initAuth()
  await readyPromise
}

export function isEmulator(): boolean {
  return !!config?.emulatorHost
}

function randomString(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(32))
  let s = ''
  for (const b of bytes) s += String.fromCharCode(b)
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function startGoogleLogin(): void {
  if (!config) throw new Error('登入尚未初始化')
  const state = randomString()
  const nonce = randomString()
  sessionStorage.setItem(OAUTH_KEY, JSON.stringify({ state, nonce }))
  location.assign(
    buildGoogleAuthUrl({
      clientId: config.googleClientId,
      redirectUri: location.origin + '/login',
      state,
      nonce,
    }),
  )
}

// 網址 fragment 是否為 Google 登入的回傳（#id_token=… 或 #error=…）
export function isGoogleRedirectHash(hash: string): boolean {
  return /(^#|&)(id_token|error)=/.test(hash)
}

// hash 預設讀目前網址；登入頁會先擷取再清掉網址上的 fragment，再把擷取到的值傳進來
export async function completeGoogleLogin(hash: string = location.hash): Promise<boolean> {
  if (!isGoogleRedirectHash(hash)) return false
  if (isGoogleRedirectHash(location.hash)) history.replaceState(history.state, '', location.pathname + location.search)
  let saved: { state?: string; nonce?: string } = {}
  try {
    saved = JSON.parse(sessionStorage.getItem(OAUTH_KEY) ?? '{}')
  } catch {
    // 內容毀損視為沒有
  }
  sessionStorage.removeItem(OAUTH_KEY)
  const r = parseGoogleRedirect(hash, saved.state ?? '', saved.nonce ?? '')
  if ('error' in r) throw new Error(r.error)
  await initAuth()
  await signInWithCredential(auth!, GoogleAuthProvider.credential(r.idToken))
  return true
}

export async function emulatorLogin(email: string): Promise<void> {
  await initAuth()
  const cred = GoogleAuthProvider.credential(JSON.stringify({ sub: email, email, email_verified: true }))
  await signInWithCredential(auth!, cred)
}

export async function getIdToken(): Promise<string | null> {
  // 啟動時的 API 請求要等 Firebase 還原登入狀態，否則會因沒帶權杖而被當成未登入
  try {
    await authReady()
  } catch {
    return null
  }
  const u = auth?.currentUser
  if (!u) return null
  try {
    return await u.getIdToken()
  } catch {
    // 重新整理權杖失敗（帳號停用、離線等）視同未登入
    return null
  }
}

export async function signOutAll(): Promise<void> {
  try {
    if (auth) await signOut(auth)
  } finally {
    // signOut 完成時 onAuthStateChanged 不一定已觸發，失敗時也不會觸發；一律清空，讓接著的路由守衛看到已登出
    currentUser.value = null
  }
}
