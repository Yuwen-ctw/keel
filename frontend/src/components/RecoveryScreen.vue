<script setup lang="ts">
// 頁面檔案載入失敗時的整頁畫面；必須靜態引入（打包在主程式），檔案缺失時才顯示得出來。
import Button from './Button.vue'
import { recoveryState, repairAndReload, retry } from '../lib/chunkRecovery'
</script>

<template>
  <main v-if="recoveryState" class="recovery" role="alert">
    <template v-if="recoveryState.stage === 'repair'">
      <h1>網頁版本更新失敗</h1>
      <p>網頁剛更新到新版本，但這個頁面沒有載入成功。按下按鈕會清除這個網站的舊快取並重新載入。</p>
      <Button block @click="repairAndReload()">修復並重新載入</Button>
    </template>
    <template v-else-if="recoveryState.stage === 'offline'">
      <h1>目前離線</h1>
      <p>這個頁面還沒有下載到這台裝置，需要連上網路才能開啟。連上網路後按「再試一次」。</p>
      <Button block @click="retry()">再試一次</Button>
    </template>
    <template v-else>
      <h1>網頁無法載入</h1>
      <p>清除快取後仍然無法載入，這是程式的問題。請把以下資訊回報給開發者。</p>
      <dl>
        <dt>網址</dt>
        <dd>{{ recoveryState.url }}</dd>
        <dt>失敗的檔案</dt>
        <dd>{{ recoveryState.file || '（無法判斷）' }}</dd>
        <dt>時間</dt>
        <dd>{{ recoveryState.at }}</dd>
      </dl>
      <Button block @click="retry()">再試一次</Button>
    </template>
  </main>
</template>

<style scoped>
.recovery {
  box-sizing: border-box;
  max-width: var(--content-max);
  margin: 0 auto;
  padding: 48px var(--gutter);
  font-family: var(--font-sans);
  color: var(--text);
  background: var(--bg);
  display: flex;
  flex-direction: column;
  gap: 16px;
}
h1 {
  margin: 0;
  font-size: var(--fs-xl);
}
p {
  margin: 0;
  color: var(--text-muted);
  line-height: 1.6;
}
dl {
  margin: 0;
  padding: 12px;
  border-radius: var(--radius-card-sm);
  background: var(--bg-subtle);
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 6px 12px;
  font-size: var(--fs-body-sm);
}
dt {
  color: var(--text-muted);
}
dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
