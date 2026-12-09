/// <reference lib="webworker" />
// 自訂 service worker（vite-plugin-pwa injectManifest）：預先快取建置產物，回應時查快取太久就改走網路（規則見 lib/swRespond）。
import { cacheNames } from 'workbox-core'
import { cleanupOutdatedCaches, getCacheKeyForURL, precache } from 'workbox-precaching'
import { precacheKey, respond } from './lib/swRespond'

declare let self: ServiceWorkerGlobalScope

precache(self.__WB_MANIFEST)
cleanupOutdatedCaches()

// lib/appUpdate 在換頁或回到分頁時要求新版接管
self.addEventListener('message', (event) => {
  if (event.data && event.data.type === 'SKIP_WAITING') void self.skipWaiting()
})

self.addEventListener('fetch', (event) => {
  const req = event.request
  const key = precacheKey(req, self.location.origin, getCacheKeyForURL)
  if (!key) return
  event.respondWith(
    respond(req, key, {
      match: (k) => caches.match(k, { cacheName: cacheNames.precache }),
      fetch: (r) => fetch(r),
    }),
  )
})
