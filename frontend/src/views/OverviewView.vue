<script setup lang="ts">
import { moduleTab } from '../lib/moduleTab'
import ModuleSwitch from '../components/ModuleSwitch.vue'
import FinanceOverview from './FinanceOverview.vue'
import DietOverview from './diet/DietOverview.vue'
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
