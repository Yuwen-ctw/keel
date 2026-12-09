// 啟動看門狗：主程式在 8 秒內沒有完成第一次導覽（或啟動前就出錯）時，顯示卡在哪一步、診斷資訊與修復按鈕。
// 建置時由 vite.config.ts 內嵌進 index.html、放在所有樣式表與腳本之前，不依賴任何外部檔案：
// service worker 或網路卡住時，外部檔案會跟主程式一起卡住。CSP 以內容的 SHA-256 放行（後端 server.Site 計算）。
// 樣式一律用 CSSOM 設定（CSP 的 style-src 不擋）；內容（含註解）不可出現 script 的結束標籤。
// 主程式以 window.keelBoot.mark(階段) 回報進度、done() 結束（見 src/lib/boot.ts）。
;(function () {
  var SHOW_AFTER_MS = 8000
  var CLEAR_TIMEOUT_MS = 3000
  var REPAIR_TIMEOUT_MS = 5000
  var AUTH_DB = 'firebaseLocalStorageDb'
  var STAGES = {
    script: '載入程式',
    'auth-config': '取得登入設定',
    'auth-restore': '還原登入狀態',
    route: '載入頁面',
  }

  var started = Date.now()
  var finished = false
  var repairing = false
  var error = ''
  var root = null
  var waitedEl = null
  var tick = null
  // 為了讓畫面畫得出來而暫時移除的樣式表：{ link, parent, next }
  var released = []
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
      restoreStyles()
      document.removeEventListener('readystatechange', snapshotLinks)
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

  function swState() {
    var sw = navigator.serviceWorker
    if (!sw) return '不支援'
    return sw.controller ? '控制中' : '未控制'
  }

  function isStylesheet(node) {
    return node.tagName === 'LINK' && (node.getAttribute('rel') || '').toLowerCase() === 'stylesheet'
  }

  // 還沒載完的檔案：樣式表看 sheet；其他檔案看 Resource Timing 有沒有它的完整網址（不支援時只判斷樣式表）
  function pendingFiles() {
    var done = null
    if (typeof performance !== 'undefined' && typeof performance.getEntriesByType === 'function') {
      done = {}
      var entries = performance.getEntriesByType('resource')
      for (var i = 0; i < entries.length; i++) done[entries[i].name] = true
    }
    var out = []
    for (var j = 0; j < released.length; j++) out.push(released[j].link.getAttribute('href'))
    var nodes = document.querySelectorAll('script[src], link[rel="stylesheet"], link[rel="modulepreload"]')
    for (var k = 0; k < nodes.length; k++) {
      var n = nodes[k]
      if (isStylesheet(n)) {
        if (!n.sheet) out.push(n.getAttribute('href'))
      } else if (done && !done[n.tagName === 'SCRIPT' ? n.src : n.href]) {
        out.push(n.getAttribute(n.tagName === 'SCRIPT' ? 'src' : 'href'))
      }
    }
    return out.length ? out.join('、') : '無'
  }

  // index.html 本身的樣式表：解析完成（readyState 離開 loading）時記下。
  // 主程式之後才插入的樣式表（Vite 動態匯入路由時加的 link）會等它的 load／error 事件，移除會中止下載、讓路由永遠卡住，所以不能動。
  var parserLinks = null
  function snapshotLinks() {
    if (parserLinks || document.readyState === 'loading') return
    parserLinks = Array.prototype.slice.call(document.querySelectorAll('link[rel="stylesheet"]'))
  }
  snapshotLinks()
  document.addEventListener('readystatechange', snapshotLinks)

  // <head> 的樣式表還沒載完時瀏覽器不會畫出畫面，看門狗顯示前先移除 index.html 本身還沒載完的樣式表，記下位置以便 done() 放回。
  // 還在解析時，文件裡的樣式表都是解析器插入的。
  function releaseStyles() {
    var links = parserLinks || document.querySelectorAll('link[rel="stylesheet"]')
    for (var i = 0; i < links.length; i++) {
      var l = links[i]
      if (l.sheet || !l.parentNode) continue
      released.push({ link: l, parent: l.parentNode, next: l.nextSibling })
      l.parentNode.removeChild(l)
    }
  }

  // 由後往前放回：每一個的下一個節點若也被移除過，此時已先放回。
  // 原本的下一個節點已不在時，放在後一個被移除的樣式表之前，維持樣式表彼此的順序（套用順序）。
  function restoreStyles() {
    for (var i = released.length - 1; i >= 0; i--) {
      var r = released[i]
      var after = released[i + 1]
      if (r.next && r.next.parentNode === r.parent) r.parent.insertBefore(r.link, r.next)
      else if (after && after.link.parentNode === r.parent) r.parent.insertBefore(r.link, after.link)
      else r.parent.appendChild(r.link)
    }
    released = []
  }

  function css(e, rules) {
    for (var k in rules) e.style.setProperty(k, rules[k])
    return e
  }

  function el(tag, text, rules) {
    var e = document.createElement(tag)
    if (text !== undefined && text !== null) e.textContent = text
    if (rules) css(e, rules)
    return e
  }

  function show() {
    if (finished) return
    releaseStyles()
    if (!root) {
      root = el('div', null, {
        position: 'fixed',
        top: '0',
        right: '0',
        bottom: '0',
        left: '0',
        'z-index': '2147483647',
        'overflow-y': 'auto',
        background: 'var(--bg, #fff)',
        color: 'var(--text, #1f2933)',
        'font-family': "var(--font-sans, -apple-system, BlinkMacSystemFont, 'PingFang TC', 'Noto Sans TC', sans-serif)",
      })
      root.className = 'boot-screen'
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
    var box = el('div', null, {
      'box-sizing': 'border-box',
      'max-width': 'var(--content-max, 640px)',
      margin: '0 auto',
      padding: 'calc(48px + env(safe-area-inset-top, 0px)) var(--gutter, 16px) 48px',
    })
    var title = el('h1', error ? '啟動時發生錯誤' : '啟動時間過長', { margin: '0', 'font-size': 'var(--fs-xl, 22px)' })
    title.id = 'boot-title'
    box.appendChild(title)
    box.appendChild(
      el(
        'p',
        stuckOffline
          ? '需要連上網路才能載入，連上後按重新載入。'
          : '卡在下列步驟。網路較慢時可以再等一下；先重新載入，仍然卡住再按修復。',
        { color: 'var(--text-muted, #52606d)', 'line-height': '1.6', 'margin-bottom': '0' },
      ),
    )
    var dl = el('dl', null, {
      padding: '12px',
      'margin-bottom': '0',
      'border-radius': 'var(--radius-card-sm, 10px)',
      background: 'var(--bg-subtle, #f3f4f6)',
      display: 'grid',
      'grid-template-columns': 'auto 1fr',
      'grid-gap': '6px 12px',
      'font-size': 'var(--fs-body-sm, 14px)',
    })
    function row(k, v) {
      dl.appendChild(el('dt', k, { color: 'var(--text-muted, #52606d)' }))
      var d = el('dd', v, { margin: '0', 'overflow-wrap': 'anywhere' })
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
    row('Service worker', swState())
    row('未完成的檔案', pendingFiles())
    box.appendChild(dl)

    var actions = el('div')
    actions.appendChild(button('重新載入', 'primary', function () {
      location.reload()
    }))
    if (!stuckOffline) {
      var fix = button(repairing ? '修復中…' : '修復並重新載入', 'secondary', repair)
      fix.disabled = repairing
      actions.appendChild(fix)
    }
    if (boot.stage === 'auth-restore') actions.appendChild(button('清除登入資料', 'danger', clearLogin))
    box.appendChild(actions)

    // 間距用 margin 而不用 flex gap：舊版 iOS（14.1 以前）不支援 flex gap，而那正是主程式可能跑不動、只剩這個畫面的情況
    for (var c = box.firstChild; c; c = c.nextSibling) if (c !== box.firstChild) css(c, { 'margin-top': '16px' })
    for (var b = actions.firstChild; b; b = b.nextSibling) if (b !== actions.firstChild) css(b, { 'margin-top': '10px' })
    root.appendChild(box)
  }

  // 重新載入是主要按鈕；修復會清掉離線快取、清除登入資料要重新登入，都列為次要
  var KINDS = {
    primary: { background: 'var(--accent, #0f766e)', color: '#fff', border: '0' },
    secondary: { background: 'transparent', color: 'var(--text, #1f2933)', border: '1px solid var(--border, #d1d5db)' },
    danger: { background: 'transparent', color: 'var(--danger, #b91c1c)', border: '1px solid currentColor' },
  }

  function button(label, kind, onClick) {
    var b = el('button', label, {
      display: 'block',
      width: '100%',
      'min-height': '44px',
      'border-radius': 'var(--radius-control, 10px)',
      font: 'inherit',
      'font-size': 'var(--fs-md, 16px)',
      cursor: 'pointer',
    })
    css(b, KINDS[kind])
    b.type = 'button'
    b.addEventListener('click', onClick)
    return b
  }

  // 註銷這個網站的 service worker、刪除所有 Cache Storage，再載入目前網址。
  // 任何一步失敗照樣往下做；卡住的 service worker 或 Cache Storage 可能永遠不回應，最多等 5 秒就載入。
  function repair() {
    if (repairing) return
    repairing = true
    if (root) render()
    var url = location.href
    var gone = false
    function go() {
      if (gone) return
      gone = true
      // 與 lib/chunkRecovery 相同的記號：修復後頁面檔案仍載入失敗時，直接顯示錯誤畫面，不再重載與修復
      try {
        sessionStorage.setItem('keel.chunkRepaired', '1')
        sessionStorage.setItem('keel.chunkReloaded', url)
      } catch (e) {
        // 寫不進去時照樣重新載入
      }
      location.assign(url)
    }
    setTimeout(go, REPAIR_TIMEOUT_MS)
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
      .then(go)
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
