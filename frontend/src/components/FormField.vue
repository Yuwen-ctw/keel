<script setup lang="ts">
import ItemField from './ItemField.vue'

// 一般表單欄位：ItemField 不帶原值比對的寫法
defineProps<{ label: string; error?: string }>()
</script>

<template>
  <ItemField :label="label" :error="error"><slot /></ItemField>
</template>
