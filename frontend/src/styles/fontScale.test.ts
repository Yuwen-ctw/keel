// @vitest-environment node
// 讀檔需要 node 型別：本檔由 tsconfig.node.json 檢查，tsconfig.app.json 排除
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const SRC = fileURLToPath(new URL('..', import.meta.url))
// font-size: 13px、font: 600 13px/1.4 簡寫、SVG 的 font-size="11" 屬性
const FIXED = /font-size:\s*[0-9.]+(px|rem)|font:[^;{}]*\b[0-9.]+(px|rem)|font-size="?[0-9]/

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) return files(p)
    return /\.(vue|css|ts)$/.test(name) && !name.endsWith('.test.ts') ? [p] : []
  })
}

const sources = files(SRC).map((f) => ({ path: relative(SRC, f).replaceAll('\\', '/'), src: readFileSync(f, 'utf8') }))

// 寫死 px 或 rem 字級的行；base.css 觸控輸入框的 max(16px, 1em) 是唯一例外
function offenders(): string[] {
  return sources.flatMap(({ path, src }) =>
    src
      .split('\n')
      .flatMap((line, i) =>
        FIXED.test(line) && !(path === 'styles/base.css' && line.includes('max(16px')) ? [`${path}:${i + 1}: ${line.trim()}`] : [],
      ),
  )
}

describe('字級設定', () => {
  it('掃描到元件與樣式檔', () => {
    const paths = sources.map((s) => s.path)
    expect(paths).toContain('styles/base.css')
    expect(paths).toContain('components/TabBar.vue')
  })

  it('元件不寫死 px 或 rem 字級', () => {
    expect(offenders()).toEqual([])
  })

  it('tokens.css 定義基準與字級變數', () => {
    const tokens = sources.find((s) => s.path === 'styles/tokens.css')!.src
    expect(tokens).toMatch(/--font-base:\s*18px/)
    for (const n of ['2xs', 'xs', 'sm', 'md', 'body-sm', 'body', 'lg', 'xl', '2xl', '3xl', 'display'])
      expect(tokens).toMatch(new RegExp(`--fs-${n}:\\s*[0-9.]+rem`))
  })
})
