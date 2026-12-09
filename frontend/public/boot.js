// 啟動看門狗：主程式在 8 秒內沒有完成第一次導覽（或啟動前就出錯）時，顯示卡在哪一步與修復按鈕。
// 不依賴主程式：主程式本身載入失敗時也要能顯示。CSP 不允許內嵌腳本與樣式，所以獨立成檔，以一般腳本在主程式之前載入。
// 主程式以 window.keelBoot.mark(階段) 回報進度、done() 結束（見 src/lib/boot.ts）。
;(function () {
  var SHOW_AFTER_MS = 8000
  var CLEAR_TIMEOUT_MS = 3000
  var AUTH_DB = 'firebaseLocalStorageDb'
  var STAGES = {
    script: '載入程式',
    'auth-config': '取得登入設定',
    'auth-restore': '還原登入狀態',
    route: '載入頁面',
  }

  var started = Date.now()
  var finished = false
  var error = ''
  var root = null
  var waitedEl = null
  var tick = null
  var showTimer = setTimeout(show, SHOW_AFTER_MS)

  var boot = {
    stage: 'script',
    mark: function (stage) {
      if (finished || !STAGES[stage]) return
      boot.stage = stage
      if (root) render()
    },
    done: function () {
      if (finished) return
      finished = true
      clearTimeout(showTimer)
      if (tick) clearInterval(tick)
      tick = null
      if (root && root.parentNode) root.parentNode.removeChild(root)
      root = null
    },
    // 主程式已知的啟動錯誤（例如第一次導覽失敗）：立即顯示，不等 8 秒
    fail: function (message) {
      fail(message)
    },
  }
  window.keelBoot = boot

  function fail(message) {
    if (finished) return
    if (message) error = message
    show()
  }

  // 只處理這個網站自己的腳本錯誤：瀏覽器延伸功能等其他來源的錯誤與啟動無關，
  // 跨來源腳本的錯誤會被瀏覽器遮成「Script error.」
  function ownError(e) {
    if (e.message === 'Script error.') return false
    var f = e.filename || ''
    return f === '' || f.indexOf(location.origin + '/') === 0
  }

  // capture 階段才收得到 <script> 等資源的載入錯誤（不會冒泡）
  window.addEventListener(
    'error',
    function (e) {
      var t = e && e.target
      if (t && t.tagName === 'SCRIPT') fail('無法載入 ' + (t.getAttribute('src') || '（內嵌腳本）'))
      else if (t && t.tagName) return // 圖片等其他資源的錯誤與啟動無關
      else if (e && ownError(e)) fail(e.message || '')
    },
    true,
  )
  window.addEventListener('unhandledrejection', function (e) {
    var r = e && e.reason
    fail(r && r.message ? String(r.message) : '')
  })

  function version() {
    var s = document.querySelector('script[type="module"]')
    var m = s && /\/assets\/index-([\w-]+)\.js/.exec(s.getAttribute('src') || '')
    return m ? m[1] : '（無法判斷）'
  }

  function waited() {
    return Math.floor((Date.now() - started) / 1000) + ' 秒'
  }

  function offline() {
    return navigator.onLine === false
  }

  function el(tag, cls, text) {
    var e = document.createElement(tag)
    if (cls) e.className = cls
    if (text !== undefined) e.textContent = text
    return e
  }

  function show() {
    if (finished) return
    if (!root) {
      root = el('div', 'boot-screen')
      root.setAttribute('role', 'alertdialog')
      root.setAttribute('aria-modal', 'true')
      root.setAttribute('aria-labelledby', 'boot-title')
      ;(document.body || document.documentElement).appendChild(root)
      tick = setInterval(function () {
        if (waitedEl) waitedEl.textContent = waited()
      }, 1000)
    }
    render()
  }

  function render() {
    var stuckOffline = offline() && boot.stage === 'script'
    root.textContent = ''
    var box = el('div', 'boot-box')
    var title = el('h1', 'boot-title', error ? '啟動時發生錯誤' : '啟動時間過長')
    title.id = 'boot-title'
    box.appendChild(title)
    box.appendChild(
      el(
        'p',
        'boot-text',
        stuckOffline
          ? '需要連上網路才能載入，連上後按重新載入。'
          : '卡在下列步驟。網路較慢時可以再等一下；先重新載入，仍然卡住再按修復。',
      ),
    )
    var dl = el('dl', 'boot-info')
    function row(k, v) {
      dl.appendChild(el('dt', '', k))
      var d = el('dd', '', v)
      dl.appendChild(d)
      return d
    }
    row('卡住的步驟', STAGES[boot.stage])
    waitedEl = row('已等待', waited())
    // 每秒更新，不讓螢幕閱讀器反覆朗讀
    waitedEl.setAttribute('aria-live', 'off')
    row('版本', version())
    if (error) row('錯誤', error)
    row('網路', offline() ? '離線' : '連線')
    box.appendChild(dl)

    var actions = el('div', 'boot-actions')
    actions.appendChild(button('重新載入', '', function () {
      location.reload()
    }))
    if (!stuckOffline) actions.appendChild(button('修復並重新載入', 'boot-btn-secondary', repair))
    if (boot.stage === 'auth-restore') actions.appendChild(button('清除登入資料', 'boot-btn-danger', clearLogin))
    box.appendChild(actions)
    root.appendChild(box)
  }

  // kind 為額外的 class：重新載入是主要按鈕；修復會清掉離線快取、清除登入資料要重新登入，都列為次要
  function button(label, kind, onClick) {
    var b = el('button', kind ? 'boot-btn ' + kind : 'boot-btn', label)
    b.type = 'button'
    b.addEventListener('click', onClick)
    return b
  }

  // 註銷這個網站的 service worker、刪除所有 Cache Storage，再載入目前網址；任何一步失敗都照樣往下做
  function repair() {
    var url = location.href
    var sw = navigator.serviceWorker
    Promise.resolve()
      .then(function () {
        return sw ? sw.getRegistrations() : []
      })
      .then(function (regs) {
        return Promise.all(
          regs.map(function (r) {
            return r.unregister()
          }),
        )
      })
      .catch(function () {})
      .then(function () {
        return typeof caches === 'undefined' ? [] : caches.keys()
      })
      .then(function (keys) {
        return Promise.all(
          keys.map(function (k) {
            return caches.delete(k)
          }),
        )
      })
      .catch(function () {})
      .then(function () {
        // 與 lib/chunkRecovery 相同的記號：修復後頁面檔案仍載入失敗時，直接顯示錯誤畫面，不再重載與修復
        try {
          sessionStorage.setItem('keel.chunkRepaired', '1')
          sessionStorage.setItem('keel.chunkReloaded', url)
        } catch (e) {
          // 寫不進去時照樣重新載入
        }
        location.assign(url)
      })
  }

  // 刪除 Firebase 存登入狀態的 IndexedDB 後到登入頁；刪除被擋住或沒有回應時，逾時後照樣導向
  function clearLogin() {
    if (!confirm('清除後需要重新登入，確定清除？')) return
    var gone = false
    function go() {
      if (gone) return
      gone = true
      location.assign('/login')
    }
    setTimeout(go, CLEAR_TIMEOUT_MS)
    try {
      var req = indexedDB.deleteDatabase(AUTH_DB)
      req.onsuccess = go
      req.onerror = go
      req.onblocked = go
    } catch (e) {
      go()
    }
  }
})()
