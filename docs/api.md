# API

## API 慣例

- **列表格式**：所有列表端點回傳物件 `{"items": [...]}`，沒有資料時 `items` 為 `[]`；有分頁的端點另帶 `"next": "<游標>"`，沒有下一頁時省略 `next`。報表端點本來就回傳物件，維持原狀。
- **依 ID 查詢**：`GET /api/v1/{資源}/{id}` 回傳單筆；不存在或屬於其他使用者一律回 `not_found`。
- **分頁**：
  - `GET /api/v1/events?status=&kind=&limit=&before=`：依建立時間由新到舊；`before` 與 `next` 格式為 `<RFC 3339 時間>,<事件 id>`，把上一頁的 `next` 原樣帶入 `before` 即取得下一頁。`limit` 預設 50、上限 200。
  - `GET /api/v1/conversations/{id}/messages?before=&limit=`：依 seq 由新到舊；`before` 為 seq，`next` 為該頁最舊一筆的 seq。
  - 整頁剛好取滿時 `next` 仍會出現，下一頁可能是空的（`items` 為 `[]` 且沒有 `next`）。
- **草稿摘要**：`GET /api/v1/events/summary?status=draft` 回傳 `{"count": 2, "expense_totals": [{"currency": "TWD", "amount": "250"}]}`，`expense_totals` 依幣別分列草稿中未作廢支出明細的有號合計（退款為負，台幣在前，不跨幣別相加）；目前只支援 `status=draft`，其他值回 `invalid`。
- **手動新增**：`POST /api/v1/events/manual` 一次建立並確認一筆紀錄，不經草稿。請求 `{"id", "kind", "occurred_on", "note", "payload"}`：`id` 由前端產生的 UUID（非 UUID 回 `invalid`，`field` 為 `id`）；`kind` 只接受 `general`（財務）與 `meal`（飲食）；來源固定為 `manual`。內容範圍：財務一次只能新增一種、一筆明細（預算移動為兩筆，需同為 `move`），不支援轉移、餘額與修改提案；飲食一次一筆紀錄，不支援新食物與拆解明細；違反時回 `invalid`，`field` 為 `payload`；`kind` 不是這兩種回 `invalid`，`field` 為 `kind`。預算移動為兩筆 `move`，移出為負數、移入為正數，合計規則同草稿。回應 `{"created": true, "event": {...}}`：新建回 201；同 ID 已是自己的已確認事件（重送）回 200 與 `"created": false`，內容不更新；ID 已被其他事件或他人使用回 409「這個 ID 已被使用」。驗證與確認的錯誤 `field` 與建立、確認草稿相同（例如 `expenses[0].amount`、`entries[0].unit`），失敗時沒有任何寫入，可用同一個 ID 修正後重送。
- **錯誤格式**：固定為 `{"error": {"code": "...", "message": "繁體中文訊息", "field": "..."}}`，`field` 只在欄位錯誤時出現；`code` 只會是 `invalid`、`not_found`、`conflict`、`unauthorized`、`rate_limited`、`internal`，對應 HTTP 400、404、409、401、429、500；`rate_limited` 會帶 `Retry-After` 標頭（秒）。
- **速率限制**：服務內建限流（權杖桶，記憶體內、單一執行個體）：每個 IP 每分鐘 600 次；沒帶或驗證失敗的 token 每個 IP 每分鐘 30 次；每位使用者每分鐘 120 次；傳送訊息與上傳附件每位使用者每分鐘 10 次。超過時回 429 `rate_limited`。
- **資源上限**：超過時回 `invalid`，訊息帶出上限數字。
  - 單一事件（草稿、修改提案、週期性範本的內容）的明細合計最多 200 筆（支出、收入、預算異動、轉移、餘額、交易與修改項目合計）。
  - 每位使用者 active 標的最多 200 個；封存後才能新增，重新啟用已封存標的也受此限制。
  - 每位使用者 active 週期性範本最多 100 個（暫停的不計入，重新啟用時檢查）；`next_on` 最早只能是 Asia/Taipei 今天的一年前。
  - 淨值趨勢：每月最多 600 點、每日或每週最多 400 點；即時計算的點只計算市值（持股 × 價格與帳戶現金），不讀取投資現金流、不計算報酬率。
- **日期與金額都是字串**：日期為 `YYYY-MM-DD`，時間為 RFC 3339；金額與數量一律以十進位字串輸出（例如 `"250"`、`"1234.5"`），不使用 JSON 數字。

## 飲食 API

飲食與營養的端點皆需登入：

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/v1/diet/foods?q=&limit=&offset=&scope=` | 搜尋食品資料庫：自己的食品名稱含關鍵字時排在衛福部前，名稱開頭符合的優先；`scope` 為 `mine`（預設）、`all`、`tfda`；`offset` 為起始筆數，回傳 `has_more` 表示還有下一頁 |
| `POST /api/v1/diet/foods` | 新增食物 |
| `GET /api/v1/diet/foods/{id}` | 取得單筆食物 |
| `PUT /api/v1/diet/foods/{id}` | 更新食物 |
| `POST /api/v1/diet/foods/{id}/archive` | 封存食物 |
| `GET /api/v1/diet/foods/{id}/usage` | 食物被引用的情形 |
| `POST /api/v1/diet/foods/{id}/reapply` | 將食物目前的營養素重新套用到引用它的紀錄 |
| `GET /api/v1/diet/targets` | 列出營養素門檻，回 `{"targets": [...]}` |
| `PUT /api/v1/diet/targets/{nutrient}` | 設定單一營養素的門檻；`min`、`max` 都必須出現，為十進位字串或 `null`，兩者皆 `null` 即刪除 |
| `GET /api/v1/diet/meals?from=&to=&q=&include_drafts=` | 飲食紀錄清單（`from`、`to` 必填，最長 400 天），回 `{"entries": [...]}` |
| `GET /api/v1/diet/drafts/summary` | 飲食草稿摘要 |
| `GET /api/v1/nutrition/summary?from=&to=&period=` | 營養彙總；`period` 為 `day`、`week` 或 `month` |
