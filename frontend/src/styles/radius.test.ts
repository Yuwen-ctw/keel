// @vitest-environment node
// 讀檔需要 node 型別：本檔由 tsconfig.node.json 檢查，tsconfig.app.json 排除
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const SRC = fileURLToPath(new URL('..', import.meta.url))
// 只有圓形的元素用 --radius-pill；有文字的標籤、篩選鈕、分段切換用 --radius-tag
const ALLOWED = new Set([
  'views/ChatView.vue .icon',
  'views/ChatView.vue .remove',
  'components/ComposerMenu.vue .toggle',
  'components/TabBar.vue .badge',
  'views/ReportsView.vue .nav',
])

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) return files(p)
    return /\.(vue|css)$/.test(name) ? [p] : []
  })
}

// 每個使用 var(--radius-pill) 的位置，對應到所屬規則的選擇器
function pillUses(): string[] {
  return files(SRC).flatMap((f) => {
    const path = relative(SRC, f).split(sep).join('/')
    const lines = readFileSync(f, 'utf8').split('\n')
    return lines.flatMap((line, i) => {
      if (!line.includes('var(--radius-pill)')) return []
      let j = i
      while (j >= 0 && !lines[j].includes('{')) j--
      const selector = (lines[j] ?? '').split('{')[0].trim()
      return [`${path} ${selector}`]
    })
  })
}

describe('圓角', () => {
  it('膠囊圓角只用在圓形元素', () => {
    expect(pillUses().filter((u) => !ALLOWED.has(u))).toEqual([])
  })

  it('圓角不寫死膠囊值，一律用變數', () => {
    const hits = files(SRC).flatMap((f) => {
      const path = relative(SRC, f).split(sep).join('/')
      if (path === 'styles/tokens.css') return []
      return readFileSync(f, 'utf8')
        .split('\n')
        .flatMap((line, i) => (/border-radius:[^;]*\b\d{3,}px/.test(line) ? [`${path}:${i + 1}`] : []))
    })
    expect(hits).toEqual([])
  })

  it('tokens.css 定義標籤圓角 6px', () => {
    expect(readFileSync(join(SRC, 'styles/tokens.css'), 'utf8')).toMatch(/--radius-tag:\s*6px/)
  })
})
