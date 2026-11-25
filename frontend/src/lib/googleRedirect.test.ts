import { describe, expect, it } from 'vitest'
import { buildGoogleAuthUrl, parseGoogleRedirect } from './googleRedirect'

function b64url(s: string): string {
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}
function fakeJwt(payload: object): string {
  return `${b64url('{"alg":"none"}')}.${b64url(JSON.stringify(payload))}.sig`
}

describe('googleRedirect', () => {
  it('網址包含 response_type=id_token、scope、state、nonce 與 redirect_uri', () => {
    const u = new URL(
      buildGoogleAuthUrl({ clientId: 'cid', redirectUri: 'http://x/login', state: 's1', nonce: 'n1' }),
    )
    expect(u.origin + u.pathname).toBe('https://accounts.google.com/o/oauth2/v2/auth')
    expect(u.searchParams.get('client_id')).toBe('cid')
    expect(u.searchParams.get('response_type')).toBe('id_token')
    expect(u.searchParams.get('scope')).toBe('openid email')
    expect(u.searchParams.get('prompt')).toBe('select_account')
    expect(u.searchParams.get('state')).toBe('s1')
    expect(u.searchParams.get('nonce')).toBe('n1')
    expect(u.searchParams.get('redirect_uri')).toBe('http://x/login')
  })

  it('state 相符且 nonce 相符時回傳 idToken', () => {
    const jwt = fakeJwt({ nonce: 'n1' })
    expect(parseGoogleRedirect(`#id_token=${jwt}&state=s1`, 's1', 'n1')).toEqual({ idToken: jwt })
  })

  it('state 不符時回 error', () => {
    const jwt = fakeJwt({ nonce: 'n1' })
    expect(parseGoogleRedirect(`#id_token=${jwt}&state=bad`, 's1', 'n1')).toEqual({
      error: '登入驗證失敗，請重新登入',
    })
  })

  it('nonce 不符時回 error', () => {
    const jwt = fakeJwt({ nonce: 'other' })
    expect(parseGoogleRedirect(`#id_token=${jwt}&state=s1`, 's1', 'n1')).toEqual({
      error: '登入驗證失敗，請重新登入',
    })
  })

  it('缺少 id_token 時回 error', () => {
    expect(parseGoogleRedirect('#state=s1', 's1', 'n1')).toEqual({ error: '登入驗證失敗，請重新登入' })
  })

  it('Google 回傳 error=access_denied 時回 error', () => {
    expect(parseGoogleRedirect('#error=access_denied&state=s1', 's1', 'n1')).toEqual({ error: '已取消登入' })
  })
})
