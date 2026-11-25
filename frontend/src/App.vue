<script setup lang="ts">
import { useRoute } from 'vue-router'
import AppShell from './components/AppShell.vue'

const route = useRoute()
</script>

<template>
  <!-- 初始導覽完成前 route 是 START_LOCATION（matched 為空），此時不掛 AppShell，避免登入頁發出外殼的請求 -->
  <template v-if="route.matched.length">
    <router-view v-if="route.meta.public" />
    <AppShell v-else>
      <router-view />
    </AppShell>
  </template>
</template>
