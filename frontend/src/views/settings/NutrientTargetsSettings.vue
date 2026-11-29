<script setup lang="ts">
import { reactive } from 'vue'
import { NUTRIENTS, listTargets, setTarget, type NutrientKey } from '../../lib/diet'
import { ApiError } from '../../lib/api'
import { useResource } from '../../lib/useResource'

interface Row {
  min: string
  max: string
  savedMin: string
  savedMax: string
  error: string
}

const rows = reactive<Record<string, Row>>({})
for (const n of NUTRIENTS) rows[n.key] = { min: '', max: '', savedMin: '', savedMax: '', error: '' }

const res = useResource(async () => {
  const targets = await listTargets()
  for (const t of targets) {
    const r = rows[t.nutrient]
    if (!r) continue
    r.min = r.savedMin = t.min ?? ''
    r.max = r.savedMax = t.max ?? ''
  }
  return targets
})

const NUM = /^\d+(\.\d+)?$/

async function save(key: NutrientKey) {
  const r = rows[key]
  const min = r.min.trim()
  const max = r.max.trim()
  if ((min && !NUM.test(min)) || (max && !NUM.test(max))) {
    r.error = '請輸入不小於 0 的數字'
    return
  }
  if (min && max && Number(min) > Number(max)) {
    r.error = '下限不可大於上限'
    return
  }
  r.error = ''
  if (min === r.savedMin && max === r.savedMax) return
  try {
    await setTarget(key, min || null, max || null)
    r.savedMin = min
    r.savedMax = max
  } catch (e) {
    r.error = e instanceof ApiError ? e.message : '發生錯誤，請稍後再試'
  }
}
</script>

<template>
  <div class="st-page">
    <p v-if="res.error.value" class="st-err" role="alert">
      {{ res.error.value.message }}
      <button type="button" class="st-link" @click="res.reload()">重試</button>
    </p>
    <p v-else-if="!res.data.value" class="st-muted">載入中…</p>
    <ul v-else class="st-list">
      <li v-for="n in NUTRIENTS" :key="n.key" class="st-row tg-row" data-testid="target-row">
        <span class="tg-name">{{ n.label }}（{{ n.unit }}）</span>
        <input
          v-model="rows[n.key].min"
          class="tg-in"
          type="text"
          inputmode="decimal"
          placeholder="下限"
          :aria-label="`${n.label} 下限`"
          @blur="save(n.key)"
        />
        <input
          v-model="rows[n.key].max"
          class="tg-in"
          type="text"
          inputmode="decimal"
          placeholder="上限"
          :aria-label="`${n.label} 上限`"
          @blur="save(n.key)"
        />
        <p v-if="rows[n.key].error" class="st-err tg-err" role="alert">{{ rows[n.key].error }}</p>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.tg-name {
  flex: 1;
  min-width: 110px;
}
.tg-in {
  width: 6.4rem;
  min-height: var(--tap);
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-card-sm);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
.tg-err {
  flex-basis: 100%;
}
</style>
