<script setup lang="ts">
import { moduleTab } from '../lib/moduleTab'
import ModuleSwitch from '../components/ModuleSwitch.vue'
import FinanceRecords from './FinanceRecords.vue'
import DietRecords from './diet/DietRecords.vue'
import { onMounted } from 'vue'
import { refreshCatalog } from '../lib/catalog'

// 進入紀錄頁時讓分類快取跟上其他裝置的異動（30 秒內最多一次）
onMounted(() => refreshCatalog())
</script>

<template>
  <div>
    <div class="module-bar"><ModuleSwitch /></div>
    <DietRecords v-if="moduleTab === 'diet'" />
    <FinanceRecords v-else />
  </div>
</template>

<style scoped>
.module-bar { padding: 12px var(--gutter) 0; max-width: var(--content-max); margin: 0 auto; }
</style>
