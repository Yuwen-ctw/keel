import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const SRC = resolve(__dirname, '..')
const FIXED = /font-size:\s*[0-9.]+(px|rem)/

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) return files(p)
    return /\.(vue|css)$/.test(name) ? [p] : []
  })
}

// 寫死 px 或 rem 字級的行；base.css 觸控輸入框的 max(16px, 1em) 是唯一例外
function offenders(): string[] {
  return files(SRC).flatMap((f) => {
    const rel = relative(SRC, f).replaceAll('\\', '/')
    return readFileSync(f, 'utf8')
      .split('\n')
      .flatMap((line, i) =>
        FIXED.test(line) && !(rel === 'styles/base.css' && line.includes('max(16px')) ? [`${rel}:${i + 1}: ${line.trim()}`] : [],
      )
  })
}

describe('字級設定', () => {
  it('元件不寫死 px 或 rem 字級', () => {
    expect(offenders()).toEqual([])
  })

  it('tokens.css 定義基準與字級變數', () => {
    const css = readFileSync(resolve(__dirname, 'tokens.css'), 'utf8')
    expect(css).toMatch(/--font-base:\s*18px/)
    for (const n of ['2xs', 'xs', 'sm', 'md', 'body-sm', 'body', 'lg', 'xl', '2xl', '3xl', 'display'])
      expect(css).toMatch(new RegExp(`--fs-${n}:\\s*[0-9.]+rem`))
  })
})
