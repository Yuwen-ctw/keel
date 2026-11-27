<script setup lang="ts">
import { moduleTab } from '../lib/moduleTab'
import ModuleSwitch from '../components/ModuleSwitch.vue'
import FinanceRecords from './FinanceRecords.vue'
import DietRecords from './diet/DietRecords.vue'
</script>

<template>
  <div>
    <div class="switch"><ModuleSwitch /></div>
    <DietRecords v-if="moduleTab === 'diet'" />
    <FinanceRecords v-else />
  </div>
</template>

<style scoped>
.switch { padding: 12px var(--gutter) 0; max-width: var(--content-max); margin: 0 auto; }
</style>
