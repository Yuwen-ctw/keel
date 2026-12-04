<script setup lang="ts">
import { useCachedResource } from '../../lib/useCachedResource'
import { todayTaipei, monthsAgo } from '../../lib/dates'

// 資產負債分頁：內容待實作，先在分頁開啟時查詢淨值與走勢（預設近一年、每月一點）
const today = todayTaipei()
useCachedResource(() => `/v1/reports/net-worth?as_of=${today}`)
useCachedResource(() => `/v1/reports/net-worth/series?from=${monthsAgo(today, 12)}&to=${today}&interval=month`)
</script>

<template>
  <section />
</template>
