# API

## API 慣例

- **列表格式**：所有列表端點回傳物件 `{"items": [...]}`，沒有資料時 `items` 為 `[]`；有分頁的端點另帶 `"next": "<游標>"`，沒有下一頁時省略 `next`。報表端點本來就回傳物件，維持原狀。帳戶明細的兩個端點（`/accounts/{id}/snapshots`、`/accounts/{id}/transfers`）是例外：列表欄位名為 `snapshots`、`transfers`（不是 `items`），沒有下一頁時 `next` 為 `null`（不省略）。
- **依 ID 查詢**：`GET /api/v1/{資源}/{id}` 回傳單筆；不存在或屬於其他使用者一律回 `not_found`。
- **分頁**：
  - `GET /api/v1/events?status=&kind=&limit=&before=`：依建立時間由新到舊；`before` 與 `next` 格式為 `<RFC 3339 時間>,<事件 id>`，把上一頁的 `next` 原樣帶入 `before` 即取得下一頁。`limit` 預設 50、上限 200。
  - `GET /api/v1/conversations/{id}/messages?before=&limit=`：依 seq 由新到舊；`before` 為 seq，`next` 為該頁最舊一筆的 seq。
  - 整頁剛好取滿時 `next` 仍會出現，下一頁可能是空的（`items` 為 `[]` 且沒有 `next`）。
- **草稿摘要**：`GET /api/v1/events/summary?status=draft` 回傳 `{"count": 2, "expense_totals": [{"currency": "TWD", "amount": "250"}]}`，`expense_totals` 依幣別分列草稿中未作廢支出明細的有號合計（退款為負，台幣在前，不跨幣別相加）；目前只支援 `status=draft`，其他值回 `invalid`。
- **手動新增**：`POST /api/v1/events/manual` 一次建立並確認一筆紀錄，不經草稿。請求 `{"id", "kind", "occurred_on", "note", "payload"}`：`id` 由前端產生的 UUID（非 UUID 回 `invalid`，`field` 為 `id`）；`kind` 只接受 `general`（財務）與 `meal`（飲食）；來源固定為 `manual`。內容範圍：財務一次只能新增一種、一筆明細（預算移動為兩筆，需同為 `move`），不支援修改提案；餘額只允許「一筆支出 + 一筆扣款快照」，或「一筆轉移 + 轉出與轉入帳戶各一筆扣款快照」（`amount_from` 須等於 `amount_to`，轉出 `delta` 為 `−amount_from`、轉入為 `amount_to`，順序不限；見「餘額快照」），或「恰好一筆餘額快照」（`amount` 或 `delta`，沒有其他明細；`occurred_on` 須為今天（台北時間），違反回 `invalid`，`field` 為 `occurred_on`；帳戶須為啟用中且不是持股模式證券帳戶，違反回 `invalid`，`field` 為 `balances[0].account_id`）；飲食一次一筆紀錄，不支援新食物與拆解明細；違反時回 `invalid`，`field` 為 `payload`；`kind` 不是這兩種回 `invalid`，`field` 為 `kind`。預算移動為兩筆 `move`，移出為負數、移入為正數，合計規則同草稿。回應 `{"created": true, "event": {...}}`：新建回 201；同 ID 已是自己的已確認事件（重送）回 200 與 `"created": false`，內容不更新；ID 已被其他事件或他人使用回 409「這個 ID 已被使用」。驗證與確認的錯誤 `field` 與建立、確認草稿相同（例如 `expenses[0].amount`、`entries[0].unit`），失敗時沒有任何寫入，可用同一個 ID 修正後重送。
- **批次修改草稿**：事件種類 `batch_edit`，`payload.finance` 為 `{"target": "expense_line", "changes": {...}, "candidates": [{"line_id": "…", "selected": true}]}`。`changes` 可同時包含 `category_id`（改成這個消費類型，須為未封存的支出分類）、`add_tag_ids`（加上標籤，須未封存）、`remove_tag_ids`（移除標籤），至少一項，同一標籤不可同時加上與移除；`candidates` 依清單順序，最多 1,000 筆、不可重複，必須是本人已入帳的支出明細，違反回 `invalid`（`field` 例如 `candidates[3].line_id`、`changes.add_tag_ids[0]`）。讀回時為 `{"target", "changes", "rows"}`，`rows` 每列有明細目前的 `occurred_on`、`merchant`、`item`、`note`、`amount`、`currency`、`category_id`、`tag_ids`，找不到的明細（已刪除）內容欄位為空值、沒有 `category_id`；草稿另有 `applicable` 與不能套用時的 `reason`（例如「已作廢」，或改分類後扣款預算的幣別與明細不同）；不能套用的列 `selected` 一律為 `false`：建立、替換與讀取草稿時自動取消勾選並存回（確認流程中的讀取不存回）。確認時只套用勾選的列，全部成功或全部不套用：任一勾選列不能套用時回 `invalid`，`field` 為 `candidates[i]`，目標分類或標籤已封存時 `field` 指到 `changes` 中的該項，草稿維持草稿；沒有勾選任何一列回 `invalid`（`field` 為 `candidates`）。套用與修改提案使用相同的欄位更新、預算扣款與修改紀錄，沒有實際變化的列不產生修改紀錄；已確認的事件讀回時，勾選列另有 `before`、`after`：有變化的列為確認當下寫入修改紀錄的前後內容；沒有變化的列不產生修改紀錄，兩者相同、皆為讀取時的目前內容。草稿狀態的批次修改（`changes`）或修改提案（修改欄位）引用某個分類時，刪除該分類回 409 `conflict`「有草稿使用此分類，請先確認或捨棄草稿」。
- **錯誤格式**：固定為 `{"error": {"code": "...", "message": "繁體中文訊息", "field": "..."}}`，`field` 只在欄位錯誤時出現；`code` 只會是 `invalid`、`not_found`、`conflict`、`unauthorized`、`rate_limited`、`internal`，對應 HTTP 400、404、409、401、429、500；`rate_limited` 會帶 `Retry-After` 標頭（秒）。
- **JSON 解碼錯誤**：所有 JSON 輸入（請求本文，以及事件 `payload` 中的財務、飲食、設定變更、食品等內容）經同一個解碼層（`internal/platform/jsonx`），本文上限 1 MiB，拒絕未知欄位，錯誤一律回 `invalid` 並指出欄位：

  | 情況 | `field` | `message` |
  |---|---|---|
  | 未知欄位 | `ops[0].food.save` | 不支援的欄位 save |
  | 型別不符 | `ops[0].food.name` | 型別不符，應為字串 |
  | 時間格式錯誤 | `ops[0].food.looked_up_at` | 時間格式應為 RFC 3339 |
  | JSON 語法錯誤 | `body` | JSON 格式錯誤（第 N 個位元組附近） |
  | 一個 JSON 值之後還有其他內容 | `body` | 多餘的內容 |
  | 本文超過 1 MiB | `body` | 請求內容超過 1 MiB |

  - 路徑寫法：物件鍵以 `.` 連接（鍵是數字也一樣）、陣列以 `[i]`。請求本文的錯誤為本文內的路徑（例如 `name`、`items[1].foo`），語法錯誤、多餘內容與本文過大為 `body`；空本文是語法錯誤（第 0 個位元組附近）。事件內容的解碼錯誤接在內容的前綴之後：記帳與批次修改為 `payload.finance`、飲食為 `payload.diet`、設定變更為 `payload`（op 為 `ops[i]`，其中的食品為 `ops[i].food`）、快照修正為 `payload.analytics`、飲食草稿新食品為 `new_foods[i].food`。解碼之後的內容驗證沿用各模組的欄位寫法（例如 `expenses[0].amount`、`candidates[3].line_id`）。
  - 型別描述為字串、數字、布林、物件、陣列；UUID 欄位為「格式不符，應為 UUID」，金額等十進位欄位為「格式不符，應為數字」；金額、營養素等自訂格式的錯誤保留各自的訊息，只補上完整路徑。
- **速率限制**：服務內建限流（權杖桶，記憶體內、單一執行個體）：每個 IP 每分鐘 600 次；沒帶或驗證失敗的 token 每個 IP 每分鐘 30 次；每位使用者每分鐘 120 次；傳送訊息與上傳附件每位使用者每分鐘 10 次。超過時回 429 `rate_limited`。
- **資源上限**：超過時回 `invalid`，訊息帶出上限數字。
  - 單一事件（草稿、修改提案、週期性範本的內容）的明細合計最多 200 筆（支出、收入、預算異動、轉移、餘額、交易與修改項目合計）。
  - 單一批次修改最多 1,000 筆明細；設定變更草稿的 `ops` 最多 20 項；`search_records` 每次最多 100 筆；單次回覆最多 20 次模型呼叫。這些上限定義在 `backend/internal/platform/limits`，驗證、錯誤訊息與工具說明都引用同一組常數。
  - 每位使用者 active 標的最多 200 個；封存後才能新增，重新啟用已封存標的也受此限制。
  - 每位使用者 active 週期性範本最多 100 個（暫停的不計入，重新啟用時檢查）；`next_on` 最早只能是 Asia/Taipei 今天的一年前。
  - 淨值趨勢：每月最多 600 點、每日或每週最多 400 點；即時計算的點只計算市值（持股 × 價格與帳戶現金），不讀取投資現金流、不計算報酬率。
- **日期與金額都是字串**：日期為 `YYYY-MM-DD`，時間為 RFC 3339；金額與數量一律以十進位字串輸出（例如 `"250"`、`"1234.5"`），不使用 JSON 數字。

## 財務 API

| 方法與路徑 | 說明 |
|------|------|
| `GET /api/v1/categories?kind=` | 列出該種類的全部分類（含已封存、已合併），依樹狀順序：頂層依 `sort_order`，每個上層的子分類緊接在它後面；同順序時依建立時間 |
| `PUT /api/v1/categories/order` | 重新排列同一層的分類。body：`{"kind": "expense", "parent_id": null, "ids": ["…"]}`，`parent_id` 為 `null` 表示頂層，`ids` 必須恰好是這一層的全部分類（含已封存、已合併），成功回 204。清單與目前不一致（缺少、重複或不屬於這一層）時回 409 `conflict`。新分類排在同層最後；報表、預算總覽、草稿卡片與表單的分類選項都依這個順序 |
| `GET /api/v1/reports/budgets?as_of=&month=&year=` | 各預算餘額與期間收支。`balance` 一律為 `as_of` 當天（含過去期間）；`period_in`（amount>0 合計）、`period_out`（amount<0 絕對值合計）為期間內已入帳的合計，期間以 `from`、`to` 回傳。`month`（`YYYY-MM`）為該月，`to` 為月底與 `as_of` 較早者（月份晚於 `as_of` 時為月底）；`year`（`YYYY`）為該年，今年的 `to` 為 `as_of`、過去年為 12 月 31 日（`as_of` 所在期間與過去期間的 `to` 是實際計入的末日；晚於 `as_of` 的月份則為月底）；都不帶為 `as_of` 所在月。`year` 晚於 `as_of` 所在年、格式錯誤或與 `month` 同時指定回 400，`field` 為 `year` |
| `POST /api/v1/reports/pivot` | 依列、欄維度彙總已入帳支出。`rows` 恰為單一維度 `category` 或 `subcategory` 時另回 `row_meta`（key 與 `row_totals` 相同）：`{"生活": {"ids": ["…"], "has_children": true}}`；`ids` 為這一列合計所含的分類 ID（合併後的分類；不同上層的同名子分類在合併後會併成一列，此時有多個 ID），依字串排序；`subcategory` 的「(未細分)」列為直接記在大類的支出，`ids` 為這些大類（以 `category_ids` 指定單一大類時即為該大類）；`has_children` 表示其中任一大類底下有未合併的子分類，`subcategory` 維度一律 `false`。其他維度組合不回 `row_meta`；AI 的樞紐查詢也不回 |

## 餘額快照

財務明細的 `balances` 每筆為 `{account_id, amount}` 或 `{account_id, delta}`：

- **一般快照**（`amount`）：事件發生日的最終餘額，0 是合法餘額；現金帳戶不可為負數；負債帳戶以正數表示未繳或剩餘本金，不可為負數；事件發生日不可晚於今天（Asia/Taipei），草稿建立、替換與確認時檢查，違反回 `invalid`，`field` 為 `occurred_on`。
- **扣款快照**（`delta`）：增減金額（最多 4 位小數、不為 0，正數為增加），只能用在現金帳戶；給了 `delta` 就忽略 `amount`。確認時以該帳戶最新的已入帳快照（不限日期，沒有時為 0）加上 `delta` 算出 `amount`，日期為確認當天；結果為負數或超出金額範圍時回 `invalid`，`field` 為 `balances[i].delta`；帳戶已封存回 `invalid`，`field` 為 `balances[i].account_id`。事件有支出時，扣款帳戶的幣別必須與其中一筆支出相同。扣款快照與同事件的支出彼此獨立，作廢或修改其中一個不影響另一個。
- 同一事件中同一帳戶最多一筆快照。確認時依帳戶 ID 順序鎖定帳戶，同時確認兩份扣款時第二筆以第一筆的結果計算。
- **唯讀欄位**（輸入時忽略）：草稿讀回時帶 `before`（目前的原本餘額，沒有快照時為 `null`；一般快照為事件發生日以前最新的快照）；已確認事件帶 `prev_amount`（確認時的原本餘額；舊資料為 `null`）與 `balance_on`（扣款快照的日期，一般快照為 `null`）；扣款快照另保留 `delta`。草稿中扣款快照的 `amount` 為即時預覽，確認時重算。
- 已入帳的修改提案對快照只能改 `amount` 或作廢，`delta`、`balance_on`、`prev_amount` 不變。

允許的組合：

- 手動新增（`POST /api/v1/events/manual`）：恰好一筆支出加一筆扣款快照，快照帳戶為啟用中的現金帳戶、幣別與支出相同，且 `delta` 等於支出金額的相反數（退款時為正數）；或恰好一筆轉移加兩筆扣款快照，一筆為轉出帳戶、`delta` 等於 `−amount_from`，另一筆為轉入帳戶、`delta` 等於 `amount_to`，且 `amount_from` 等於 `amount_to`（兩邊帳戶須為同幣別的啟用中現金帳戶）；或恰好一筆餘額快照（沒有其他明細）：`occurred_on` 須為今天（台北時間），帳戶為啟用中且不是持股模式證券帳戶，`amount` 的正負號與一般快照相同，`delta` 只限現金帳戶、且確認後餘額不可為負數（錯誤指向 `balances[0].delta`）；其他含餘額的組合（含兩筆以上餘額）回 `invalid`，`field` 為 `payload`。
- 週期性範本：含餘額的草稿只有在所有餘額都是扣款快照、且至少有一筆支出時才能存成範本；含一般快照或沒有支出回 `invalid`，`field` 為 `payload.finance.balances`。範本保存 `delta`，排程產生草稿時照抄，扣款在使用者確認草稿時才計算；帳戶之後被封存或改成非現金帳戶時，該草稿確認被拒絕，錯誤指向該筆快照。

### 帳戶明細

| 方法與路徑 | 說明 |
|------|------|
| `GET /api/v1/accounts` | 全部帳戶（含已封存），依類型固定順序（現金、證券、估值資產、貸款、信用卡）、再依自訂順序排列；報表、證券總覽的帳戶也依這個順序 |
| `PUT /api/v1/accounts/order` | 重新排列同一類型的帳戶。body：`{"type": "cash", "ids": ["…"]}`，`ids` 必須恰好是該類型的全部帳戶（含已封存），成功回 204。`type` 不正確回 400 `invalid`（`field` 為 `type`）；清單與目前不一致（缺少、重複或不屬於這個類型）時回 409 `conflict`。新帳戶排在同類型最後 |
| `GET /api/v1/accounts/{id}/snapshots?limit=&before=` | 帳戶的已入帳、未作廢快照，依日期、確認時間、建立時間由新到舊。回 `{"account": {id, name, type, currency, balance, as_of}, "snapshots": [...], "next": "<游標>"}`；`balance`、`as_of` 為最新一筆快照（沒有快照時為 `null`），沒有下一頁時 `next` 為 `null`。每筆快照含 `id`、`event_id`、`date`、`amount`、`delta`（一般快照為 `null`）、`change`（與前一筆較舊快照的差額，最舊一筆為 `null`；以整個帳戶的排序計算，分頁後仍正確）、`source`、`note`、`expense`（扣款快照才有，`{merchant, item, occurred_on}`，其他為 `null`） |
| `GET /api/v1/accounts/{id}/transfers?limit=&before=` | 「帳戶模式」證券帳戶的已入帳、未作廢轉移，依事件日期、確認時間由新到舊。回 `{"transfers": [...], "next": "<游標>"}`，每筆含 `id`、`event_id`、`date`、`amount`（以此帳戶的角度，投入為正、提出為負）、`counterparty_name`、`note` |

- `limit` 預設 50；不是整數、小於等於 0 或大於 200 回 `invalid`（`field` 為 `limit`），不會自動截成 200。
- `before` 為上一頁最後一筆的 ID（即回應的 `next`）；格式錯誤，或該 ID 不屬於這個帳戶的列表，回 `invalid`（`field` 為 `before`）。
- 回 `not_found`：帳戶不存在或屬於其他使用者、`{id}` 不是 UUID；`snapshots` 對「持股模式」證券帳戶也回 `not_found`；`transfers` 只適用「帳戶模式」證券帳戶，其他帳戶（含非證券帳戶）一律 `not_found`。

## 投資 API

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/v1/investments/summary?as_of=` | 投資總覽（`as_of` 必填，`YYYY-MM-DD`）：`baskets`（各證券帳戶籃子）、台幣合計、股債比與缺價格、缺匯率標記，另含依市場分組的 `markets`。`markets` 依序為 `TW`（台幣籃子）、`US`（美元籃子），沒有該幣別的籃子就不列；每個市場有 `total_value`、`total_value_twd`（US 以 `fx` 換算，缺匯率為 `null`）、`return_rate`、`xirr`（把該市場各籃子的現金流與總值合併後依單一籃子相同公式計算）、`items` 與 `closed`。`items` 先列持股、後列現金：持股列跨該市場所有籃子（含帳戶模式）依標的合併（`kind=holding`，另有 `quantity`、`avg_cost`、`unrealized`；股數與成本相加，`avg_cost = 成本 / 股數`，`unrealized = 市值 − 成本`，`return_rate = (市值 − 成本) / 成本`，成本為 0 時為 `null`），依代號排序；帳戶模式的籃子在現金不為 0 時另有一列現金（`kind=cash`，`account_id`、`name` 為帳戶名稱、`market_value` 為最新快照現金，`unrealized`、`return_rate` 為 `null`），沒有快照或現金為 0 時不列。`avg_cost` 在股數不大於 0 時不輸出；`unrealized`、`return_rate` 在缺價格或股數不大於 0 時為 `null`；任一帳戶股數大於 0 時只合併股數大於 0 的帳戶（負股數帳戶不計入），全部帳戶都不大於 0 且有負值時列出負股數的合併列。所有帳戶股數皆為 0 的標的不在 `items`，改列在 `closed`（`[{instrument_id, symbol}]`，依代號排序，沒有時為空陣列）；只要有帳戶股數不為 0 就不算已出清。任何持股缺價格時，該列與所屬市場的 `total_value`、`return_rate`、`xirr` 為 `null` |

## 飲食 API

飲食與營養的端點皆需登入：

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/v1/diet/foods?q=&limit=&offset=&scope=&tag=&archived=` | 搜尋食品資料庫：自己的食品名稱含關鍵字時排在衛福部前，名稱開頭符合的優先；`scope` 為 `mine`（預設）、`all`、`tfda`；`tag` 依來源篩選：`web`（網路查詢）、`label`、`estimate`、`user`、`recipe`（只比對自訂組合，其他標籤只比對單一食品）、`tfda`（等同 `scope=tfda`），除 `tfda` 外只查自己的食品並忽略 `scope`，不合法回 400 `invalid`；`archived=1` 列出已封存的食品，忽略 `tag`；`offset` 為起始筆數，回傳 `has_more` 表示還有下一頁。食品的 `source` 為 `label`、`web`（網路查詢）、`estimate`、`user`、`tfda`；寫入時只接受 `label`、`web`、`estimate`、`user`，其他值與 `source_urls` 回 400 `invalid` 並指出欄位 |
| `POST /api/v1/diet/foods` | 新增食物 |
| `POST /api/v1/diet/foods/from-components` | 把拆解明細存成組合。body：`{"name", "base_amount", "base_unit", "components": [{"name", "food_id", "quantity", "unit", "nutrients", "source"}]}`，`base_amount` 省略為 1、`base_unit` 省略為「份」，`components` 至少一項；有 `food_id` 的明細直接成為食材，沒有的先建立為我的食品再成為食材，任一步失敗都不留下資料。拒絕未知欄位，錯誤指出欄位（例如 `components[0].foo`） |
| `GET /api/v1/diet/foods/{id}` | 取得單筆食物 |
| `PUT /api/v1/diet/foods/{id}` | 更新食物 |
| `POST /api/v1/diet/foods/{id}/archive` | 封存食物 |
| `GET /api/v1/diet/foods/{id}/usage` | 食物被引用的情形 |
| `POST /api/v1/diet/foods/{id}/reapply` | 將食物目前的營養素重新套用到引用它的紀錄 |
| `GET /api/v1/diet/targets` | 列出營養素門檻，回 `{"targets": [...]}` |
| `PUT /api/v1/diet/targets/{nutrient}` | 設定單一營養素的門檻；`min`、`max` 都必須出現，為十進位字串或 `null`，兩者皆 `null` 即刪除 |
| `GET /api/v1/diet/meals?from=&to=&q=&include_drafts=&upcoming=&upcoming_from=&upcoming_to=` | 飲食紀錄清單（`from`、`to` 必填，最長 400 天），回 `{"entries": [...]}`；`upcoming` 見「未來日期的紀錄」 |
| `GET /api/v1/diet/drafts/summary` | 飲食草稿摘要 |
| `GET /api/v1/nutrition/summary?from=&to=&period=` | 營養彙總；`period` 為 `day`、`week` 或 `month` |

## 對話訊息的食品引用

`POST /api/v1/conversations/{id}/messages` 的 `text` 可含食品引用標記 `[顯示文字](food:<UUID>)`（顯示文字 1 至 100 字、不含方括號與換行，UUID 為食品 ID；UUID 不合法的標記視為一般文字）。送出時檢查所有標記指向的食品：必須是自己的或衛福部的食品，且未封存。任一個不符合回 `invalid`，`field` 為 `text`，訊息為「引用的食品已不存在：顯示文字」（第一個失效的引用），此時訊息不保存、不呼叫模型。標記照原文保存在訊息內容中；對話標題只用顯示文字。標記的格式與共用測試案例在 `backend/internal/chat/testdata/mentions.json`，前端 `lib/mention.ts` 使用同一組案例。

## 修改提案

修改提案（`kind=amendment`、`kind=meal_amendment`）的 `payload` 每個修改項目有 `target_id`、`set`、`void`，讀回時另附：

- `current`（草稿）：目標目前的內容，找不到或已作廢的目標不附；`before`（已確認）：確認當下修改前的內容；飲食修改項目另有 `preview`：套用修改後的內容。
- **唯讀的顯示欄位**（輸入時忽略、不進修改紀錄）：
  - 記帳修改項目的 `current`／`before` 附 `occurred_on`，為目標明細所屬事件的日期。
  - 飲食修改項目的 `current`／`before` 附 `food_name`（引用食品目前的名稱）與 `food_owner`（`me` 為我的食品、`tfda` 為衛福部食品）；沒有引用食品、或食品已無法讀取時兩者為 `null`。
- 飲食修改的 `set` 可用欄位：`eaten_at`、`meal_tag`、`name`、`food_id`、`quantity`、`unit`、`nutrients`、`note`、`components`。`set.food_id` 的規則：
  - 給食品 ID：紀錄改為引用該食品，營養依 `set` 後的份量與單位（沒有時沿用原值，原本沒有則用食品的基準量與基準單位）以目前食品資料庫重算，`source` 沿用食品的來源。食品須可見且使用中，否則回 `invalid`（`field` 為 `…set.food_id`，「食品不存在」）；目標原本引用的食品即使已封存也接受。新食品沒有目前的單位時回 `invalid`（`field` 為 `…set.unit`）。
  - 草稿已引用的食品（各項 `set.food_id` 與 `set.components` 中的 `food_id`）在草稿建立後才被封存時，確認仍照常套用；以 `PUT /api/v1/events/{id}` 整份替換草稿（例如在修改彈窗改了其他項目）時也接受這些食品，只有替換時新引入的已封存食品回「食品不存在」。
  - 給 `null`：取消引用，營養保留目前值（或採用同時給的 `nutrients`），`source` 為 `user`。
  - 非空的 `food_id` 不可同時給 `nutrients` 或非空的 `components`，違反回 `invalid`（`field` 為 `…set.food_id`）。
  - 目標有拆解明細時，換引用或取消引用都必須同時給 `components: []`，否則回 `invalid`（`field` 為 `…set.components`）。

## 未來日期的紀錄

`GET /api/v1/expenses`、`GET /api/v1/incomes`、`GET /api/v1/diet/meals` 可額外回傳日期晚於今天（Asia/Taipei）的紀錄，這些紀錄到那天才計入統計：

- **`upcoming`**：不帶、`false`、`0` 為關閉（回應沒有 `upcoming` 欄位）；`true`、`1` 為除了原本結果，另回 `upcoming` 陣列；`only` 為只回未來紀錄（`items` 或 `entries` 為空陣列、合計為 0 筆、沒有 `next`，`from`、`to` 可省略且忽略；飲食端點平常 `from`、`to` 必填）。其他值回 400，`field` 為 `upcoming`。
- **`upcoming_from`、`upcoming_to`**（`YYYY-MM-DD`，選填）：限縮未來紀錄的日期範圍。`upcoming_to` 不晚於今天時回空陣列；`upcoming_from` 早於明天視同未設定；`upcoming_from` 晚於 `upcoming_to` 回 400，`field` 為 `upcoming_from`；格式錯誤回 400，`field` 為該參數。
- **`upcoming` 陣列內容**：日期晚於今天的已確認與草稿紀錄（已捨棄的事件與已作廢的明細不含），項目格式與主清單相同。`q`、`category_ids`、`direct` 套用，`from`、`to` 不套用；排序與主清單相同；最多 500 筆、不分頁；只出現在第一頁（財務端點帶 `before` 或 `sort=amount` 時不回）。不影響 `items`、`entries`、合計與 `next`。
- **狀態欄位**：財務項目一律帶 `status`（`confirmed` 或 `draft`）；飲食紀錄帶 `event_status`。
- **預算**：「期間撥入、期間支出」（`period_in`、`period_out`）只計到 `as_of`，之後日期的紀錄不計入。
