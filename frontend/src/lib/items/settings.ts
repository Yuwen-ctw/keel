import { categoryLabel, type CatalogList } from '../catalog'
import { NUTRIENTS, formatNutrient } from '../diet'
import {
  budgetRuleDiff,
  describeOp,
  foodUpdateChanges,
  makeFoodNameOf,
  makeNameOf,
  nutrientTargetDiffs,
  targetSideText,
  type SettingsFood,
  type SettingsOp,
  type SettingsPayload,
} from '../settingsOps'
import { foodDetailFields, foodTitle } from './diet'
import { FAILED_TEXT, LOADING_TEXT, nameText } from './format'
import type { FieldSpec, ItemCtx, ItemDef, MetaPart, RowView, SettingsKind } from './types'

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

function targetRow({ op, index, settings }: SettingsItem): RowView {
  const n = NUTRIENTS.find((x) => x.key === op.nutrient)
  const unit = n?.unit ?? ''
  const before = settings.before?.[String(index)]
  const set = [
    ['下限', op.min],
    ['上限', op.max],
  ].filter(([, v]) => v != null) as [string, string][]
  return row('營養門檻', n?.label ?? op.nutrient ?? '', {
    amount: { text: set.length ? set.map(([s, v]) => `${s} ${targetSideText(v, unit)}`).join(' ・ ') : '清除門檻' },
    // 沒有原本值（舊的確認紀錄）時不列差異
    diffs: before ? nutrientTargetDiffs(op, before) : [],
  })
}

// ---- 預算規則 ----

function budgetRuleRow({ op, index, settings }: SettingsItem): RowView {
  const nm = namer(settings)
  const before = settings.before?.[String(index)]
  const d = before && 'budget_id' in before ? budgetRuleDiff(op, before, nm) : null
  return row('預算規則', nm(op.expense_category_id), {
    amount: { text: nm(op.budget_id) },
    meta: metaOf(op.effective_from && `自 ${op.effective_from} 起`),
    diffs: d ? [d] : [],
  })
}

// ---- 食品 ----

const foodKcal = (f: SettingsFood | null | undefined): { text: string } | undefined =>
  f && f.kind !== 'recipe' && f.nutrients?.energy != null ? { text: `${formatNutrient(f.nutrients.energy)} kcal` } : undefined

// 修改食品：名稱位置依目前食品的讀取狀態顯示（新內容沒有名稱時）；
// 只有草稿且讀得到目前食品時才比對，失敗、已套用、已捨棄只列新值
function foodUpdateRow(item: SettingsItem, ctx: ItemCtx): RowView {
  const { op, settings } = item
  const draft = ctx.status === 'draft' && !!op.id
  const current = draft ? ctx.food(op.id!) : undefined
  const fallback = !draft ? namer(settings)(op.id) : current === undefined ? LOADING_TEXT : current === null ? FAILED_TEXT : (op.food?.name ? '' : current.name)
  const base = row('修改食品', foodTitle(op.food ?? undefined, fallback), { amount: foodKcal(op.food) })
  if (!current) return base
  return { ...base, diffs: foodUpdateChanges(current, op.food ?? {}, !!op.from_lookup, makeFoodNameOf(settings)) }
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

// ---- 欄位（有原值可比對的 op）----

// 分類名稱：目錄有這個分類時為「上層／子分類」；同草稿新增（ref:）或目錄沒有時用草稿的名稱對照；
// 都沒有時依目錄狀態顯示「…」／「（無法讀取）」，不顯示 UUID。UUID 不分大小寫比對
function catName(s: SettingsPayload, list: CatalogList, id: string | null | undefined): string {
  if (!id) return '無'
  const key = id.startsWith('ref:') ? id : id.toLowerCase()
  if (Array.isArray(list) && list.some((c) => c.id === key)) return categoryLabel(list, key)
  const named = makeNameOf(s)(id)
  if (named !== id) return named
  return nameText(list, () => '（未知）')
}

const opField = (key: string, label: string, text: FieldSpec<SettingsItem>['text']): FieldSpec<SettingsItem> => ({
  key,
  label,
  text,
})
const unitOf = (op: SettingsOp) => NUTRIENTS.find((n) => n.key === op.nutrient)?.unit ?? ''

const OP_FIELDS: Record<string, FieldSpec<SettingsItem>[]> = {
  category_rename: [opField('name', '名稱', ({ op }) => op.name?.trim() || '—')],
  budget_rule_create: [
    opField('expense_category_id', '支出分類', ({ op, settings }, ctx) => catName(settings, ctx.expenseCats, op.expense_category_id)),
    opField('budget_id', '扣款預算', ({ op, settings }, ctx) => catName(settings, ctx.budgetCats, op.budget_id)),
    opField('effective_from', '生效日', ({ op }) => op.effective_from || '—'),
  ],
  nutrient_target_set: [
    opField('min', '下限', ({ op }) => targetSideText(op.min?.trim() || null, unitOf(op))),
    opField('max', '上限', ({ op }) => targetSideText(op.max?.trim() || null, unitOf(op))),
  ],
}

// 設定 op 的原值（目前資料庫的值），供欄位區比對與還原：
// 分類改名為目前名稱；預算規則為原本的扣款預算；營養門檻為原本的上下限。沒有原值時為 undefined
export function settingsOriginal({ op, index, settings }: SettingsItem): Partial<SettingsOp> | undefined {
  if (op.op === 'category_rename' && op.id) {
    const name = makeNameOf(settings)(op.id)
    return name !== op.id ? { name } : undefined
  }
  const before = settings.before?.[String(index)]
  if (!before) return undefined
  if (op.op === 'nutrient_target_set') return { min: before.min ?? null, max: before.max ?? null }
  if (op.op === 'budget_rule_create' && before.budget_id) return { budget_id: before.budget_id }
  return undefined
}

// 以受控欄位區（SettingsOpFields）編輯的 op；食品的新增與修改另用食品表單
export const SETTINGS_FIELD_OPS = [
  'category_create',
  'category_rename',
  'category_merge',
  'category_archive',
  'budget_rule_create',
  'nutrient_target_set',
  'food_archive',
]

const VALIDATORS: Record<string, (i: SettingsItem) => Record<string, string>> = {
  category_merge: ({ op }): Record<string, string> => (op.into ? {} : { into: '請選擇合併目標' }),
}

function settingsDef(name: string): ItemDef<SettingsItem> {
  const { label, build } = BUILDERS[name]
  const hasFood = name === 'food_create' || name === 'food_update'
  return {
    kind: `op:${name}`,
    label,
    row: build,
    fields: hasFood ? foodDetailFields<SettingsItem>((i) => i.op.food ?? undefined) : (OP_FIELDS[name] ?? []),
    validate: VALIDATORS[name],
  }
}

export const SETTINGS_DEFS: Record<string, ItemDef<SettingsItem>> = Object.fromEntries(
  Object.keys(BUILDERS).map((name) => [`op:${name}`, settingsDef(name)]),
)

// 未登錄的 op（例如已移除的 metric_*）：主要文字用 describeOp 的描述，沒有數值、差異與欄位
export function unknownSettingsDef(kind: SettingsKind): ItemDef<SettingsItem> {
  return {
    kind,
    label: '設定變更',
    row: (i) => row('設定變更', describeOp(i.op, i.settings, i.index)),
    fields: [],
  }
}
