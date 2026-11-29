<script setup lang="ts">
import { computed } from 'vue'
import { formatNutrient, NUTRIENTS, type MealEntry } from '../lib/diet'
import { groupMeals, type MealGroupKey } from '../lib/mealGroups'
import FrozenTable from './FrozenTable.vue'
import TruncatedName from './TruncatedName.vue'

const props = defineProps<{ entries: MealEntry[] }>()
const open = defineModel<MealGroupKey[]>('open', { default: () => [] })
const emit = defineEmits<{ select: [entry: MealEntry] }>()

const grouped = computed(() => groupMeals(props.entries))
const isOpen = (k: MealGroupKey) => open.value.includes(k)
const toggle = (k: MealGroupKey) => {
  open.value = isOpen(k) ? open.value.filter((x) => x !== k) : [...open.value, k]
}
const isDraft = (m: MealEntry) => m.event_status === 'draft'
const OTHER_NUTRIENTS = NUTRIENTS.slice(1)
</script>

<template>
  <FrozenTable label="飲食紀錄">
    <thead>
      <tr>
        <th class="fz mdt-col">餐別</th>
        <th class="num hot">
          <span class="nh"><span>熱量</span><span class="nu">kcal</span></span>
        </th>
        <th v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num">
          <span class="nh"><span>{{ n.label }}</span><span class="nu">{{ n.unit }}</span></span>
        </th>
      </tr>
    </thead>
    <tbody>
      <template v-for="g in grouped.groups" :key="g.key">
        <tr class="mdt-group" data-testid="meal-group" @click="toggle(g.key)">
          <td class="fz mdt-col">
            <button type="button" class="mdt-head" :aria-expanded="isOpen(g.key)" @click.stop="toggle(g.key)">
              <span class="mdt-label">{{ g.label }} <span class="mdt-count">{{ g.entries.length }}</span></span>
              <svg
                class="mdt-chev"
                :class="{ on: isOpen(g.key) }"
                viewBox="0 0 24 24"
                width="22"
                height="22"
                fill="none"
                stroke="currentColor"
                stroke-width="2.5"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M9 6l6 6-6 6" />
              </svg>
            </button>
          </td>
          <td class="num hot" data-col="energy">{{ formatNutrient(g.total.energy) }}</td>
          <td v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num" :data-col="n.key">
            {{ formatNutrient(g.total[n.key]) }}
          </td>
        </tr>
        <template v-if="isOpen(g.key)">
          <tr
            v-for="m in g.entries"
            :key="m.id"
            class="mdt-row"
            data-testid="meal-row"
            :data-draft="isDraft(m) || undefined"
            @click="emit('select', m)"
          >
            <td class="fz mdt-col">
              <button type="button" class="mdt-item" @click.stop="emit('select', m)">
                <TruncatedName class="mdt-tn" :text="m.name" />
                <span v-if="isDraft(m)" class="badge">未入帳</span>
              </button>
            </td>
            <td class="num hot" data-col="energy">{{ formatNutrient(m.nutrients.energy) }}</td>
            <td v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num" :data-col="n.key">
              {{ formatNutrient(m.nutrients[n.key]) }}
            </td>
          </tr>
        </template>
      </template>
      <tr class="mdt-sum" data-testid="day-total">
        <td class="fz mdt-col">當日合計</td>
        <td class="num hot" data-col="energy">{{ formatNutrient(grouped.total.energy) }}</td>
        <td v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num" :data-col="n.key">
          {{ formatNutrient(grouped.total[n.key]) }}
        </td>
      </tr>
    </tbody>
  </FrozenTable>
</template>

<style scoped>
.mdt-col {
  width: 6.6em;
  min-width: 6.6em;
  max-width: 6.6em;
}
.mdt-group,
.mdt-row {
  cursor: pointer;
}
.mdt-group td {
  font-weight: 600;
}
.mdt-head,
.mdt-item {
  width: 100%;
  min-width: 0;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.mdt-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 4px;
}
.mdt-count {
  margin-left: 0.2em;
  color: var(--text-muted);
  font-weight: 400;
}
.mdt-chev {
  flex: none;
  color: var(--text-muted);
  transition: transform 0.15s;
}
.mdt-chev.on {
  transform: rotate(90deg);
}
.mdt-item {
  display: flex;
  align-items: center;
  gap: 4px;
}
.mdt-tn {
  flex: 1 1 0;
  min-width: 0;
}
.badge {
  flex: none;
  padding: 1px 6px;
  border-radius: var(--radius-pill);
  background: var(--warn-bg);
  color: var(--warn-text);
  font-size: var(--fs-2xs);
}
/* 草稿只讓內容變淡；凍結首欄的儲存格本身維持不透明 */
tr[data-draft] .fz > *,
tr[data-draft] td:not(.fz) {
  opacity: 0.55;
}
.mdt-sum td {
  font-weight: 700;
}
</style>
