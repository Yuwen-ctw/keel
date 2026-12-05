<script setup lang="ts">
import { provide } from 'vue'
import { moduleTab } from '../lib/moduleTab'
import { takeOverviewScroll } from '../lib/overviewNav'
import ModuleSwitch from '../components/ModuleSwitch.vue'
import FinanceOverview from './FinanceOverview.vue'
import DietOverview from './diet/DietOverview.vue'

// 要恢復的捲動位置只對這次換頁有效：換頁進入時取出，此時顯示財務才交給財務總覽，且只取用一次；
// 之後切換模組再掛載財務總覽不恢復
const taken = takeOverviewScroll()
let restore = moduleTab.value === 'diet' ? undefined : taken
provide('overviewRestore', () => {
  const top = restore
  restore = undefined
  return top
})
</script>

<template>
  <div>
    <div class="module-bar"><ModuleSwitch /></div>
    <DietOverview v-if="moduleTab === 'diet'" />
    <FinanceOverview v-else />
  </div>
</template>

<style scoped>
.module-bar { padding: 12px var(--gutter) 0; max-width: var(--content-max); margin: 0 auto; }
</style>
