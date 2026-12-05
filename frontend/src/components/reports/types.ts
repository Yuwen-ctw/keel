import { cachedPost, peekPost, postKey } from '../../lib/queryCache'

export interface Pivot {
  cells: { row: string[]; col: string[]; value: string }[]
  row_totals: Record<string, string>
  col_totals: Record<string, string>
  total: string
  excluded: { draft_count: number; draft_amount: string }
  incomplete?: boolean
  missing?: string[]
  // 列維度恰為單一 category 或 subcategory 時提供；key 與 row_totals 相同
  row_meta?: Record<string, { ids: string[]; has_children: boolean }>
}

export interface PivotBody {
  from: string
  to: string
  rows: string[]
  cols: string[]
  category_ids?: string[]
}

const PIVOT = '/v1/reports/pivot'
const pivotRequest = (body: PivotBody) => ({ measure: 'sum', ...body })

// 走查詢快取（唯讀 POST）；force 略過進行中的同一查詢
export function queryPivot(body: PivotBody, force = false): Promise<Pivot> {
  return cachedPost<Pivot>(PIVOT, pivotRequest(body), force)
}

export function peekPivot(body: PivotBody): Pivot | undefined {
  return peekPost<Pivot>(PIVOT, pivotRequest(body))
}

export function pivotKey(body: PivotBody): string {
  return postKey(PIVOT, pivotRequest(body))
}

export type Mode = 'day' | 'month' | 'year'

// 下方面板要顯示的儲存格
export interface PanelTarget {
  title: string // 例如「伙食 · 2026/11」
  amount: string // 標題金額（台幣）
  from: string
  to: string
  categoryIds: string[] // 空陣列為全部
  direct: boolean // 「(未細分)」為 true：只含直接記在大類的支出
  bars: 'day' | 'month' | null // null 為只有明細
  view: { mode: 'day' | 'month'; year?: number; month?: string; category?: string } | null
}

export const SEP = '\x1f'
export const UNSPECIFIED = '(未細分)'
export const FX_MISSING = '部分外幣明細缺匯率，未計入'

// "2026-11" → "2026/11"；"2026-11-05" → "2026/11/05"
export const slashDate = (s: string) => s.replace(/-/g, '/')
