import { resetCatalog } from './catalog'
import { resetReplies } from './chatReplies'
import { draftSummary } from './draftSummary'
import { clearNotice } from './notice'
import { resetReapplyQueue } from './reapplyQueue'
import { clearQueryCache } from './queryStore'

// 換人登入或登入失效時清掉上一位使用者的快取
export function resetSession(): void {
  resetCatalog()
  draftSummary.value = null
  clearNotice()
  resetReapplyQueue()
  resetReplies()
  clearQueryCache()
}
