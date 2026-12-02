// 子頁回到所屬清單的網址：上一頁就是這個清單時沿用它的網址（保留關鍵字、標籤等查詢參數），否則回清單本身
export function listBackTo(listPath: string): string {
  const prev: unknown = window.history.state?.back
  return typeof prev === 'string' && prev.split('?')[0] === listPath ? prev : listPath
}
