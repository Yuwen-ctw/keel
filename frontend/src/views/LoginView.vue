<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api } from '../lib/api'
import {
  authReady,
  completeGoogleLogin,
  emulatorLogin,
  isEmulator,
  isGoogleRedirectHash,
  signOutAll,
  startGoogleLogin,
} from '../lib/auth'
import { errorMessage } from '../lib/notice'
import { resetSession } from '../lib/session'
import Button from '../components/Button.vue'

const FORBIDDEN_MESSAGE = '此 Google 帳號沒有使用權限'

const router = useRouter()
const route = useRoute()
const emulator = ref(false)
const email = ref('')
// Google 登入回來（網址帶回傳）時一開始就是登入中，直到進入首頁或失敗
const busy = ref(isGoogleRedirectHash(location.hash))
// 使用中被後端以 403 forbidden 拒絕時，會帶 ?reason=forbidden 導回來
const error = ref(route.query.reason === 'forbidden' ? FORBIDDEN_MESSAGE : '')

// 登入後向後端確認身分（允許名單、帳號停用）；通過才進入應用。回傳是否已進入（沒有權限為 false）
async function enter(): Promise<boolean> {
  try {
    // 確認身分的同時預載總覽頁，縮短進入首頁的等待；預載失敗不影響登入
    await Promise.all([api('GET', '/v1/ping'), import('./OverviewView.vue').catch(() => {})])
  } catch (e) {
    // 無論哪種失敗都不能留著登入狀態，否則重新整理會略過登入頁
    await signOutAll().catch(() => {})
    if (e instanceof ApiError && e.status === 403 && e.code === 'forbidden') {
      error.value = FORBIDDEN_MESSAGE
      return false
    }
    throw e
  }
  resetSession() // 換人登入：不沿用上一位使用者的快取
  await router.replace('/overview')
  return true
}

function messageOf(e: unknown): string {
  return e instanceof ApiError ? e.message : e instanceof Error && e.message ? e.message : errorMessage(e)
}

onMounted(async () => {
  // 先擷取再立刻清掉網址上的 #id_token／#error，即使後面初始化失敗，權杖也不會留在網址列
  const hash = location.hash
  if (isGoogleRedirectHash(hash)) history.replaceState(history.state, '', location.pathname + location.search)
  // 說明已顯示；拿掉 ?reason，重新整理或返回時不會再出現過期的訊息
  if (route.query.reason) void router.replace({ path: '/login' })
  try {
    await authReady()
  } catch (e) {
    error.value = messageOf(e) || '無法取得登入設定，請稍後再試'
    busy.value = false
    return
  }
  emulator.value = isEmulator()
  let entered = false
  try {
    if (await completeGoogleLogin(hash)) {
      busy.value = true
      entered = await enter()
    }
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    // 成功時維持登入中直到離開登入頁
    if (!entered) busy.value = false
  }
})

async function submitEmulator() {
  busy.value = true
  error.value = ''
  let entered = false
  try {
    await emulatorLogin(email.value.trim())
    entered = await enter()
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    if (!entered) busy.value = false
  }
}

function google() {
  error.value = ''
  try {
    startGoogleLogin()
  } catch (e) {
    error.value = e instanceof Error ? e.message : errorMessage(e)
  }
}
</script>

<template>
  <div class="login">
    <form v-if="emulator" class="box" @submit.prevent="submitEmulator">
      <h1 class="brand">Keel</h1>
      <p class="hint">本機模擬器登入，輸入任意 email</p>
      <label class="field">
        <span class="label">Email</span>
        <input v-model="email" type="email" autocomplete="email" autocapitalize="none" required />
      </label>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <Button type="submit" block :disabled="busy">{{ busy ? '登入中…' : '登入' }}</Button>
    </form>
    <div v-else class="box">
      <h1 class="brand">Keel</h1>
      <p v-if="busy" class="pending" role="status"><span class="spinner" aria-hidden="true" />登入中…</p>
      <template v-else>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
        <Button block @click="google">使用 Google 登入</Button>
      </template>
    </div>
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
  font-size: var(--fs-3xl);
  font-weight: 700;
  color: var(--accent);
}
.hint {
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.label {
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.error {
  font-size: var(--fs-md);
  color: var(--danger);
}
.pending {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  min-height: var(--tap);
  margin: 0;
  color: var(--text-muted);
}
.spinner {
  width: 18px;
  height: 18px;
  border: 2px solid var(--border-strong);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .spinner {
    animation: none;
  }
}
</style>
