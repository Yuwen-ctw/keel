import { computed, ref, type ComputedRef, type Ref, type ShallowRef } from 'vue'
import { AMEND_LOCKED, type AmendTarget, type Amendment } from '../amendmentEdit'
import type { DietAmendment, DietEntry, DietNewFood, EventDoc } from '../events'
import { mealFormValue, newFoodOptions } from '../mealForm'
import type { SheetEntry } from './events'
import { itemDef } from './registry'
import { updateEntry, type SheetState } from './sheet'
import type { ItemCtx } from './types'

const BLOCKED_MESSAGE = '食材尚未讀取完成，暫時無法儲存'

// 修改彈窗的表單接線：依項目給欄位區的 props 與事件，收集欄位區回報、不在值裡的狀態
// （飲食紀錄未完成的原因、食材讀取中），儲存前轉成項目層級的錯誤
export function useSheetForm(opts: {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  event: () => EventDoc<any>
  state: ShallowRef<SheetState | null>
  visible: ComputedRef<SheetEntry[]>
  ctx: ComputedRef<ItemCtx>
  saving: Ref<boolean>
  budgetCurrencyOf: (id: unknown) => string | undefined
}) {
  const { event, state, visible, ctx, saving, budgetCurrencyOf } = opts

  // 以項目 id 為鍵：飲食紀錄還不能儲存的原因（MealFields 的 invalid，空字串為可以）、食材讀取中或失敗（blocked）
  const invalid = ref<Record<number, string>>({})
  const blocked = ref<Record<number, boolean>>({})
  // 變更類項目的比較基準（開啟時算一次，欄位區以物件身分判斷外部換值，不每次重算）
  let originals = new Map<number, unknown>()

  const isChange = (e: SheetEntry) => e.source?.group === 'amendments'

  function originalOf(e: SheetEntry): unknown {
    if (!isChange(e) || !e.target) return undefined
    return e.kind === 'meal_entry' ? mealFormValue(e.target as unknown as DietEntry) : e.target
  }

  // 開啟時重設
  function reset(entries: SheetEntry[]) {
    originals = new Map(entries.map((e) => [e.id, originalOf(e)]))
    invalid.value = {}
    blocked.value = {}
  }

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const payload = computed<any>(() => event().payload ?? {})
  function amendmentOf(e: SheetEntry): Amendment | DietAmendment | undefined {
    if (!e.source) return undefined
    return event().kind === 'amendment'
      ? payload.value.finance?.amendments?.[e.source.index]
      : payload.value.diet?.amendments?.[e.source.index]
  }

  // 同一張草稿的新食品（品名欄可 @ 引用）：彈窗中目前的新食品內容
  const newFoods = computed(() =>
    newFoodOptions(visible.value.filter((e) => e.kind === 'new_food').map((e) => e.value as DietNewFood)),
  )

  // 目前項目的欄位區：作廢、找不到目標的項目沒有表單
  function formOf(e: SheetEntry | null) {
    return e && e.value !== null && !e.void ? (itemDef(e.kind).form ?? null) : null
  }

  const errorsOf = (e: SheetEntry) => state.value?.errors.get(e.id) ?? {}

  // 依種類給欄位區的 props：變更類項目有原值與鎖定欄位，收入修改提案不依帳戶改幣別，
  // 預算異動修改只列同幣別預算，草稿的投資交易判斷新標的，飲食草稿可引用新食品
  function formProps(e: SheetEntry): Record<string, unknown> {
    const p: Record<string, unknown> = { errors: errorsOf(e), disabled: saving.value }
    const change = isChange(e)
    if (change) p.original = originals.get(e.id)
    if (change && event().kind === 'amendment') {
      const target = (amendmentOf(e) as Amendment | undefined)?.target as AmendTarget | undefined
      p.locked = target ? AMEND_LOCKED[target] : []
    }
    if (e.kind === 'income' && change) p.keepCurrency = true
    if (e.kind === 'trade' && !change) p.isKnown = ctx.value.isKnownInstrument
    if (e.kind === 'budget_entry' && change) p.onlyCurrency = budgetCurrencyOf(e.target?.budget_id)
    if (e.kind === 'meal_entry' && !change && event().kind === 'meal') p.newFoods = newFoods.value
    return p
  }

  // 欄位區的事件都綁定該項目的 id。值的更新只接受目前顯示、未移除的項目：
  // KeepAlive 保留的背景表單仍有 watcher（例如目錄晚到時清除預算、依帳戶改幣別），
  // 它送來的更新一律忽略，背景項目與從未開過的項目一樣，由 normalizeUntouched 依目錄正規化。
  // 其他事件只接該種類欄位區會送出的，避免落到根元素成為原生事件監聽
  function formListeners(e: SheetEntry): Record<string, (v: never) => void> {
    const id = e.id
    const on: Record<string, (v: never) => void> = {
      'update:modelValue': (v: unknown) => {
        const s = state.value
        const cur = s?.entries.find((x) => x.id === id)
        if (!s || saving.value || s.current !== id || !cur || cur.removed) return
        state.value = updateEntry(s, id, v)
      },
    }
    if (e.kind === 'meal_entry') on.invalid = (v: string) => (invalid.value = { ...invalid.value, [id]: v })
    if (e.kind.startsWith('op:')) on.blocked = (v: boolean) => (blocked.value = { ...blocked.value, [id]: v })
    return on
  }

  // 項目移除時，它回報的狀態一併清掉
  function forget(id: number) {
    const { [id]: _i, ...restInvalid } = invalid.value
    const { [id]: _b, ...restBlocked } = blocked.value
    invalid.value = restInvalid
    blocked.value = restBlocked
  }

  // 儲存前的額外錯誤：欄位區回報的未完成狀態（移除的項目由 validateAll 略過）
  function extras(): Map<number, Record<string, string>> {
    const m = new Map<number, Record<string, string>>()
    for (const [id, reason] of Object.entries(invalid.value)) if (reason) m.set(Number(id), { '': reason })
    for (const [id, v] of Object.entries(blocked.value)) if (v) m.set(Number(id), { '': BLOCKED_MESSAGE })
    return m
  }

  return { reset, forget, isChange, amendmentOf, formOf, errorsOf, formProps, formListeners, extras }
}
