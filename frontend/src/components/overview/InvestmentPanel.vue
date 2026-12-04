<script setup lang="ts">
import { useCachedResource } from '../../lib/useCachedResource'
import { todayTaipei } from '../../lib/dates'

// 投資組合分頁：內容待實作，先在分頁開啟時查詢投資摘要
const today = todayTaipei()
useCachedResource(() => `/v1/investments/summary?as_of=${today}`)
</script>

<template>
  <section />
</template>
