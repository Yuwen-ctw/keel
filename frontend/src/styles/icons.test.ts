// @vitest-environment node
// 讀檔需要 node 型別：本檔由 tsconfig.node.json 檢查，tsconfig.app.json 排除
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const SRC = fileURLToPath(new URL('..', import.meta.url))
// 圖示一律走 Icon 元件；圖表本身是 SVG，不算圖示
const ALLOWED_SVG = new Set(['components/Icon.vue', 'components/LineChart.vue', 'components/reports/BarChart.vue'])

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) return files(p)
    return name.endsWith('.vue') ? [p] : []
  })
}

const sources = files(SRC).map((f) => ({ path: relative(SRC, f).replaceAll('\\', '/'), src: readFileSync(f, 'utf8') }))

describe('圖示', () => {
  it('除 Icon 與圖表外不直接寫 svg', () => {
    expect(sources.filter((s) => s.src.includes('<svg') && !ALLOWED_SVG.has(s.path)).map((s) => s.path)).toEqual([])
  })

  it('不以字元當圖示', () => {
    const bad = sources.flatMap(({ path, src }) =>
      src.split('\n').flatMap((line, i) => (/>\s*[‹›×✓▾▸▴]\s*<|['"]\s*[‹›×✓▾▸▴]\s*['"]/.test(line) ? [`${path}:${i + 1}: ${line.trim()}`] : [])),
    )
    expect(bad).toEqual([])
  })

  it('tokens.css 定義三級圖示尺寸', () => {
    const tokens = readFileSync(join(SRC, 'styles/tokens.css'), 'utf8')
    expect(tokens).toMatch(/--icon-sm:\s*1\.1111rem/)
    expect(tokens).toMatch(/--icon-md:\s*1\.3333rem/)
    expect(tokens).toMatch(/--icon-lg:\s*1\.5556rem/)
  })
})
