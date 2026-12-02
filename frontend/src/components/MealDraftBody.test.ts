import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, ref } from 'vue'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
import MealDraftBody from './MealDraftBody.vue'
import type { EventDoc } from '../lib/events'

const nut = (energy: string, protein = '10') => ({
  energy, protein, fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2',
})

const mealEvent = (): EventDoc => ({
  id: 'e1',
  kind: 'meal',
  status: 'draft',
  occurred_on: '2026-11-26',
  note: '',
  payload: {
    diet: {
      entries: [
        { id: 'a', eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: null, food_ref: 'ref:noodle', quantity: '1.5', unit: '碗', nutrients: nut('650'), source: 'estimate', note: '' },
        { id: 'b', eaten_at: '2026-11-26T08:05:00+08:00', meal_tag: 'breakfast', name: '豆漿', food_id: 'f1', food_name: '統一豆漿', quantity: '1', unit: '杯', nutrients: nut('120', '8'), source: 'food', note: '' },
      ],
      new_foods: [
        { ref: 'noodle', save: true, food: { name: '牛肉麵', brand: '老張' } },
        { ref: 'milk', save: true, food: { name: '豆漿', brand: '' } },
      ],
    },
  },
})

describe('MealDraftBody', () => {
  it('每筆紀錄一列，估算的列有「估算」標示', () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('12:30')
    expect(rows[0].text()).toContain('午餐')
    expect(rows[0].text()).toContain('牛肉麵')
    expect(rows[0].text()).toContain('1.5 碗')
    expect(rows[0].text()).toContain('650')
    expect(rows[0].text()).toContain('模型估算')
    expect(rows[1].text()).not.toContain('模型估算')
  })

  it('點列展開九項營養素', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    expect(w.text()).not.toContain('膳食纖維')
    await w.find('[data-testid="meal-row"] button').trigger('click')
    expect(w.text()).toContain('膳食纖維')
    expect(w.text()).toContain('飽和脂肪')
  })

  it('取消勾選第一個新食物，emit 的 payload new_foods[0].save 為 false', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    expect(w.text()).toContain('加入食品資料庫')
    expect(w.text()).toContain('老張')
    await w.findAll('input[type="checkbox"]')[0].setValue(false)
    const payload = w.emitted('update')![0][0] as { diet: { new_foods: { save: boolean }[]; entries: unknown[] } }
    expect(payload.diet.new_foods[0].save).toBe(false)
    expect(payload.diet.new_foods[1].save).toBe(true)
    expect(payload.diet.entries).toHaveLength(2)
  })

  it('不可編輯時勾選框 disabled', () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: false } })
    expect(w.find('input[type="checkbox"]').attributes('disabled')).toBeDefined()
  })

  it('修改提案草稿：顯示 current → preview', () => {
    const ev: EventDoc = {
      id: 'e2', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: {
          amendments: [
            { target_id: 'a', set: { quantity: '2' }, current: { name: '牛肉麵', nutrients: nut('650') }, preview: { name: '牛肉麵', nutrients: nut('1300') } },
            { target_id: 'b', void: true, set: {}, current: { name: '豆漿', nutrients: nut('120') }, preview: { name: '豆漿', nutrients: nut('120') } },
          ],
        },
      },
    }
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    expect(w.text()).toContain('650 → 1,300')
    expect(w.text()).toContain('作廢')
  })

  it('修改提案只剩一項且不能編輯（作廢或沒有預覽）時不顯示「修改」，有多項時才顯示', () => {
    const am = (a: object[]): EventDoc => ({
      id: 'e3', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '', payload: { diet: { amendments: a as never } },
    })
    const voided = { target_id: 'b', void: true, set: {}, current: { name: '豆漿', nutrients: nut('120') } }
    const noPreview = { target_id: 'a', set: {}, current: { name: '牛肉麵', nutrients: nut('650') } }
    const edit = { target_id: 'a', set: { quantity: '2' }, current: { name: '牛肉麵', nutrients: nut('650') }, preview: { name: '牛肉麵', nutrients: nut('1300') } }
    const count = (a: object[]) =>
      mount(MealDraftBody, { props: { event: am(a), editable: true, editableAmendments: true } }).findAll('button').filter((b) => b.text() === '修改').length
    expect(count([voided])).toBe(0)
    expect(count([noPreview])).toBe(0)
    expect(count([edit])).toBe(1)
    expect(count([voided, edit])).toBe(2)
  })

  it('修改提案改了明細：逐項列出用量變動、新增與移除', () => {
    const c = (name: string, food_id: string | null, quantity: string, unit = 'g') => ({
      id: `${name}-${quantity}`, name, food_id, quantity, unit, nutrients: nut('10'), source: food_id ? 'tfda' : 'estimate',
    })
    const ev: EventDoc = {
      id: 'e3', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: {
          amendments: [{
            target_id: 'a', set: { components: [] },
            current: { name: '炒高麗菜', nutrients: nut('130'), components: [c('高麗菜', 't1', '150'), c('沙拉油', null, '10'), c('醬油', null, '1', '小匙')] },
            preview: { name: '炒高麗菜', nutrients: nut('150'), components: [c('高麗菜', 't1', '200'), c('醬油', null, '1', '小匙'), c('紅蘿蔔', 't2', '20')] },
          }],
        },
      },
    }
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    const t = w.text()
    expect(t).toContain('高麗菜 150 g → 200 g')
    expect(t).toContain('新增 紅蘿蔔 20 g')
    expect(t).toContain('移除 沙拉油')
    expect(t).not.toContain('醬油')
  })

  it('明細沒有變動時不列明細', () => {
    const comps = [{ id: 'x', name: '高麗菜', food_id: 't1', quantity: '150', unit: 'g', nutrients: nut('10'), source: 'tfda' }]
    const ev: EventDoc = {
      id: 'e4', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: {
          amendments: [{
            target_id: 'a', set: { name: '清炒高麗菜' },
            current: { name: '炒高麗菜', nutrients: nut('130'), components: comps },
            preview: { name: '清炒高麗菜', nutrients: nut('130'), components: comps.map((x) => ({ ...x, id: 'y' })) },
          }],
        },
      },
    }
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    expect(w.text()).not.toContain('150 g')
    expect(w.text()).not.toContain('新增')
  })

  it('已確認的修改提案：顯示 before → preview', () => {
    const ev: EventDoc = {
      id: 'e2', kind: 'meal_amendment', status: 'confirmed', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: { amendments: [{ target_id: 'a', set: { quantity: '2' }, before: { name: '牛肉麵', nutrients: nut('650') }, preview: { name: '牛肉麵', nutrients: nut('1300') } }] },
      },
    }
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    expect(w.text()).toContain('650 → 1,300')
  })
})

describe('MealDraftBody 食品資料庫引用', () => {
  type Payload = { diet: { entries: Record<string, unknown>[]; new_foods: unknown[] } }
  const twoRefs = (): EventDoc => {
    const ev = mealEvent()
    const b = ev.payload!.diet!.entries![1]
    ev.payload!.diet!.entries!.push({ ...b, id: 'c', name: '豆漿第二杯' })
    return ev
  }
  const expand = async (w: ReturnType<typeof mount>, i: number) => {
    await w.findAll('[data-testid="meal-row"] button')[i].trigger('click')
  }
  const refBox = (w: ReturnType<typeof mount>) => w.find('[data-testid="food-ref"] input[type="checkbox"]')

  it('有 food_id 的紀錄展開後顯示引用勾選框，預設勾選', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    expect(w.find('[data-testid="food-ref"]').exists()).toBe(false)
    await expand(w, 1)
    expect(w.find('[data-testid="food-ref"]').text()).toContain('引用：食品資料庫／統一豆漿')
    expect((refBox(w).element as HTMLInputElement).checked).toBe(true)
  })

  it('估算紀錄（沒有 food_id）展開後不顯示引用勾選框', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    await expand(w, 0)
    expect(w.find('[data-testid="food-ref"]').exists()).toBe(false)
  })

  it('取消勾選：food_id 為 null，營養、份量、來源不變，其他內容原樣', async () => {
    const ev = mealEvent()
    const w = mount(MealDraftBody, { props: { event: ev, editable: true } })
    await expand(w, 1)
    await refBox(w).setValue(false)
    const p = w.emitted('update')![0][0] as Payload
    const e = p.diet.entries[1]
    expect(e.food_id).toBeNull()
    expect(e.nutrients).toEqual(ev.payload!.diet!.entries![1].nutrients)
    expect([e.quantity, e.unit, e.source]).toEqual(['1', '杯', 'food'])
    expect(p.diet.entries[0]).toEqual(ev.payload!.diet!.entries![0])
    expect(p.diet.new_foods).toEqual(ev.payload!.diet!.new_foods)
  })

  it('取消後 props 更新為未引用：勾選框仍在且未勾選；再勾選還原 food_id、不帶 nutrients', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    await expand(w, 1)
    await refBox(w).setValue(false)
    const unlinked = mealEvent()
    unlinked.payload!.diet!.entries![1] = { ...unlinked.payload!.diet!.entries![1], food_id: null, food_name: null }
    await w.setProps({ event: unlinked })
    expect(w.find('[data-testid="food-ref"]').text()).toContain('統一豆漿')
    expect((refBox(w).element as HTMLInputElement).checked).toBe(false)
    await refBox(w).setValue(true)
    const e = (w.emitted('update')![1][0] as Payload).diet.entries[1]
    expect(e.food_id).toBe('f1')
    expect('nutrients' in e).toBe(false)
  })

  it('重新掛載後未引用的紀錄不顯示引用勾選框', async () => {
    const ev = mealEvent()
    ev.payload!.diet!.entries![1] = { ...ev.payload!.diet!.entries![1], food_id: null, food_name: null }
    const w = mount(MealDraftBody, { props: { event: ev, editable: true } })
    await expand(w, 1)
    expect(w.find('[data-testid="food-ref"]').exists()).toBe(false)
  })

  it('不可編輯時引用勾選框 disabled', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: false } })
    await expand(w, 1)
    expect(refBox(w).attributes('disabled')).toBeDefined()
  })

  it('沒有份量或單位的紀錄不顯示引用勾選框', async () => {
    const ev = mealEvent()
    ev.payload!.diet!.entries![1] = { ...ev.payload!.diet!.entries![1], unit: null }
    const w = mount(MealDraftBody, { props: { event: ev, editable: true } })
    await expand(w, 1)
    expect(w.find('[data-testid="food-ref"]').exists()).toBe(false)
  })

  it('兩筆引用同一食品：取消第一筆不影響第二筆', async () => {
    const w = mount(MealDraftBody, { props: { event: twoRefs(), editable: true } })
    await expand(w, 1)
    await refBox(w).setValue(false)
    const p = w.emitted('update')![0][0] as Payload
    expect(p.diet.entries[1].food_id).toBeNull()
    expect(p.diet.entries[2].food_id).toBe('f1')
  })
})

describe('MealDraftBody 已確認的飲食紀錄', () => {
  it('顯示引用狀態，勾選框停用', async () => {
    const ev = mealEvent()
    ev.status = 'confirmed'
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    await w.findAll('[data-testid="meal-row"] button')[1].trigger('click')
    expect(w.find('[data-testid="food-ref"]').text()).toContain('統一豆漿')
    expect(w.find('[data-testid="food-ref"] input').attributes('disabled')).toBeDefined()
  })
})

describe('MealDraftBody 取消引用的記憶', () => {
  type Payload = { diet: { entries: Record<string, unknown>[] } }
  const unlinkSecond = async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    await w.findAll('[data-testid="meal-row"] button')[1].trigger('click')
    await w.find('[data-testid="food-ref"] input').setValue(false)
    expect((w.emitted('update')![0][0] as Payload).diet.entries[1].food_id).toBeNull()
    return w
  }

  it('草稿被改寫、同位置換成別筆紀錄：不顯示原本食品的引用', async () => {
    const w = await unlinkSecond()
    const other = mealEvent()
    other.payload!.diet!.entries![1] = { ...other.payload!.diet!.entries![1], name: '米漿', food_id: null, food_name: null }
    await w.setProps({ event: other })
    expect(w.find('[data-testid="food-ref"]').exists()).toBe(false)
  })

  it('取消引用後草稿被確認：不顯示可勾回的引用', async () => {
    const w = await unlinkSecond()
    const confirmed = mealEvent()
    confirmed.status = 'confirmed'
    confirmed.payload!.diet!.entries![1] = { ...confirmed.payload!.diet!.entries![1], food_id: null, food_name: null }
    await w.setProps({ event: confirmed, editable: false })
    expect(w.find('[data-testid="food-ref"]').exists()).toBe(false)
  })
})

describe('MealDraftBody 勾選框跟隨資料', () => {
  it('送出後資料沒變（例如儲存失敗）：引用勾選框維持勾選', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    await w.findAll('[data-testid="meal-row"] button')[1].trigger('click')
    const box = w.find('[data-testid="food-ref"] input')
    await box.setValue(false)
    expect(w.emitted('update')).toHaveLength(1)
    expect((box.element as HTMLInputElement).checked).toBe(true)
  })

  it('送出後資料沒變：加入食品資料庫勾選框維持原值', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    const box = w.findAll('input[type="checkbox"]')[0]
    await box.setValue(false)
    expect(w.emitted('update')).toHaveLength(1)
    expect((box.element as HTMLInputElement).checked).toBe(true)
  })
})

describe('MealDraftBody 拆解明細', () => {
  const cnut = (energy: string) => ({
    energy, protein: '1', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
  })
  const dishEvent = (): EventDoc => ({
    id: 'e1', kind: 'meal', status: 'draft', occurred_on: '2026-11-26', note: '',
    payload: {
      diet: {
        entries: [
          {
            id: 'a', eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '炒高麗菜', food_id: null, food_ref: null,
            quantity: '1', unit: '盤', nutrients: cnut('122.9'), source: 'breakdown', note: '',
            components: [
              { id: 'c1', name: '高麗菜', food_id: 't1', food_name: '高麗菜', owner: 'tfda', quantity: '150', unit: 'g', nutrients: cnut('34.5'), source: 'tfda' },
              { id: 'c2', name: '沙拉油', food_id: null, food_name: null, owner: null, quantity: '10', unit: 'g', nutrients: cnut('88.4'), source: 'estimate' },
            ],
          },
          { id: 'b', eaten_at: '2026-11-26T08:05:00+08:00', meal_tag: 'breakfast', name: '豆漿', food_id: 'f1', food_name: '統一豆漿', quantity: '1', unit: '杯', nutrients: nut('120', '8'), source: 'food', note: '', components: [] },
        ],
        new_foods: [{ ref: 'milk', save: true, food: { name: '豆漿', brand: '' } }],
      },
    },
  })
  type Sent = { diet: { entries: Record<string, unknown>[]; new_foods: { save: boolean }[] } }

  it('有明細的紀錄顯示明細編輯，沒有明細的不顯示', () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: true } })
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows[0].findAll('[data-testid="component-row"]')).toHaveLength(2)
    expect(rows[1].find('[data-testid="component-row"]').exists()).toBe(false)
  })

  it('修改明細用量：emit 含新 components 的整份 payload，該筆不帶 nutrients 與 source', async () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: true } })
    await w.find('[data-testid="component-row"] input').setValue('300')
    const sent = w.emitted('update')!.at(-1)![0] as Sent
    const [a, b] = sent.diet.entries
    expect((a.components as { quantity: string }[])[0].quantity).toBe('300')
    expect((a.components as { quantity: string }[])[1].quantity).toBe('10')
    expect('nutrients' in a).toBe(false)
    expect('source' in a).toBe(false)
    expect(a.quantity).toBe('1')
    expect(b.nutrients).toEqual(nut('120', '8'))
    expect(sent.diet.new_foods).toHaveLength(1)
  })

  it('其他操作（取消加入食品資料庫）送出時，有明細的紀錄同樣不帶 nutrients', async () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: true } })
    await w.find('.foods input[type="checkbox"]').setValue(false)
    const sent = w.emitted('update')!.at(-1)![0] as Sent
    expect('nutrients' in sent.diet.entries[0]).toBe(false)
    expect(sent.diet.entries[0].components).toHaveLength(2)
    expect(sent.diet.new_foods[0].save).toBe(false)
  })

  it('寫回結束後（例如失敗、資料沒變）明細回到 props 的內容', async () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: true } })
    await w.find('[data-testid="component-row"] input').setValue('300')
    await w.setProps({ editable: false })
    await w.setProps({ editable: true })
    expect((w.find('[data-testid="component-row"] input').element as HTMLInputElement).value).toBe('150')
    expect(w.find('[data-testid="components-total"] [data-col="energy"]').text()).toBe('122.9')
  })

  it('有明細的紀錄：點標題列不顯示營養素格，明細表格直接顯示九種營養素', async () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: true } })
    const row = w.findAll('[data-testid="meal-row"]')[0]
    await row.find('button.line').trigger('click')
    expect(row.find('.ng').exists()).toBe(false)
    expect(row.find('[data-testid="components-total"] [data-col="fiber"]').exists()).toBe(true)
  })

  describe('替換後寫回', () => {
    const oil = { id: 't5', name: '橄欖油', owner: 'tfda', brand: '', base_amount: '100', base_unit: 'ml', units: [], source: 'tfda', nutrients: cnut('880') }
    // 伺服器寫回成功後回傳的草稿：第二項換成橄欖油 100 ml
    const replaced = (): EventDoc => {
      const ev = dishEvent()
      const e = (ev.payload!.diet!.entries as { components: object[] }[])[0]
      e.components[1] = { id: 'c9', name: '橄欖油', food_id: 't5', food_name: '橄欖油', owner: 'tfda', quantity: '100', unit: 'ml', nutrients: cnut('880'), source: 'tfda' }
      return ev
    }
    async function replaceOil(w: ReturnType<typeof mount>) {
      vi.useFakeTimers()
      apiMock.mockResolvedValue({ foods: [oil], has_more: false })
      const part = w.findAll('[data-testid="component-row"]')[1]
      await part.find('[data-testid="component-replace"]').trigger('click')
      await w.find('input[type="search"]').setValue('橄欖油')
      vi.advanceTimersByTime(300)
      await flushPromises()
      await w.find('[data-testid="food-pick"]').trigger('click')
      vi.useRealTimers()
    }
    const qty = (w: ReturnType<typeof mount>) => w.findAll('[data-testid="component-row"]')[1].find('input')
    // 模擬草稿卡片：收到 update 立即設為寫回中（不可編輯），finish 時換上伺服器內容並恢復可編輯
    function mountCard() {
      const event = ref(dishEvent())
      const editable = ref(true)
      const Card = defineComponent({
        setup: () => () => h(MealDraftBody, { event: event.value, editable: editable.value, onUpdate: () => { editable.value = false } }),
      })
      const w = mount(Card, { attachTo: document.body })
      const finish = async (next?: EventDoc) => {
        if (next) event.value = next
        await flushPromises()
        editable.value = true
        await flushPromises()
      }
      return { w, finish }
    }

    it('寫回成功重建後，待確認標示保留，用量框取得焦點', async () => {
      const { w, finish } = mountCard()
      await replaceOil(w)
      expect(document.activeElement).not.toBe(qty(w).element)
      await finish(replaced())
      expect(qty(w).attributes('data-review')).toBe('true')
      expect(document.activeElement).toBe(qty(w).element)
      w.unmount()
    })

    it('寫回失敗回到原內容時，原本那項不顯示待確認、不搶焦點', async () => {
      const { w, finish } = mountCard()
      await replaceOil(w)
      await finish()
      expect(w.findAll('[data-testid="component-row"]')[1].text()).toContain('沙拉油')
      expect(qty(w).attributes('data-review')).toBeUndefined()
      expect(document.activeElement).not.toBe(qty(w).element)
      w.unmount()
    })
  })

  it('寫回中（不可編輯）替換鈕停用', () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: false } })
    expect(w.find('[data-testid="component-replace"]').attributes('disabled')).toBeDefined()
  })

  it('不可編輯時明細用量停用', () => {
    const w = mount(MealDraftBody, { props: { event: dishEvent(), editable: false } })
    expect(w.find('[data-testid="component-row"] input').attributes('disabled')).toBeDefined()
  })

  describe('修改提案的逐項修改', () => {
    const amendEvent = (): EventDoc => ({
      id: 'e2', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: {
          amendments: [
            { target_id: 'a', set: { quantity: '2' }, current: { name: '牛肉麵', nutrients: nut('650') }, preview: { name: '牛肉麵', nutrients: nut('1300') } },
            { target_id: 'b', set: { name: 'x' }, preview: { name: 'x', nutrients: nut('1') } },
          ],
        },
      },
    })
    const editBtns = (w: ReturnType<typeof mount>) => w.findAll('button').filter((b) => b.text() === '修改')

    it('草稿修改提案列有修改並發出 edit-amendment', async () => {
      const w = mount(MealDraftBody, { props: { event: amendEvent(), editable: true, editableAmendments: true } })
      await editBtns(w)[0].trigger('click')
      expect(w.emitted('edit-amendment')![0]).toEqual([0])
    })

    it('沒有 current 的列沒有修改', () => {
      const w = mount(MealDraftBody, { props: { event: amendEvent(), editable: true, editableAmendments: true } })
      expect(editBtns(w)).toHaveLength(1)
    })

    it('editableAmendments 為 false 時修改停用', () => {
      const w = mount(MealDraftBody, { props: { event: amendEvent(), editable: true, editableAmendments: false } })
      expect(editBtns(w)[0].attributes('disabled')).toBeDefined()
    })
  })
})
