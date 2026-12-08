import { NUTRIENTS, formatNutrient } from '../diet'
import {
  foodUpdateDiff,
  makeFoodNameOf,
  makeNameOf,
  sameNum,
  type SettingsFood,
  type SettingsOp,
  type SettingsPayload,
} from '../settingsOps'
import { foodDetailFields, foodTitle } from './diet'
import { LOADING_TEXT } from './format'
import type { DiffLine, ItemCtx, ItemDef, MetaPart, RowView, SettingsKind } from './types'

// 設定變更的一項：op 本身加上整份草稿（名稱對照、代稱、原本值都在草稿上）與它的位置
export interface SettingsItem {
  op: SettingsOp
  index: number
  settings: SettingsPayload
}

export const settingsItem = (settings: SettingsPayload, index: number): SettingsItem => ({
  op: settings.ops[index],
  index,
  settings,
})

export const settingsKind = (op: SettingsOp): SettingsKind => `op:${op.op}`

const KIND_TEXT: Record<string, string> = { expense: '支出', income: '收入', budget: '預算', tag: '標籤' }
const NONE = '無'

// 名稱不在對照表時回傳 id 本身；列上不顯示 UUID，改顯示「（未知）」
function namer(s: SettingsPayload): (id: string | null | undefined) => string {
  const nameOf = makeNameOf(s)
  return (id) => {
    if (!id) return ''
    const name = nameOf(id)
    return name === id ? '（未知）' : name
  }
}

const metaOf = (...parts: (string | false | null | undefined)[]): MetaPart[] =>
  parts.filter((p): p is string => !!p).map((text) => ({ text }))

function row(label: string, main: string, partial: Partial<RowView> = {}): RowView {
  return { label, main, meta: [], diffs: [], ...partial }
}

// ---- 營養門檻 ----

function nutrientInfo(key: string | undefined) {
  const n = NUTRIENTS.find((x) => x.key === key)
  return { label: n?.label ?? key ?? '', unit: n?.unit ?? '' }
}
const sideText = (v: string | null | undefined, unit: string): string => (v == null ? NONE : `${formatNutrient(v)} ${unit}`)

function targetRow({ op, index, settings }: SettingsItem): RowView {
  const { label, unit } = nutrientInfo(op.nutrient)
  const sides: [string, string | null | undefined, string | null | undefined][] = [
    ['下限', settings.before?.[String(index)]?.min, op.min],
    ['上限', settings.before?.[String(index)]?.max, op.max],
  ]
  const set = [
    ['下限', op.min],
    ['上限', op.max],
  ].filter(([, v]) => v != null) as [string, string][]
  // 沒有原本值（舊的確認紀錄）時不列差異
  const diffs: DiffLine[] = settings.before?.[String(index)]
    ? sides.filter(([, b, a]) => !sameNum(b, a)).map(([side, b, a]) => ({ label: side, from: sideText(b, unit), to: sideText(a, unit) }))
    : []
  return row('營養門檻', label, {
    amount: { text: set.length ? set.map(([s, v]) => `${s} ${sideText(v, unit)}`).join(' ・ ') : '清除門檻' },
    diffs,
  })
}

// ---- 預算規則 ----

function budgetRuleRow({ op, index, settings }: SettingsItem): RowView {
  const nm = namer(settings)
  const before = settings.before?.[String(index)]
  const diffs: DiffLine[] = []
  // UUID 不分大小寫：後端輸出小寫，op 照送來的字串保存
  if (before && 'budget_id' in before && before.budget_id?.toLowerCase() !== op.budget_id?.toLowerCase()) {
    diffs.push({ label: '扣款預算', from: before.budget_id ? nm(before.budget_id) : NONE, to: nm(op.budget_id) })
  }
  return row('預算規則', nm(op.expense_category_id), {
    amount: { text: nm(op.budget_id) },
    meta: metaOf(op.effective_from && `自 ${op.effective_from} 起`),
    diffs,
  })
}

// ---- 食品 ----

const foodKcal = (f: SettingsFood | null | undefined): { text: string } | undefined =>
  f && f.kind !== 'recipe' && f.nutrients?.energy != null ? { text: `${formatNutrient(f.nutrients.energy)} kcal` } : undefined

// DetailLine 的 value 為「舊 → 新」，拆回差異行
function toDiff(line: { label: string; value: string }): DiffLine {
  const i = line.value.indexOf(' → ')
  return i < 0 ? { label: line.label, from: '—', to: line.value } : { label: line.label, from: line.value.slice(0, i), to: line.value.slice(i + 3) }
}

function foodUpdateRow(item: SettingsItem, ctx: ItemCtx): RowView {
  const { op, settings } = item
  const nm = namer(settings)
  const main = foodTitle(op.food ?? undefined, nm(op.id))
  const base = row('修改食品', main, { amount: foodKcal(op.food) })
  // 只有草稿且讀得到目前食品時才比對；載入中先不列差異，失敗、已套用、已捨棄只列新值
  if (ctx.status !== 'draft' || !op.id) return base
  const current = ctx.food(op.id)
  if (current === undefined) return { ...base, meta: [{ text: LOADING_TEXT }] }
  if (current === null) return base
  const diffs = foodUpdateDiff(current, op.food ?? {}, !!op.from_lookup, makeFoodNameOf(settings)).map(toDiff)
  return { ...base, diffs }
}

// ---- 九種 op ----

type Build = (item: SettingsItem, ctx: ItemCtx) => RowView

const BUILDERS: Record<string, { label: string; build: Build }> = {
  category_create: {
    label: '新增分類',
    build({ op, settings }) {
      const nm = namer(settings)
      return row('新增分類', op.name ?? '', {
        meta: metaOf(
          KIND_TEXT[op.kind ?? ''] && `${KIND_TEXT[op.kind ?? '']}分類`,
          op.parent_id && `上層 ${nm(op.parent_id)}`,
          op.kind === 'budget' && op.currency && `幣別 ${op.currency}`,
        ),
      })
    },
  },
  category_rename: {
    label: '分類改名',
    build({ op, settings }) {
      const from = namer(settings)(op.id)
      const to = op.name ?? ''
      return row('分類改名', to, { diffs: from !== to ? [{ label: '名稱', from, to }] : [] })
    },
  },
  category_merge: {
    label: '合併分類',
    build({ op, settings }) {
      const nm = namer(settings)
      return row('合併分類', `${nm(op.id)} → ${nm(op.into)}`, { meta: metaOf('原分類的紀錄改歸到合併後的分類') })
    },
  },
  category_archive: {
    label: '封存分類',
    build: ({ op, settings }) => row('封存分類', namer(settings)(op.id), { meta: metaOf('封存後不能再選，既有紀錄不變') }),
  },
  budget_rule_create: { label: '預算規則', build: budgetRuleRow },
  nutrient_target_set: { label: '營養門檻', build: targetRow },
  food_create: {
    label: '新增食品',
    build: ({ op }) => row('新增食品', foodTitle(op.food ?? undefined), { amount: foodKcal(op.food) }),
  },
  food_update: { label: '修改食品', build: foodUpdateRow },
  food_archive: {
    label: '封存食品',
    build: ({ op, settings }) => row('封存食品', namer(settings)(op.id)),
  },
}

function settingsDef(name: string): ItemDef<SettingsItem> {
  const { label, build } = BUILDERS[name]
  const hasFood = name === 'food_create' || name === 'food_update'
  return {
    kind: `op:${name}`,
    label,
    row: build,
    fields: hasFood ? foodDetailFields<SettingsItem>((i) => i.op.food ?? undefined) : [],
  }
}

export const SETTINGS_DEFS: Record<string, ItemDef<SettingsItem>> = Object.fromEntries(
  Object.keys(BUILDERS).map((name) => [`op:${name}`, settingsDef(name)]),
)
