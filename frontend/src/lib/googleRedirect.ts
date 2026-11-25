const AUTH_ENDPOINT = 'https://accounts.google.com/o/oauth2/v2/auth'
const FAILED = '登入驗證失敗，請重新登入'

export function buildGoogleAuthUrl(p: {
  clientId: string
  redirectUri: string
  state: string
  nonce: string
}): string {
  const q = new URLSearchParams({
    client_id: p.clientId,
    redirect_uri: p.redirectUri,
    response_type: 'id_token',
    scope: 'openid email',
    prompt: 'select_account',
    state: p.state,
    nonce: p.nonce,
  })
  return `${AUTH_ENDPOINT}?${q.toString()}`
}

function jwtNonce(jwt: string): string | null {
  try {
    const part = jwt.split('.')[1]
    if (!part) return null
    const b64 = part.replace(/-/g, '+').replace(/_/g, '/')
    const bin = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4))
    const bytes = Uint8Array.from(bin, (c) => c.charCodeAt(0))
    const payload = JSON.parse(new TextDecoder().decode(bytes))
    return typeof payload?.nonce === 'string' ? payload.nonce : null
  } catch {
    return null
  }
}

export function parseGoogleRedirect(
  hash: string,
  expectedState: string,
  expectedNonce: string,
): { idToken: string } | { error: string } {
  const params = new URLSearchParams(hash.replace(/^#/, ''))
  if (params.get('error') === 'access_denied') return { error: '已取消登入' }
  if (params.get('error')) return { error: FAILED }
  const idToken = params.get('id_token')
  if (!idToken || !expectedState || params.get('state') !== expectedState) return { error: FAILED }
  if (!expectedNonce || jwtNonce(idToken) !== expectedNonce) return { error: FAILED }
  return { idToken }
}
