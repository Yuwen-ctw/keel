import { readFileSync } from 'node:fs'
import vue from '@vitejs/plugin-vue'
import type { Plugin } from 'vite'
import { defineConfig } from 'vitest/config'
import { VitePWA } from 'vite-plugin-pwa'

const BOOT_PLACEHOLDER = '<!--keel-boot-watchdog-->'

// 把啟動看門狗（src/bootWatchdog.js）內嵌進 index.html 的佔位註解，放在所有樣式表與腳本之前。
// 外部檔案會和主程式一起卡在 service worker 或網路，內嵌才保證會執行；CSP 由後端依內容雜湊放行（server.Site）。
function inlineBootWatchdog(): Plugin {
  return {
    name: 'keel-inline-boot-watchdog',
    transformIndexHtml: {
      order: 'pre',
      handler(html) {
        const code = readFileSync(new URL('./src/bootWatchdog.js', import.meta.url), 'utf8')
        if (!html.includes(BOOT_PLACEHOLDER)) throw new Error(`index.html 缺少 ${BOOT_PLACEHOLDER}`)
        if (/<\/script/i.test(code)) throw new Error('src/bootWatchdog.js 不可含有 script 結束標籤')
        return html.replace(BOOT_PLACEHOLDER, () => `<script>${code}</script>`)
      },
    },
  }
}

export default defineConfig({
  // 版本資訊：Docker 建置時由 KEEL_COMMIT、KEEL_BUILT_AT 傳入（見 Dockerfile），本機開發為空字串。
  define: {
    __APP_COMMIT__: JSON.stringify(process.env.KEEL_COMMIT ?? ''),
    __APP_BUILT_AT__: JSON.stringify(process.env.KEEL_BUILT_AT ?? ''),
  },
  plugins: [
    vue(),
    inlineBootWatchdog(),
    VitePWA({
      // 新版先等待，由 lib/appUpdate 在換頁或回到分頁時接管；註冊也由 main.ts 自行處理。
      // virtual:pwa-register 需要 devDependency workbox-window，src/sw.ts 需要 workbox-precaching、workbox-core，
      // 版本都須與本套件使用的 workbox-build 相同（目前 7.4.1），升級 vite-plugin-pwa 時一併調整（查 node_modules/.pnpm 下的 workbox-build 版本）。
      registerType: 'prompt',
      injectRegister: false,
      // 自訂 service worker：查快取太久時改走網路（見 src/lib/swRespond.ts）
      strategies: 'injectManifest',
      srcDir: 'src',
      filename: 'sw.ts',
      includeAssets: ['favicon.svg', 'icons/*.png'],
      manifest: {
        name: 'Keel',
        short_name: 'Keel',
        description: '個人財務記帳',
        lang: 'zh-Hant-TW',
        theme_color: '#0F766E',
        background_color: '#FFFFFF',
        display: 'standalone',
        start_url: '/',
        icons: [
          { src: 'icons/icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
          { src: 'icons/icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
          { src: 'icons/icon-maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
          { src: 'favicon.svg', sizes: 'any', type: 'image/svg+xml', purpose: 'any' },
        ],
      },
    }),
  ],
  server: {
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
  },
})
