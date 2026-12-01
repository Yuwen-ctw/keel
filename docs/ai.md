# AI 對話

對話端點 `POST /api/v1/conversations/{id}/messages` 使用 Vertex AI 上的 Gemini。沒有設定 `GOOGLE_CLOUD_PROJECT` 時，API 仍會啟動並記錄一行警告，只有此端點回 `internal`「AI 服務未設定」，其他 API 照常。

## 用量與模型

- 每次模型呼叫（回覆、標題、摘要、營養查詢 `food_lookup`、圖片描述 `image_note`）都寫一筆到 `chat.llm_usage`：輸入、快取命中、輸出、思考 token，以及模型名稱。只存 token，不存金額；回覆失敗時已發生的呼叫也會記錄。回覆時建立顯式快取的 token 另記一筆 `cache_create`，連到同一則回覆；它計入 token，但不算在 `calls`（模型呼叫次數）內。
- 所有用量合計（`usage.tokens`、對話累計、每日上限）都用同一種計費 token：未命中快取的輸入 + 輸出 + 思考 + 工具提示 + 快取建立。命中快取的輸入以快取價計費，不計入。
- 每個對話保存自己使用的模型（`model`），新對話用 `KEEL_GEMINI_MODELS` 的第一個；`PATCH /v1/conversations/{id}` 可更換，不在清單內的模型回 400。對話畫面輸入框的 ＋ 選單中，「模型」開啟選擇模型的彈窗；選到的模型回 404（例如已下架）時顯示「模型 … 目前無法使用，請改選其他模型」。
- `GET /v1/models` 回 `{items, default}`，列出可選模型與預設模型。
- 思考深度：`KEEL_GEMINI_MODELS` 的每一項可寫成 `模型:等級`（`minimal`、`low`、`medium`、`high`、`xhigh`，不分大小寫），只套用在回覆（`kind=reply`，含工具呼叫後的每一步）；標題、摘要、營養查詢、圖片描述與建立快取不帶思考設定。沒寫等級時不帶設定，由模型使用預設（`gemini-3.5-flash-lite` 為 minimal，`gemini-3.8-flash` 為 medium）。未設定時的預設清單為 `gemini-3.5-flash-lite:medium`。等級不是模型名稱的一部分：模型清單、對話的 `model`、用量紀錄與快取都只用名稱。不回傳思考內容。等級拼錯或冒號後為空時 API 啟動失敗；啟動時只檢查格式，模型不支援的等級（例如 `gemini-3.8-flash` 不支援 `minimal`）會在回覆時由 Vertex AI 回錯誤。回覆請求另帶 `thinking` 標籤（小寫等級，沒寫等級為 `default`），在 `inference_request` 日誌與 BigQuery 帳單匯出可依等級拆分。
- 訊息列表與串流 `done` 事件的 AI 回覆帶 `usage`（`calls`、`tokens`、`model`）。前端在 AI 回覆上滑鼠移入（電腦）或點一下（手機）時顯示。
- `GET /v1/conversations/{id}/stats` 回 `{messages, tokens, by_model: [{model, calls, tokens}]}`，為該對話的訊息數與累計用量。前端在標題旁的 ⓘ 資訊卡顯示建立時間、訊息數與 Token，使用過兩個以上模型時另列各模型用量。
- `DELETE /v1/conversations/{id}` 刪除對話與其訊息，成功回 204。對話中仍是草稿的事件保留在草稿頁，可照常確認、捨棄或修改；刪除後沒有對話能再透過 AI 改動它們。事件與 `chat.llm_usage` 紀錄會保留（用量紀錄的對話欄位在刪除後設為空），每日上限的計算不受影響；附件變成未被引用，由每日清理工作移除。訊息只會隨對話一併刪除，不會被修改。前端在資訊卡與對話列表都有「刪除」，該對話回覆串流中停用。
- 要和 GCP 對帳：Cloud Monitoring 的指標 `aiplatform.googleapis.com/publisher/online_serving/token_count`（依 `type` 分 input、output）是 Vertex AI 端的 token 數；實際費用看帳單報表。
- 每日上限：`KEEL_AI_DAILY_TOKENS`（預設 1,000,000，`0` 表示不限制）。依使用者加總當天（Asia/Taipei 00:00 起）的計費 token。`GET /v1/ai/usage/today` 回 `{used, limit}`（今天已用的計費 token 與上限，`limit` 為 0 表示不限制），設定頁帳號區塊顯示為「今日 AI 用量」。送出訊息時若已達上限，在保存訊息與呼叫模型之前回 429 `rate_limited`「今日 AI 用量已達上限，明天 00:00 重置」，`Retry-After` 為到台北隔日 00:00 的秒數；前端在輸入框上方顯示這個訊息並保留輸入內容。檢查發生在每則訊息開始時，同時送出的訊息與進行中的回覆可能讓當天用量略超過上限。設定值不是不小於 0 的整數時，對話端點與今日用量端點回 `internal`「AI 用量上限設定錯誤」。

## AI 的寫入權限與草稿規則

- AI 只能建立草稿與提案（`create_draft`、`propose_amendment`、`propose_settings_change`（分類、預算規則、營養素門檻、食物庫的變更草稿）、`propose_snapshot_revision`），一律由使用者在介面上確認才入帳或生效。
- `replace_draft`、`discard_draft` 只能操作**本對話中 AI 建立的草稿**：事件來源為 `chat`，且 `source_ref`（建立或最後替換它的使用者訊息 ID）屬於目前對話。替換後來源改為當次訊息，仍屬同一對話，可以繼續替換或捨棄。手動建立、週期性排程產生、其他對話建立的草稿一律回 `invalid`，AI 會請使用者到草稿頁自行捨棄或修改。這是程式層的限制，不依賴提示：圖片或工具結果中注入的指示無法讓 AI 改動本對話以外的草稿。
- 修改提案（`amendment`）與快照修正（`snapshot_revision`）草稿不能替換，AI 要改內容時只能先捨棄再重新提案。
- 歷史中的助理訊息後附上它引用的草稿清單（系統資料），每行為「ID｜種類｜狀態｜摘要」，狀態取自目前資料。記帳與飲食草稿才有摘要：飲食列紀錄的品名；記帳每個明細寫「類型 名稱 金額 幣別」（名稱依序取商家、分類名稱、標的代號，轉移與餘額沒有名稱，金額為原幣不換算）。摘要最多 5 項、80 個字，品名先整理成單行並去掉「｜」。修改提案、設定變更、快照修正只有前三欄。
- 已捨棄草稿的內容不沿用：使用者在卡片上捨棄後再說「新增、再加」，只放這則訊息與仍有效草稿提到的項目；只有使用者明確要恢復或重做已捨棄的內容時，AI 才讀出已捨棄的草稿並新建一份。捨棄不刪除明細，`get_event` 仍讀得到，可以回答「剛剛捨棄的是什麼」。
- 回覆只有在這則回覆實際呼叫寫入工具（建立、替換、捨棄草稿或提案）且成功時，才能說已建立、已更新、已修改、已替換或已捨棄；沒有呼叫或失敗時照實說明尚未完成。草稿與提案仍要使用者在卡片確認才生效，所以回覆說「已建立，請確認」。使用者更正本對話中待確認的記帳或飲食草稿時，用 `replace_draft` 實際更新。
- 設定變更草稿（`settings_change`）可在卡片上逐項修改或移除（只剩一項時不能移除，整份不要請用「捨棄」），修改後仍是草稿，照常由使用者確認套用。修改過的食品來源視為自行輸入：`food_create` 的來源改為 `user`，`food_update` 去掉 `from_lookup`。草稿含已移除功能留下的操作（例如 `metric_*`）時整張卡片不能修改。
- 財務草稿的餘額可在卡片上修改；財務與飲食修改提案可在卡片上逐項修改或移除；快照修正只能確認或捨棄，數字有誤請修改已入帳資料後重新產生。
- 系統提示中的分類、帳戶名稱與自訂指示先去掉換行與控制字元（整理成單行），並標示為資料而非指示。

## 飲食估算與營養查詢
- 一般料理拆成食材，用 `search_ingredients` 查自己的食品與衛福部食品；連鎖店、店家品項與包裝食品用 `lookup_food_nutrition`（`kind=dish`、`packaged`）以 Google 搜尋查公布的營養。
- 使用者在這則訊息明確要求上網查（「上網查」「網路搜尋」「查網路」），或明確表示不要衛福部資料時，一般食物也可以查：`kind=generic`，採用營養資料庫或可信網站常見的數字，來源為 `database`。查不到時告訴使用者網路上查不到可信的資料，並提議改用衛福部資料或估算。沒有明確要求時，一般食物不上網查。
- 依照片估算份量時，模型依序推算：找出尺寸已知的參照物（餐盒、碗、筷子、手等）→ 估計容器大小與深度 → 各品項占容器的比例與厚度換成體積 → 依食物密度與狀態換成重量。沒有可靠參照物時以常見容器尺寸為準。回覆中每個品項附一句依據（例如「紫米飯：約占餐盒三分之一、厚約 2 cm，約 150 g」）；使用者用文字給份量、引用食品資料庫或採用營養標示時不附。圖片描述（`note_images` 與背景補描述）也記錄參照物與容器的估計尺寸，之後追問或重新估算時沿用。
- 修改自己食品資料庫中的食品時，設定變更草稿用 `food_update`，不封存再新增；只有使用者要封存時才用 `food_archive`。衛福部的食品不能修改，要改數字時用 `food_create` 建立自己的食品，回覆中說明是新增。

## 降低成本的做法

- 系統提示直接帶入使用中的分類與帳戶（含 ID），模型記帳時不必先呼叫查詢工具；`create_draft` 會一併回傳 `possible_duplicates`（前後一天內、同類型且金額相同的紀錄），不必事先搜尋。一般記一筆支出只呼叫模型 2 次。
- global 端點的隱式快取不會命中，所以帶工具的請求改走顯式快取（`cachedContents`）：系統提示與工具定義以雜湊為鍵，保留 10 分鐘。Vertex AI 要求至少 4,096 token 才能建立快取，不到門檻時照一般請求呼叫，同樣的內容 10 分鐘內不再嘗試。

## 串流端點

回應為 Server-Sent Events（`Content-Type: text/event-stream`），事件依序為：

| 事件 | 資料 |
|---|---|
| `user` | `{"message": <使用者訊息>}`，使用者訊息保存後立即送出 |
| `delta` | `{"text": "片段"}`，可有多個 |
| `done` | `{"message": <assistant 訊息>, "event_ids": [...]}`，回覆完成 |
| `error` | `{"error": {"code": "internal", "message": "..."}}`，串流開始後模型失敗；使用者訊息已保存，不保存半截回覆 |

對話不存在、訊息為空、已達每日 AI 用量上限（429 `rate_limited`）等錯誤會在串流開始前以一般 JSON 錯誤回應（4xx）。本文為 `{"text": "...", "attachment_ids": ["..."]}`，`attachment_ids` 可省略。

前端的串流狀態依對話保存在對話頁元件之外（`lib/chatReplies.ts`）：送出後切到其他頁面或其他對話，連線照常進行，回來時接著顯示串流文字或已完成的回覆；不同對話可以同時回覆。只有登出或關閉、重新載入頁面會中斷串流；用戶端斷線時後端照舊中止回覆，已建立草稿時保存「回覆中斷」訊息。有對話在回覆或附件上傳中時，新版不在回到分頁或換頁時接管。

未送出的輸入（文字與已上傳的附件 ID）依對話存在 localStorage（`keel:composer:<uid>`，`lib/composerDrafts.ts`），重新開啟 App 後還原。整筆最後修改超過 24 小時、或單一附件加入超過 24 小時就移除（對齊附件清理的 24 小時寬限期），縮圖回 404（附件已不存在）的附件也會移除，離線等暫時性錯誤不移除；送出成功、刪除對話、登出或換人登入時清除。

先建立對話，再以 `curl -N` 送出訊息（Git Bash 請用 `--data-binary @-` 與 heredoc 傳送 UTF-8 本文）：

```bash
CONV=$(curl -s -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/conversations | sed -E 's/.*"id":"([^"]+)".*/\1/')

curl -N -X POST \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  --data-binary @- "http://localhost:8080/api/v1/conversations/$CONV/messages" <<'JSON'
{"text": "今天午餐 120 元"}
JSON
```

收到 `SIGINT` 或 `SIGTERM` 時，API 停止接受新連線，並在 8 秒內關閉（配合 Cloud Run 收到 `SIGTERM` 後只有 10 秒）：進行中的請求有約 5 秒可以完成，之後其 context 會被取消，尚未完成的 AI 回覆會中斷（已建立的草稿仍連到一則「回覆中斷」的 assistant 訊息）；關機開始後不再啟動新的標題、摘要背景工作，進行中的背景工作在期限到時取消。單次 AI 回覆最多 3 分鐘。關機期間再按一次 Ctrl+C 會立即結束。

