<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, getToken, setToken } from '../lib/api'
import { errorMessage } from '../lib/notice'
import { resetSession } from '../lib/session'
import Button from '../components/Button.vue'

// 開發模式登入：token 為 dev:<名稱>
const router = useRouter()
const name = ref('')
const busy = ref(false)
const error = ref('')

async function submit() {
  const n = name.value.trim()
  if (!n) {
    error.value = '請輸入名稱'
    return
  }
  busy.value = true
  error.value = ''
  setToken('dev:' + n)
  try {
    await api('GET', '/v1/ping')
    resetSession() // 換人登入：不沿用上一位使用者的快取
    await router.replace('/chat')
  } catch (e) {
    if (getToken()) setToken(null)
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="login">
    <form class="box" @submit.prevent="submit">
      <h1 class="brand">Keel</h1>
      <p class="hint">開發模式登入，輸入名稱即可</p>
      <label class="field">
        <span class="label">名稱</span>
        <input v-model="name" autocomplete="username" autocapitalize="none" required />
      </label>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <Button type="submit" block :disabled="busy">{{ busy ? '登入中…' : '登入' }}</Button>
    </form>
  </div>
</template>

<style scoped>
.login {
  min-height: 100dvh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--gutter);
}
.box {
  width: 100%;
  max-width: 360px;
  display: flex;
  flex-direction: column;
  gap: 14px;
  background: var(--bg);
  border-radius: var(--radius-card);
  padding: 24px 20px;
}
.brand {
  font-size: 28px;
  font-weight: 700;
  color: var(--accent);
}
.hint {
  font-size: 13px;
  color: var(--text-muted);
}
.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.label {
  font-size: 13px;
  color: var(--text-muted);
}
.error {
  font-size: 13px;
  color: var(--danger);
}
</style>
