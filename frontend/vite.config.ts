import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'
import { VitePWA } from 'vite-plugin-pwa'

export default defineConfig({
  // 版本資訊：Docker 建置時由 KEEL_COMMIT、KEEL_BUILT_AT 傳入（見 Dockerfile），本機開發為空字串。
  define: {
    __APP_COMMIT__: JSON.stringify(process.env.KEEL_COMMIT ?? ''),
    __APP_BUILT_AT__: JSON.stringify(process.env.KEEL_BUILT_AT ?? ''),
  },
  plugins: [
    vue(),
    VitePWA({
      // 新版先等待，由 lib/appUpdate 在換頁或回到分頁時接管；註冊也由 main.ts 自行處理。
      // virtual:pwa-register 需要 devDependency workbox-window，版本須與本套件使用的 workbox-build 相同（目前 7.4.1），
      // 升級 vite-plugin-pwa 時一併調整（查 node_modules/.pnpm 下的 workbox-build 版本）。
      registerType: 'prompt',
      injectRegister: false,
      // boot.js、boot.css 是啟動看門狗，主程式載入失敗時也要能從快取執行
      includeAssets: ['favicon.svg', 'icons/*.png', 'boot.js', 'boot.css'],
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
