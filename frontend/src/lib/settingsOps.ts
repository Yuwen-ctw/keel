// 設定變更草稿：把後端的 op 轉成白話描述
export interface SettingsFilter {
  category_ids?: string[] | null
  tag_ids?: string[] | null
  natures?: string[] | null
  account_ids?: string[] | null
}
export interface SettingsTerm {
  sign: number
  source: string
  filter?: SettingsFilter | null
}
export interface SettingsDefinition {
  kind: 'ratio' | 'report' | string
  name?: string
  year?: number | null
  numerator?: SettingsTerm[] | null
  denominator?: SettingsTerm[] | null
  items?: { name: string; terms?: SettingsTerm[] | null }[] | null
}
export interface SettingsOp {
  op: string
  ref?: string
  kind?: string
  name?: string
  parent_id?: string | null
  nature?: string
  currency?: string | null
  id?: string
  into?: string
  expense_category_id?: string
  budget_id?: string
  effective_from?: string
  definition?: SettingsDefinition | null
}
export interface SettingsPayload {
  ops: SettingsOp[]
  names?: Record<string, string>
  refs?: Record<string, string>
  metrics?: Record<string, SettingsDefinition>
  applied?: boolean
}

const KIND_TEXT: Record<string, string> = { expense: '支出', income: '收入', budget: '預算', tag: '標籤' }
const SOURCE_TEXT: Record<string, string> = { income: '收入', expense: '支出', transfer_in: '轉入' }
const NATURE_TEXT: Record<string, string> = { consumption: '消費', business_cost: '營業成本' }

// 名稱查詢：`ref:<代稱>` 取同草稿 category_create 的名稱；其餘查 names
export function makeNameOf(s: SettingsPayload, extra?: (id: string) => string | undefined) {
  return (id: string | null | undefined): string => {
    if (!id) return ''
    if (id.startsWith('ref:')) {
      const r = id.slice(4)
      const op = s.ops.find((o) => o.op === 'category_create' && o.ref === r)
      if (op?.name) return op.name
      const real = s.refs?.[r]
      if (real && s.names?.[real]) return s.names[real]
    }
    return s.names?.[id] ?? extra?.(id) ?? id
  }
}

export function describeOp(op: SettingsOp, s: SettingsPayload): string {
  const nameOf = makeNameOf(s)
  const metricName = (): string =>
    op.definition?.name ?? s.names?.[op.id ?? ''] ?? s.metrics?.[op.id ?? '']?.name ?? op.name ?? ''
  switch (op.op) {
    case 'category_create': {
      const parent = op.parent_id ? `（上層：${nameOf(op.parent_id)}）` : ''
      const cur = op.kind === 'budget' && op.currency ? `（幣別：${op.currency}）` : ''
      return `新增${KIND_TEXT[op.kind ?? ''] ?? ''}分類「${op.name ?? ''}」${parent}${cur}`
    }
    case 'category_rename':
      return `「${nameOf(op.id)}」改名為「${op.name ?? ''}」`
    case 'category_merge':
      return `「${nameOf(op.id)}」合併到「${nameOf(op.into)}」`
    case 'category_archive':
      return `封存「${nameOf(op.id)}」`
    case 'budget_rule_create':
      return `自 ${op.effective_from ?? ''} 起「${nameOf(op.expense_category_id)}」從「${nameOf(op.budget_id)}」預算扣款`
    case 'metric_create':
      return `新增指標「${op.name ?? metricName()}」`
    case 'metric_update':
      return `修改指標「${metricName()}」`
    case 'metric_archive':
      return `封存指標「${metricName()}」`
    default:
      return op.op
  }
}

function describeTerm(t: SettingsTerm, s: SettingsPayload, accountName?: (id: string) => string): string {
  const f = t.filter ?? {}
  const nameOf = (id: string, kind: string) => s.names?.[id] ?? `未知${kind}`
  const parts: string[] = []
  if (f.category_ids?.length) parts.push(`分類：${f.category_ids.map((c) => nameOf(c, '分類')).join('、')}`)
  if (f.tag_ids?.length) parts.push(`標籤：${f.tag_ids.map((t) => nameOf(t, '標籤')).join('、')}`)
  if (f.natures?.length) parts.push(`性質：${f.natures.map((n) => NATURE_TEXT[n] ?? n).join('、')}`)
  if (f.account_ids?.length) parts.push(`帳戶：${f.account_ids.map((a) => accountName?.(a) ?? a).join('、')}`)
  return `${t.sign < 0 ? '－' : '＋'}${SOURCE_TEXT[t.source] ?? t.source}${parts.length ? `（${parts.join('；')}）` : ''}`
}

// 指標定義的逐行描述
export function describeDefinition(
  d: SettingsDefinition,
  s: SettingsPayload,
  accountName?: (id: string) => string,
): string[] {
  const termsLine = (label: string, ts?: SettingsTerm[] | null) =>
    `${label}：${(ts ?? []).map((t) => describeTerm(t, s, accountName)).join(' ') || '—'}`
  if (d.kind === 'report') {
    const lines = d.year ? [`年度：${d.year}`] : []
    for (const it of d.items ?? []) lines.push(termsLine(it.name, it.terms))
    return lines
  }
  return [termsLine('分子', d.numerator), termsLine('分母', d.denominator)]
}
