import { DIET_DEFS } from './diet'
import { FINANCE_DEFS } from './finance'
import { MISC_DEFS } from './misc'
import { SETTINGS_DEFS } from './settings'
import type { ItemDef } from './types'

// 不含表單元件的項目定義表：lib 層（修改列、驗證）用這份，不載入 Vue 欄位元件；
// 表單在 registry 接上
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const BASE_DEFS: Record<string, ItemDef<any>> = {
  ...FINANCE_DEFS,
  ...DIET_DEFS,
  ...SETTINGS_DEFS,
  ...MISC_DEFS,
}
