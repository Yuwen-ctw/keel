<script setup lang="ts">
import { computed, ref } from 'vue'
import { todayTaipei, timeTaipei } from '../../lib/dates'
import {
  dietDraftSummary, formatNutrient, listMeals, MEAL_TAG_LABEL, NUTRIENTS, nutritionSummary,
  type MealEntry, type NutrientKey, type Target,
} from '../../lib/diet'
import { DIET_RANGES, rangeFor, type DietRange } from '../../lib/dietRanges'
import { useResource } from '../../lib/useResource'
import Card from '../../components/Card.vue'
import DraftCard from '../../components/DraftCard.vue'
import MealForm from '../../components/MealForm.vue'
import NutrientTrend from '../../components/NutrientTrend.vue'
import Sheet from '../../components/Sheet.vue'

const today = todayTaipei()

const todayRes = useResource(async () => {
  const [summary, meals, drafts] = await Promise.all([
    nutritionSummary(today, today, 'day'),
    listMeals({ from: today, to: today, includeDrafts: true }),
    dietDraftSummary(),
  ])
  return { summary, drafts, meals: [...meals].sort((a, b) => a.eaten_at.localeCompare(b.eaten_at)) }
})

const rangeKey = ref<DietRange>('2w')
const trendRes = useResource(() => {
  const r = rangeFor(rangeKey.value, today)
  return nutritionSummary(r.from, r.to, r.period).then((s) => ({ ...s, period: r.period }))
})
function pickRange(k: DietRange) {
  if (k === rangeKey.value) return
  rangeKey.value = k
  void trendRes.reload()
}

const todayGroup = computed(() => todayRes.data.value?.summary.groups[0] ?? null)
const todayTargets = computed(() => todayRes.data.value?.summary.targets ?? [])
const targetOf = (list: Target[], k: NutrientKey) => list.find((t) => t.nutrient === k && (t.min !== null || t.max !== null))

const todayRows = computed(() =>
  NUTRIENTS.map((n) => {
    const v = todayGroup.value?.values[n.key] ?? '0'
    const t = targetOf(todayTargets.value, n.key)
    const parts: string[] = []
    if (t?.min != null) parts.push(`下限 ${formatNutrient(t.min)}`)
    if (t?.max != null) parts.push(`上限 ${formatNutrient(t.max)}`)
    const alert = !!t && ((t.max != null && Number(v) > Number(t.max)) || (t.min != null && Number(v) < Number(t.min)))
    const text = parts.length ? `${formatNutrient(v)} / ${parts.join('、')} ${n.unit}` : `${formatNutrient(v)} ${n.unit}`
    return { key: n.key, label: n.label, text, alert }
  }),
)

const trends = computed(() => {
  const d = trendRes.data.value
  if (!d) return []
  const withTarget = NUTRIENTS.filter((n) => targetOf(d.targets, n.key))
  const list = withTarget.length ? withTarget : NUTRIENTS.filter((n) => n.key === 'energy' || n.key === 'protein')
  return list.map((n) => ({ key: n.key, target: targetOf(d.targets, n.key) }))
})
const recorded = computed(() => {
  const g = trendRes.data.value?.groups ?? []
  return { r: g.reduce((s, x) => s + x.recorded_days, 0), d: g.reduce((s, x) => s + x.days, 0) }
})

const isDraft = (m: MealEntry) => m.event_status === 'draft'
const selectedDraft = ref<string | null>(null)
const selectedPosted = ref<MealEntry | null>(null)
const draftOpen = computed({ get: () => selectedDraft.value !== null, set: (v) => { if (!v) selectedDraft.value = null } })
const postedOpen = computed({ get: () => selectedPosted.value !== null, set: (v) => { if (!v) selectedPosted.value = null } })
function open(m: MealEntry) {
  if (isDraft(m)) selectedDraft.value = m.event_id
  else selectedPosted.value = m
}
function reloadToday() {
  selectedDraft.value = null
  selectedPosted.value = null
  void todayRes.reload()
}
</script>

<template>
  <section class="page">
    <header class="head">
      <h1 class="title">總覽</h1>
      <span class="date">{{ today.replaceAll('-', '/') }}</span>
    </header>

    <div class="stack">
      <Card>
        <h2 class="h2">今日營養攝取</h2>
        <p v-if="todayRes.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="todayRes.reload()">重試</button>
        </p>
        <template v-else-if="todayRes.data.value">
          <div class="nut">
            <div v-for="r in todayRows" :key="r.key" class="n" :class="{ alert: r.alert }" :data-testid="`today-${r.key}`">
              <span class="nl">{{ r.label }}</span>
              <span class="nv">{{ r.text }}</span>
            </div>
          </div>
          <p v-if="todayRes.data.value.drafts.count > 0" class="muted">
            另有 {{ todayRes.data.value.drafts.count }} 筆、共 {{ formatNutrient(todayRes.data.value.drafts.energy) }} kcal 未入帳
          </p>
        </template>
        <p v-else-if="todayRes.loading.value" class="muted" role="status">載入中…</p>
      </Card>

      <Card v-if="todayRes.data.value && todayRes.data.value.meals.length">
        <h2 class="h2">今日飲食紀錄</h2>
        <button
          v-for="m in todayRes.data.value.meals"
          :key="m.id"
          type="button"
          class="meal tap"
          :class="{ draft: isDraft(m) }"
          data-testid="meal-row"
          @click="open(m)"
        >
          <span class="mt">{{ timeTaipei(m.eaten_at) }}</span>
          <span class="mn">{{ m.meal_tag ? MEAL_TAG_LABEL[m.meal_tag] + ' ' : '' }}{{ m.name }}</span>
          <span v-if="isDraft(m)" class="badge">未入帳</span>
          <span class="me">{{ formatNutrient(m.nutrients.energy) }} kcal</span>
        </button>
      </Card>

      <Card>
        <h2 class="h2">近期趨勢</h2>
        <div class="ranges" role="group" aria-label="區間">
          <button
            v-for="r in DIET_RANGES"
            :key="r.key"
            type="button"
            class="chip tap"
            :aria-pressed="rangeKey === r.key"
            @click="pickRange(r.key)"
          >{{ r.label }}</button>
        </div>
        <p v-if="trendRes.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="trendRes.reload()">重試</button>
        </p>
        <p v-else-if="trendRes.loading.value" class="muted" role="status" data-testid="trend-loading">載入中…</p>
        <template v-else-if="trendRes.data.value">
          <div class="trends">
            <NutrientTrend
              v-for="t in trends"
              :key="t.key"
              :groups="trendRes.data.value.groups"
              :nutrient="t.key"
              :target="t.target"
              :period="trendRes.data.value.period as 'day' | 'week' | 'month'"
            />
          </div>
          <p class="muted">記錄 {{ recorded.r }} / {{ recorded.d }} 天</p>
        </template>
      </Card>
    </div>

    <Sheet v-model="draftOpen" title="草稿">
      <DraftCard v-if="selectedDraft" :event-id="selectedDraft" @changed="(e) => (e.status !== 'draft' ? reloadToday() : void todayRes.reload())" />
    </Sheet>
    <Sheet v-model="postedOpen" title="修改飲食紀錄">
      <MealForm v-if="selectedPosted" mode="posted" :entry="selectedPosted" @saved="reloadToday" @cancel="postedOpen = false" />
    </Sheet>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; }
.head { display: flex; justify-content: space-between; align-items: center; padding: 0 4px 8px; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; }
.date { font-size: var(--fs-sm); color: var(--text-muted); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.h2 { font-size: var(--fs-body); font-weight: 600; margin: 0 0 8px; }
.nut { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px 12px; }
.n { display: flex; flex-direction: column; gap: 1px; }
.nl { font-size: var(--fs-sm); color: var(--text-muted); }
.nv { font-size: var(--fs-body-sm); font-weight: 600; font-variant-numeric: tabular-nums; }
.n.alert .nv { color: var(--danger); }
.meal { display: flex; align-items: center; gap: 8px; width: 100%; padding: 6px 0; border: 0; background: none; color: inherit; font: inherit; font-size: var(--fs-body-sm); text-align: left; cursor: pointer; }
.meal.draft { opacity: 0.55; }
.mt { color: var(--text-muted); font-variant-numeric: tabular-nums; font-size: var(--fs-sm); }
.mn { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.me { font-variant-numeric: tabular-nums; }
.badge { font-size: var(--fs-xs); padding: 0 6px; border: 1px solid var(--border-strong); border-radius: var(--radius-pill); color: var(--text-muted); }
.ranges { display: flex; gap: 6px; margin: 0 0 12px; flex-wrap: wrap; }
.trends { display: flex; flex-direction: column; gap: 16px; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chip { padding: 0 12px; border: 1px solid var(--border-strong); border-radius: var(--radius-pill); background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-md); cursor: pointer; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 8px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
